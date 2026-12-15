package browser

import (
	"path/filepath"
	"testing"
)

func TestMainWindowSizeSurvivesRelaunch(t *testing.T) {
	root := t.TempDir()
	reopen := func() *Workspace {
		w, err := Launch([]string{"--state", filepath.Join(root, "state.json")}, [2]string{root, root})
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	w := reopen()
	if got := w.MainWindowSize(); got != (WindowSize{}) {
		t.Fatalf("expected platform defaults, got %v", got)
	}
	want := WindowSize{2010, 1240}
	if err := w.SaveMainWindowSize(want); err != nil {
		t.Fatal(err)
	}
	w.SetSidebar(false)
	for _, invalid := range []WindowSize{{}, {639, 540}, {720, 499}, {9999999, 700}} {
		if err := w.SaveMainWindowSize(invalid); err != nil {
			t.Fatal(err)
		}
	}
	for _, ignored := range []*Workspace{
		{store: w.store, separateWindow: true},
		{store: w.store, temporary: true},
		{store: w.store, terminal: true},
	} {
		if err := ignored.SaveMainWindowSize(WindowSize{900, 600}); err != nil {
			t.Fatal(err)
		}
	}
	if got := reopen().MainWindowSize(); got != want {
		t.Fatalf("restored %v, want %v", got, want)
	}
}
