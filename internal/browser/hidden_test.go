package browser

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestOpenWindowsRefreshHiddenPreferences(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state.json")
	left, right := newFolder(t, root, "left"), newFolder(t, root, "right")
	for _, directory := range []string{left, right} {
		for _, name := range []string{".private", ".DS_Store"} {
			if err := os.WriteFile(filepath.Join(directory, name), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
	open := func() *Workspace {
		t.Helper()
		w, err := openWorkspace(path, [2]string{left, right}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	primary, other := open(), open()
	prefs := libraryTest(t, primary, ListLibrary, 0, "").Browse
	prefs.HiddenScope, prefs.HideDSStore = "application", true
	if err := primary.SaveBrowsePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	navigateTest(t, primary, 0, ToggleHidden, "")
	check := func(w *Workspace, visible bool) {
		t.Helper()
		for _, pane := range libraryTest(t, w, ListLibrary, 0, "").Panes {
			has := func(name string) bool {
				return slices.ContainsFunc(pane.Entries, func(entry Entry) bool { return entry.Name == name })
			}
			if pane.ShowHidden != visible || has(".private") != visible || has(".DS_Store") {
				t.Fatalf("incorrect visibility in %s: visible=%v entries=%+v", pane.Path, pane.ShowHidden, pane.Entries)
			}
		}
	}
	check(other, true)
	check(open(), true)
	prefs.ForgetHidden = true
	if err := primary.SaveBrowsePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	check(other, false)
	prefs.ForgetHidden = false
	if err := primary.SaveBrowsePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	check(other, false)
	check(open(), false)
}
