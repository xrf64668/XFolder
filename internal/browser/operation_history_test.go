package browser

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"xfolder/internal/fileops"
)

func TestUndoMoveAcrossRestartKeepsBothFilesOnConflict(t *testing.T) {
	root := t.TempDir()
	left, right := newFolder(t, root, "left"), newFolder(t, root, "right")
	state := filepath.Join(root, "state.json")
	defaults := [2]string{left, right}
	ctx := context.Background()
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(path, expected string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || string(got) != expected {
			t.Fatalf("%s: got %q, %v; want %q", path, got, err, expected)
		}
	}
	launch := func() *Workspace {
		t.Helper()
		w, err := Launch([]string{"--state", state}, defaults)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	source, target := filepath.Join(left, "a"), filepath.Join(right, "a")
	write(source, "original")
	w := launch()
	from, to := navigateTest(t, w, 0, View, ""), navigateTest(t, w, 1, View, "")
	move := Operation{Action: fileops.Move, Pane: 0, Row: 0, SourceRevision: from.Revision, TargetRevision: to.Revision}
	if result := w.Operate(ctx, move); result.Error != "" || result.Completed != 1 {
		t.Fatalf("move failed: %+v", result)
	}
	w = launch()
	history, err := w.FileOperationHistory()
	if err != nil || len(history) != 1 {
		t.Fatalf("history: %+v, %v", history, err)
	}
	if history[0].Undoable == 0 {
		t.Skip("filesystem does not expose stable file identities")
	}
	id := history[0].ID
	write(source, "new same-name file")
	if result := w.UndoOperation(ctx, id); result.Code != "conflict" || result.Completed != 0 {
		t.Fatalf("undo did not block the conflict: %+v", result)
	}
	check(source, "new same-name file")
	check(target, "original")
	if err := os.Rename(source, filepath.Join(left, "new-file")); err != nil {
		t.Fatal(err)
	}
	if result := w.UndoOperation(ctx, id); result.Error != "" || result.Completed != 1 {
		t.Fatalf("retry failed: %+v", result)
	}
	check(source, "original")
	check(filepath.Join(left, "new-file"), "new same-name file")
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("moved file still in target: %v", err)
	}
	if result := launch().UndoOperation(ctx, id); result.Error == "" || result.Completed != 0 {
		t.Fatalf("completed undo was replayed: %+v", result)
	}
}

func TestUndoCopyRetainsPayloadAndRefusesReplacement(t *testing.T) {
	root := t.TempDir()
	left, right := newFolder(t, root, "left"), newFolder(t, root, "right")
	for _, name := range []string{"a", "b"} {
		if err := os.WriteFile(filepath.Join(left, name), []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w, err := Launch([]string{"--state", filepath.Join(root, "state.json")}, [2]string{left, right})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	from, to := navigateTest(t, w, 0, View, ""), navigateTest(t, w, 1, View, "")
	copy := Operation{Action: fileops.Copy, Pane: 0, Rows: []int{0, 1}, SourceRevision: from.Revision, TargetRevision: to.Revision}
	if result := w.Operate(ctx, copy); result.Error != "" || result.Completed != 2 {
		t.Fatalf("copy: %+v", result)
	}
	logs, err := w.FileOperationHistory()
	if err != nil || len(logs) != 1 {
		t.Fatalf("history: %+v, %v", logs, err)
	}
	if logs[0].Undoable == 0 {
		t.Skip("filesystem does not expose stable file identities")
	}
	altered := filepath.Join(right, "a")
	if err := os.Rename(altered, filepath.Join(right, "kept")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(altered, []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	result := w.UndoOperation(ctx, logs[0].ID)
	if result.Error == "" || result.Completed != 1 || len(result.Recoveries) != 1 {
		t.Fatalf("partial undo: %+v", result)
	}
	for path, expected := range map[string]string{altered: "replacement", result.Recoveries[0]: "b", filepath.Join(left, "b"): "b"} {
		data, err := os.ReadFile(path)
		if err != nil || string(data) != expected {
			t.Fatalf("%s: %q, %v", path, data, err)
		}
	}
	recoveries, err := w.Recoveries()
	if err != nil || len(recoveries) != 1 || recoveries[0].Path != result.Recoveries[0] {
		t.Fatalf("undo recovery: %+v, %v", recoveries, err)
	}
	logs, err = w.FileOperationHistory()
	if err != nil || logs[0].Undoable != 1 || !logs[0].Items[1].Undone {
		t.Fatalf("partial completion not saved: %+v, %v", logs, err)
	}
}
