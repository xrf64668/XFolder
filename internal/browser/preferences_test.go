package browser

import (
	"path/filepath"
	"testing"
)

func TestNightPaletteSurvivesRelaunch(t *testing.T) {
	root := t.TempDir()
	reopen := func() (*Workspace, BrowsePreferences) {
		t.Helper()
		w, err := Launch([]string{"--state", filepath.Join(root, "state.json")}, [2]string{root, root})
		if err != nil {
			t.Fatal(err)
		}
		view, err := w.Library(ListLibrary, 0, "")
		if err != nil {
			t.Fatal(err)
		}
		return w, view.Browse
	}
	w, prefs := reopen()
	if prefs.NightPalette != "" || prefs.Theme != "" {
		t.Fatal("new profiles should use graphite and follow the system")
	}
	for _, palette := range []string{"ocean", "pine", "mocha", "plum", "onyx", ""} {
		prefs.NightPalette = palette
		for _, mode := range []string{"dark", "light", ""} {
			prefs.Theme = mode
			if err := w.SaveBrowsePreferences(prefs); err != nil {
				t.Fatal(err)
			}
			w, prefs = reopen()
			if prefs.NightPalette != palette || prefs.Theme != mode {
				t.Fatalf("restored %q/%q, want %q/%q", prefs.Theme, prefs.NightPalette, mode, palette)
			}
		}
	}
	prefs.NightPalette = "unknown"
	if err := w.SaveBrowsePreferences(prefs); err == nil {
		t.Fatal("accepted unknown night palette")
	}
}
