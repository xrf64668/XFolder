package browser

import (
	"encoding/json"
	"path/filepath"
	"strings"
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

func TestRetiredShelfPreferences(t *testing.T) {
	dir := t.TempDir()
	w, err := Launch([]string{"--state", filepath.Join(dir, "state.json")}, [2]string{dir, dir})
	if err != nil {
		t.Fatal(err)
	}
	const legacy = `[{"path":"example","identity":"old","cached":true}]`
	_, err = w.store.update(func(state *diskState) error {
		state.LegacyShelf = []byte(legacy)
		state.Commands = &CommandPreferences{
			Toolbar: []CommandGroup{{Command: "shelf"}}, HideDefaultToolbar: true,
			Menu: []CommandGroup{{Command: "floating-shelf"}, {Command: "workspaces"}}, HideDefaultMenu: true,
			Global:    []string{"shelf", "workspaces"},
			Shortcuts: map[string][]string{"shelf": {"Shift+Meta+KeyS"}, "workspaces": {"Shift+Meta+KeyW"}},
		}
		state.QuickLaunches = []QuickLaunch{{Name: "legacy", Type: "exec", Args: []string{"$stash_items"}}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := w.CommandPreferences()
	if err != nil || len(p.Toolbar) != 0 || p.HideDefaultToolbar || len(p.Menu) != 1 || p.Menu[0].Command != "workspaces" || !p.HideDefaultMenu ||
		len(p.Global) != 1 || p.Global[0] != "workspaces" || len(p.Shortcuts) != 1 || len(p.Shortcuts["workspaces"]) != 1 {
		t.Fatalf("unexpected command settings: %+v, %v", p, err)
	}
	if err := w.SaveCommandPreferences(p); err != nil {
		t.Fatal(err)
	}
	state, err := w.store.read()
	if err != nil || !json.Valid(state.LegacyShelf) || !strings.Contains(string(state.LegacyShelf), "example") {
		t.Fatalf("legacy records lost: %s %v", state.LegacyShelf, err)
	}
	if _, err := w.PrepareLaunch("legacy", 0, w.snapshot(0).Revision, nil); err == nil || !strings.Contains(err.Error(), "$paths") {
		t.Fatalf("legacy launch should require editing: %v", err)
	}
}
