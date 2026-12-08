package browser

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
)

const recentLimit = 20

type RecentItems struct {
	Folders []RecentItem `json:"folders"`
	Files   []RecentItem `json:"files"`
}

type RecentItem struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

func rememberRecent(paths []string, path string) []string {
	paths = slices.DeleteFunc(paths, func(previous string) bool { return previous == path })
	paths = slices.Insert(paths, 0, path)
	return paths[:min(len(paths), recentLimit)]
}

func (w *Workspace) RecordOpenedFile(path string) error {
	if w.store.path == "" || !filepath.IsAbs(path) {
		return nil
	}
	state, err := w.store.read()
	if err != nil || !state.browsePreferences().TrackRecentFiles {
		return err
	}
	_, err = w.store.update(func(state *diskState) error {
		prefs := state.browsePreferences()
		if prefs.TrackRecentFiles && len(visibleRecents([]string{path}, false, prefs)) != 0 {
			state.RecentFiles = rememberRecent(state.RecentFiles, path)
		}
		return nil
	})
	return err
}

func (w *Workspace) RecentItems() (RecentItems, error) {
	state, err := w.store.read()
	if err != nil {
		return RecentItems{}, err
	}
	prefs := state.browsePreferences()
	view := RecentItems{}
	if prefs.TrackRecentFolders {
		view.Folders = visibleRecents(state.RecentFolders, true, prefs)
	}
	if prefs.TrackRecentFiles {
		view.Files = visibleRecents(state.RecentFiles, false, prefs)
	}
	return view, nil
}

func (w *Workspace) RecentFile(path string) error {
	items, err := w.RecentItems()
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(items.Files, func(item RecentItem) bool { return item.Path == path }) {
		return errors.New("recent file is unavailable")
	}
	return nil
}

func visibleRecents(paths []string, directory bool, prefs BrowsePreferences) []RecentItem {
	var items []RecentItem
	for _, path := range paths[:min(len(paths), recentLimit)] {
		if !filepath.IsAbs(path) {
			continue
		}
		info, err := os.Stat(path)
		if err != nil || info.IsDir() != directory || !directory && !info.Mode().IsRegular() {
			continue
		}
		if skipHidden(filepath.Base(path), info, prefs.RecentIncludeHidden, prefs.HideDSStore) {
			continue
		}
		items = append(items, RecentItem{Name: filepath.Base(path), Path: path})
	}
	return items
}
