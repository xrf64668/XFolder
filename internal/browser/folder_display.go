package browser

import (
	"errors"
	"os"
	"path/filepath"
)

type FolderDisplay struct {
	View         string `json:"view"`
	Sort         string `json:"sort"`
	Descending   bool   `json:"descending"`
	Group        string `json:"group"`
	HideSize     bool   `json:"hideSize"`
	HideModified bool   `json:"hideModified"`
	ShowMode     bool   `json:"showMode"`
	HideMode     bool   `json:"hideMode"`
}

func (w *Workspace) SaveFolderDisplay(pane int, revision uint64, display *FolderDisplay) (map[string]FolderDisplay, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	view, err := w.checkPaneRevision(pane, revision)
	if err != nil {
		return nil, err
	}
	if display != nil {
		switch display.Sort {
		case "name", "size", "modified", "kind":
		default:
			return nil, errors.New("unknown folder sort field")
		}
		if display.Group != "none" && display.Group != "kind" {
			return nil, errors.New("unknown folder group field")
		}
		if !validViewMode(display.View) {
			return nil, errors.New("invalid folder display mode")
		}
	}
	state, err := w.store.update(func(state *diskState) error {
		if display == nil {
			delete(state.FolderDisplays, view.Path)
		} else {
			if state.FolderDisplays == nil {
				state.FolderDisplays = make(map[string]FolderDisplay)
			}
			state.FolderDisplays[view.Path] = *display
		}
		return nil
	})
	return state.FolderDisplays, err
}

func (w *Workspace) DirectoryForItem(pane int, revision uint64, row int) (string, error) {
	if row < 0 {
		return w.PanePath(pane, revision)
	}
	path, _, err := w.SelectedPath(pane, revision, row)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return path, nil
	}
	return filepath.Dir(path), nil
}
