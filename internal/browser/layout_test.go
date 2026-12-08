package browser

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"xfolder/internal/fileops"
)

func TestWorkspaceLayoutsPreserveIndependentPanes(t *testing.T) {
	root := t.TempDir()
	left := newFolder(t, root, "left")
	right := newFolder(t, root, "right")
	tabPath := newFolder(t, right, "independent tab")
	historyPath := newFolder(t, tabPath, "history")
	statePath := filepath.Join(root, "state.json")
	old := savedWorkspace{Panes: []savedPane{{Tabs: []savedTab{{Path: left}}}, {Tabs: []savedTab{{Path: right}}}}}
	bytes, err := json.Marshal(diskState{Version: 1, Session: old, Workspaces: []namedWorkspace{{Name: "Old", Workspace: old}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, bytes, 0600); err != nil {
		t.Fatal(err)
	}
	open := func(terminal bool) *Workspace {
		t.Helper()
		w, err := openWorkspace(statePath, [2]string{left, right}, nil, terminal)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	set := func(w *Workspace, layout Layout, count int) WorkspaceView {
		t.Helper()
		view, err := w.SetLayout(layout)
		if err != nil || view.Layout != layout || len(view.Panes) != count {
			t.Fatalf("layout %s: got %s and %d panes, error %v", layout, view.Layout, len(view.Panes), err)
		}
		return view
	}
	checkThird := func(view WorkspaceView, path string) {
		t.Helper()
		if view.Layout != leftSplit || len(view.Panes) != 3 || view.Panes[0].Path != left || view.Panes[1].Path != right ||
			view.Panes[2].Path != path || len(view.Panes[2].Tabs) != 2 || view.Panes[2].ActiveTab != 1 || !view.Panes[2].CanBack {
			t.Fatalf("incorrect pane and layout state: %+v", view)
		}
	}
	w := open(false)
	initial := libraryTest(t, w, ListLibrary, 0, "")
	if initial.Layout != Automatic || len(initial.Panes) != 2 || initial.Panes[1].Path != right {
		t.Fatalf("v1 state did not load as two panes: %+v", initial)
	}
	set(w, leftSplit, 3)
	navigateTest(t, w, 2, NewTab, "")
	navigateTest(t, w, 2, GoTo, tabPath)
	navigateTest(t, w, 2, GoTo, historyPath)
	saved := libraryTest(t, w, SaveWorkspace, 2, "Three")
	checkThird(saved.WorkspaceView, historyPath)
	if saved.ActivePane != 2 {
		t.Fatalf("did not save focused pane: %+v", saved.WorkspaceView)
	}
	single := set(w, "single", 1)
	if single.ActivePane != 0 {
		t.Fatal("focus remained on a hidden pane")
	}
	if _, err := w.Navigate(2, Back, ""); err == nil {
		t.Fatal("navigation was allowed in a hidden pane")
	}
	for _, test := range []struct {
		layout Layout
		count  int
	}{
		{"two-columns", 2}, {"two-rows", 2}, {"right-split", 3}, {"top-split", 3}, {"bottom-split", 3},
		{"three-columns", 3}, {"three-rows", 3}, {"grid", 4}, {"four-columns", 4}, {"four-rows", 4},
	} {
		set(w, test.layout, test.count)
	}
	if _, err := w.SetLayout("invalid"); err == nil {
		t.Fatal("accepted an invalid layout")
	}
	checkThird(set(w, leftSplit, 3), historyPath)
	set(w, "single", 1)
	w = open(false)
	if view := libraryTest(t, w, ListLibrary, 0, ""); view.Layout != "single" || len(view.Panes) != 1 {
		t.Fatalf("single-pane layout did not survive restart: %+v", view.WorkspaceView)
	}
	checkThird(set(w, leftSplit, 3), historyPath)
	oldView := libraryTest(t, w, RestoreWorkspace, 0, "Old")
	if oldView.Layout != Automatic || len(oldView.Panes) != 2 {
		t.Fatalf("v1 named workspace did not restore as two panes: %+v", oldView.WorkspaceView)
	}
	restored := libraryTest(t, w, RestoreWorkspace, 0, "Three")
	checkThird(restored.WorkspaceView, historyPath)
	if restored.ActivePane != 2 || navigateTest(t, w, 2, Back, "").Path != tabPath {
		t.Fatal("saved focus or third-pane history was lost")
	}
	terminal := open(true)
	if view := libraryTest(t, terminal, ListLibrary, 0, ""); len(view.Panes) != 2 || view.ActivePane > 1 {
		t.Fatalf("terminal did not retain its two-pane view: %+v", view.WorkspaceView)
	}
	navigateTest(t, terminal, 0, NewTab, "")
	checkThird(libraryTest(t, open(false), ListLibrary, 0, "").WorkspaceView, tabPath)
}

func TestTransferRequiresExplicitVisibleTargetInMultiPaneLayout(t *testing.T) {
	root := t.TempDir()
	left := newFolder(t, root, "left")
	rightTop := newFolder(t, root, "right top")
	rightBottom := newFolder(t, root, "right bottom")
	if err := os.WriteFile(filepath.Join(left, "source.txt"), []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	w, err := NewWorkspace([2]string{left, rightTop})
	if err != nil {
		t.Fatal(err)
	}
	view, err := w.SetLayout(leftSplit)
	if err != nil {
		t.Fatal(err)
	}
	target := navigateTest(t, w, 2, GoTo, rightBottom)
	operation := Operation{Action: fileops.Copy, Pane: 0, SourceRevision: view.Panes[0].Revision, TargetRevision: target.Revision, Row: 0}
	if result := w.Operate(context.Background(), operation); result.Error == "" {
		t.Fatal("copied without selecting a destination pane")
	}
	index := 2
	operation.TargetPane = &index
	result := w.Operate(context.Background(), operation)
	if result.Error != "" || result.File.Destination != filepath.Join(rightBottom, "source.txt") || len(result.Panes) != 3 {
		t.Fatalf("copy to third pane: %+v", result)
	}
	if _, err := os.Stat(filepath.Join(rightTop, "source.txt")); !os.IsNotExist(err) {
		t.Fatalf("copy touched the wrong pane: %v", err)
	}
	if _, err := w.SetLayout(Automatic); err != nil {
		t.Fatal(err)
	}
	if result := w.Operate(context.Background(), operation); result.Error == "" {
		t.Fatal("accepted a transfer to a hidden pane")
	}
}

func TestSwapPanesPersistsTabGroupsAndRejectsStalePositions(t *testing.T) {
	root := t.TempDir()
	left := newFolder(t, root, "left")
	right := newFolder(t, root, "right")
	lower := newFolder(t, right, "lower")
	final := newFolder(t, lower, "final")
	state := filepath.Join(root, "state.json")
	open := func() *Workspace {
		t.Helper()
		w, err := openWorkspace(state, [2]string{left, right}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	w := open()
	view, err := w.SetLayout(leftSplit)
	if err != nil {
		t.Fatal(err)
	}
	original := view.Panes[2].Revision
	navigateTest(t, w, 2, NewTab, "")
	navigateTest(t, w, 2, GoTo, lower)
	moving := navigateTest(t, w, 2, GoTo, final)
	leftView := navigateTest(t, w, 0, View, "")
	if _, err := w.SwapPanes(2, 0, original, leftView.Revision); err == nil {
		t.Fatal("accepted a stale source position")
	}
	if _, err := w.SwapPanes(2, 3, moving.Revision, 0); err == nil {
		t.Fatal("accepted a hidden target position")
	}
	if _, err := w.SwapPanes(2, 2, moving.Revision, moving.Revision); err == nil {
		t.Fatal("accepted swapping a pane with itself")
	}
	view, err = w.SwapPanes(2, 0, moving.Revision, leftView.Revision)
	if err != nil {
		t.Fatal(err)
	}
	if view.Layout != leftSplit || view.ActivePane != 0 || view.Panes[0].TabID != moving.TabID ||
		view.Panes[2].TabID != leftView.TabID || view.Panes[1].Path != right {
		t.Fatalf("unexpected pane order or focus: %+v", view)
	}
	if _, err := w.SwapPanes(2, 0, moving.Revision, leftView.Revision); err == nil {
		t.Fatal("accepted a second swap using positions from before the first")
	}
	libraryTest(t, w, SaveWorkspace, 0, "Reordered")
	w = open()
	restart := libraryTest(t, w, ListLibrary, 0, "")
	if restart.Panes[0].Path != final || restart.Panes[2].Path != left || restart.ActivePane != 0 ||
		len(restart.Panes[0].Tabs) != 2 || !restart.Panes[0].CanBack {
		t.Fatalf("reordered session was not restored: %+v", restart.WorkspaceView)
	}
	navigateTest(t, w, 0, Back, "")
	libraryTest(t, w, RestoreWorkspace, 0, "Reordered")
	if got := navigateTest(t, w, 0, Back, ""); got.Path != lower || len(got.Tabs) != 2 {
		t.Fatalf("moved pane did not retain its independent history: %+v", got)
	}
}
