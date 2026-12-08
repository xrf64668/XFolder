package browser

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"xfolder/internal/fileops"
)

func TestWorkspaceRefreshAndStaleSelections(t *testing.T) {
	left, right := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(left, "source"), []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := NewWorkspace([2]string{left, right})
	if err != nil {
		t.Fatal(err)
	}
	source, _ := w.Navigate(0, View, "")
	target, _ := w.Navigate(1, View, "")
	request := Operation{Action: fileops.Copy, Pane: 0, Row: 0, SourceRevision: source.Revision, TargetRevision: target.Revision}
	updated, err := w.Navigate(1, GoTo, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if result := w.Operate(context.Background(), request); result.Error == "" || result.File.Destination != "" {
		t.Fatalf("stale destination was accepted: %+v", result)
	}
	request.TargetRevision = updated.Revision
	result := w.Operate(context.Background(), request)
	if result.Error != "" || len(result.Panes[0].Entries) != 1 || len(result.Panes[1].Entries) != 1 {
		t.Fatalf("both panes should show the copy: %+v", result)
	}
	request.SourceRevision, request.TargetRevision = result.Panes[0].Revision, result.Panes[1].Revision
	if result := w.Operate(context.Background(), request); result.Code != "conflict" {
		t.Fatalf("expected copy conflict: %+v", result)
	}
	request = Operation{Action: fileops.Rename, Pane: 0, Row: 0, SourceRevision: result.Panes[0].Revision, Name: "new"}
	if result := w.Operate(context.Background(), request); result.Error == "" || result.File.Destination != "" {
		t.Fatalf("stale selection was accepted: %+v", result)
	}
}

func TestBatchTransferReportsPartialSuccessAndProtectsOriginals(t *testing.T) {
	root := t.TempDir()
	source := newFolder(t, root, "source")
	target := newFolder(t, root, "target")
	for _, item := range []string{"a", "b", "c"} {
		if err := os.WriteFile(filepath.Join(source, item), []byte(item), 0600); err != nil {
			t.Fatal(err)
		}
	}
	conflict := filepath.Join(target, "b")
	if err := os.WriteFile(conflict, []byte("original destination"), 0600); err != nil {
		t.Fatal(err)
	}
	w, err := NewWorkspace([2]string{source, target})
	if err != nil {
		t.Fatal(err)
	}
	left := navigateTest(t, w, 0, View, "")
	right := navigateTest(t, w, 1, View, "")
	op := Operation{Action: fileops.Move, Pane: 0, SourceRevision: left.Revision, TargetRevision: right.Revision, Rows: []int{0, 0}}
	if result := w.Operate(context.Background(), op); result.Error == "" || result.Completed != 0 {
		t.Fatalf("duplicate rows were accepted: %+v", result)
	}
	op.Rows = []int{0, 1, 2}
	result := w.Operate(context.Background(), op)
	if result.Code != "conflict" || result.Completed != 1 {
		t.Fatalf("unexpected batch result: %+v", result)
	}
	for path, want := range map[string]string{filepath.Join(target, "a"): "a", conflict: "original destination", filepath.Join(source, "b"): "b", filepath.Join(source, "c"): "c"} {
		value, err := os.ReadFile(path)
		if err != nil || string(value) != want {
			t.Fatalf("%s = %q, %v", path, value, err)
		}
	}
	for _, path := range []string{filepath.Join(source, "a"), filepath.Join(target, "c")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected file %s, %v", path, err)
		}
	}
}
