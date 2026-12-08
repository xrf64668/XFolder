package browser

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"xfolder/internal/fileops"
)

type SyncPreset struct {
	Name      string               `json:"name"`
	Left      string               `json:"left"`
	Right     string               `json:"right"`
	Direction string               `json:"direction"`
	Filter    fileops.FolderFilter `json:"filter"`
}

func (w *Workspace) SyncPresets(action string, preset SyncPreset) ([]SyncPreset, error) {
	if action == "list" {
		state, err := w.store.read()
		return append([]SyncPreset{}, state.SyncPresets...), err
	}
	preset.Name = strings.TrimSpace(preset.Name)
	if preset.Name == "" || len(preset.Name) > 256 {
		return nil, errors.New("provide a preset name of at most 256 bytes")
	}
	state, err := w.store.update(func(state *diskState) error {
		switch action {
		case "save":
			if !filepath.IsAbs(preset.Left) || !filepath.IsAbs(preset.Right) || filepath.Clean(preset.Left) == filepath.Clean(preset.Right) {
				return errors.New("sync preset requires two different absolute folders")
			}
			switch preset.Direction {
			case "", "left", "right", "both":
			default:
				return errors.New("unknown sync direction")
			}
			index := slices.IndexFunc(state.SyncPresets, func(item SyncPreset) bool { return item.Name == preset.Name })
			if index >= 0 {
				state.SyncPresets[index] = preset
			} else {
				state.SyncPresets = append(state.SyncPresets, preset)
			}
		case "remove":
			state.SyncPresets = slices.DeleteFunc(state.SyncPresets, func(item SyncPreset) bool { return item.Name == preset.Name })
		default:
			return errors.New("unknown sync preset action")
		}
		return nil
	})
	return append([]SyncPreset{}, state.SyncPresets...), err
}
