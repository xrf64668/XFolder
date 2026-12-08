package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"xfolder/internal/fileops"
)

type FileRecovery struct {
	Path        string    `json:"path"`
	Original    string    `json:"original"`
	RecordedAt  time.Time `json:"recordedAt"`
	Unavailable bool      `json:"unavailable,omitempty"`
}

func recoveryRecord(path string) (FileRecovery, error) {
	folder := filepath.Dir(path)
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !strings.HasPrefix(filepath.Base(folder), ".xfolder-recovery-") {
		return FileRecovery{}, fmt.Errorf("invalid recovery path %q", path)
	}
	return FileRecovery{
		Path: path, Original: filepath.Join(filepath.Dir(folder), filepath.Base(path)), RecordedAt: time.Now(),
	}, nil
}

func (w *Workspace) RecordRecoveries(paths []string) error {
	if len(paths) == 0 || w.store.path == "" {
		return nil
	}
	items := make([]FileRecovery, 0, len(paths))
	for _, path := range paths {
		item, err := recoveryRecord(path)
		if err != nil {
			return err
		}
		items = append(items, item)
	}
	_, err := w.store.update(func(state *diskState) error {
		for _, item := range items {
			if !slices.ContainsFunc(state.Recoveries, func(saved FileRecovery) bool { return saved.Path == item.Path }) {
				state.Recoveries = append(state.Recoveries, item)
			}
		}
		return nil
	})
	return err
}

func (w *Workspace) Recoveries() ([]FileRecovery, error) {
	state, err := w.store.read()
	result := append([]FileRecovery{}, state.Recoveries...)
	slices.Reverse(result)
	for i, item := range result {
		folder, err := os.Lstat(filepath.Dir(item.Path))
		if err != nil || !folder.IsDir() {
			result[i].Unavailable = true
			continue
		}
		_, err = os.Lstat(item.Path)
		result[i].Unavailable = err != nil
	}
	return result, err
}

func (w *Workspace) RestoreRecovery(ctx context.Context, path, target string) (string, error) {
	state, err := w.store.read()
	if err != nil {
		return "", err
	}
	index := slices.IndexFunc(state.Recoveries, func(item FileRecovery) bool { return item.Path == path })
	if index < 0 {
		return "", errors.New("saved recovery was not found")
	}
	item, err := recoveryRecord(path)
	if err != nil {
		return "", err
	}
	folder := filepath.Dir(item.Path)
	info, err := os.Lstat(folder)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("recovery folder changed")
	}
	if target == "" {
		target = filepath.Dir(state.Recoveries[index].Original)
	}
	if !filepath.IsAbs(target) || filepath.Clean(target) == folder {
		return "", errors.New("select a different absolute directory")
	}
	source, err := os.Lstat(item.Path)
	if err != nil {
		return "", err
	}
	result, err := fileops.RestoreRetained(ctx, item.Path, target, source)
	if err != nil {
		if result.Destination != "" {
			return result.Destination, fmt.Errorf("copy published, recovery record retained: %w", err)
		}
		return "", err
	}
	if result.RecoveryPath == "" {
		_, err = w.store.update(func(state *diskState) error {
			state.Recoveries = slices.DeleteFunc(state.Recoveries, func(item FileRecovery) bool { return item.Path == path })
			for i := range state.Operations {
				entry := &state.Operations[i]
				for j := range entry.Items {
					item := &entry.Items[j]
					if item.Undo == nil {
						continue
					}
					if entry.Action == fileops.Remove && item.Undo.Path == path {
						item.Undone = true
					} else if item.Undo.Retained != nil && item.Undo.Retained.Path == path {
						item.Undo = nil
					}
				}
			}
			return nil
		})
		if current, statErr := os.Lstat(folder); statErr == nil && os.SameFile(info, current) {
			_ = os.Remove(folder)
		}
	}
	return result.Destination, err
}
