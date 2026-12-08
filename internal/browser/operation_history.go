package browser

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"xfolder/internal/fileops"
)

type OperationItemLog struct {
	Source      string            `json:"source"`
	Destination string            `json:"destination"`
	Recovery    string            `json:"recovery"`
	Error       string            `json:"error"`
	Undo        *fileops.UndoItem `json:"undo,omitempty"`
	Undone      bool              `json:"undone,omitempty"`
	UndoError   string            `json:"undoError,omitempty"`
}

type FileOperationLog struct {
	ID        string             `json:"id,omitempty"`
	Time      time.Time          `json:"time"`
	Action    fileops.Action     `json:"action"`
	Requested int                `json:"requested"`
	Completed int                `json:"completed"`
	Error     string             `json:"error"`
	Items     []OperationItemLog `json:"items"`
	Undoable  int                `json:"undoable,omitempty"`
}

func operationItemRecord(request fileops.Request, result fileops.Result, err error) OperationItemLog {
	name := request.Name
	if name == "" {
		name = request.NewName
	}
	item := OperationItemLog{Source: filepath.Join(request.SourceDir, name), Destination: result.Destination, Recovery: result.RecoveryPath}
	if err != nil {
		item.Error = ErrorMessage(err)
	} else {
		item.Undo = result.Undo
	}
	return item
}

func (w *Workspace) recordOperation(record FileOperationLog) error {
	if w.store.path == "" {
		return nil
	}
	record.ID = rand.Text()
	_, err := w.store.update(func(state *diskState) error {
		state.Operations = append(state.Operations[max(0, len(state.Operations)-29):], record)
		return nil
	})
	return err
}

func (w *Workspace) FileOperationHistory() ([]FileOperationLog, error) {
	state, err := w.store.read()
	items := append([]FileOperationLog{}, state.Operations...)
	slices.Reverse(items)
	for index := range items {
		for _, item := range items[index].Items {
			if item.Undo != nil && !item.Undone {
				items[index].Undoable++
			}
		}
	}
	return items, err
}

func (w *Workspace) UndoOperation(ctx context.Context, id string) OperationResult {
	w.mu.Lock()
	defer w.mu.Unlock()
	result := OperationResult{Panes: w.view().Panes, RefreshError: make([]string, w.visiblePaneCount())}
	if id == "" || w.store.path == "" {
		result.setError(errors.New("choose a recorded file operation to undo"))
		return result
	}
	var undoErr error
	_, err := w.store.update(func(state *diskState) error {
		index := slices.IndexFunc(state.Operations, func(entry FileOperationLog) bool { return entry.ID == id })
		if index < 0 {
			return errors.New("this file operation is no longer in the history")
		}
		entry := &state.Operations[index]
		for i := len(entry.Items) - 1; i >= 0; i-- {
			item := &entry.Items[i]
			if item.Undo == nil || item.Undone {
				continue
			}
			if err := undoOperationItem(ctx, state, entry.Action, item, &result); err != nil {
				undoErr = err
				break
			}
		}
		if result.Completed == 0 {
			if undoErr != nil {
				return undoErr
			}
			return errors.New("this operation has no remaining changes that can be undone")
		}
		return nil
	})
	if err != nil && result.Completed > 0 {
		err = fmt.Errorf("filesystem changes were made, but the undo history could not be saved: %w", err)
	}
	if err == nil {
		err = undoErr
	}
	result.setError(err)
	w.refreshOperationPanes(&result)
	return result
}

func undoOperationItem(ctx context.Context, state *diskState, action fileops.Action, item *OperationItemLog, result *OperationResult) error {
	file, err := fileops.Undo(ctx, action, *item.Undo)
	result.File = file
	if file.RecoveryPath != "" {
		result.Recoveries = append(result.Recoveries, file.RecoveryPath)
		record, recordErr := recoveryRecord(file.RecoveryPath)
		if recordErr != nil {
			return errors.Join(err, recordErr)
		}
		state.Recoveries = append(state.Recoveries, record)
	}
	if file.Destination != "" || file.RecoveryPath != "" && err == nil {
		item.Undone = true
		result.Completed++
		if err != nil {
			item.UndoError = ErrorMessage(err)
		}
	}
	if item.Undone && action == fileops.Remove {
		forgetRecovery(state, item.Undo.Path)
	}
	if item.Undone && action == fileops.Rename && file.Destination != "" {
		for i := range state.Shelf {
			record := &state.Shelf[i]
			if record.Identity != item.Undo.Identity || filepath.Base(record.Path) != filepath.Base(item.Undo.Path) {
				continue
			}
			parent := filepath.Dir(record.Path)
			if resolved, err := filepath.EvalSymlinks(parent); err == nil && resolved == filepath.Dir(item.Undo.Path) {
				record.Path = filepath.Join(parent, filepath.Base(file.Destination))
			}
		}
	}
	if item.Undone && item.Undo.Retained != nil {
		forgetRecovery(state, item.Undo.Retained.Path)
	}
	return err
}

func forgetRecovery(state *diskState, path string) {
	state.Recoveries = slices.DeleteFunc(state.Recoveries, func(saved FileRecovery) bool { return saved.Path == path })
	if _, err := recoveryRecord(path); err == nil {
		_ = os.Remove(filepath.Dir(path))
	}
}
