package browser

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPaneNavigationKeepsIndependentState(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"Z目录", "Alpha"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"a.txt", ".hidden"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("text"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	left, err := NewPane(root)
	if err != nil {
		t.Fatal(err)
	}
	right, err := NewPane(root)
	if err != nil {
		t.Fatal(err)
	}
	apply := func(pane *Pane, action Action, value string) Snapshot {
		t.Helper()
		state, err := pane.Apply(action, value)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	initial := apply(left, View, "")
	if len(initial.Entries) != 3 || initial.Entries[0].Name != "Alpha" || initial.Entries[2].Size != 4 {
		t.Fatalf("unexpected listing: %+v", initial.Entries)
	}
	apply(left, Enter, "Z目录")
	back := apply(left, Back, "")
	if back.Path != root || !back.CanForward {
		t.Fatalf("back did not retain forward history: %+v", back)
	}
	if _, err := left.Apply(GoTo, "missing"); err == nil {
		t.Fatal("expected an error for a missing folder")
	}
	if next := apply(left, Forward, ""); next.Path != filepath.Join(root, "Z目录") {
		t.Fatalf("failed navigation changed the history: %+v", next)
	}
	apply(left, Back, "")
	if branch := apply(left, GoTo, "Alpha"); branch.CanForward {
		t.Fatalf("new destination retained the previous forward branch: %+v", branch)
	}
	apply(left, Parent, "")
	if hidden := apply(left, ToggleHidden, ""); len(hidden.Entries) != 4 || !hidden.ShowHidden {
		t.Fatalf("dotfile toggle did not update the listing: %+v", hidden)
	}
	if other := apply(right, View, ""); other.Path != root || other.ShowHidden || other.CanBack {
		t.Fatalf("left pane changed right pane state: %+v", other)
	}
}
