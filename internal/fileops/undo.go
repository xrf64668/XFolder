package fileops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// UndoItem identifies the exact object published by a file operation. An empty
// Original means that undo should retain a new item in the recovery area.
type UndoItem struct {
	Original string      `json:"original,omitempty"`
	Parent   string      `json:"parent,omitempty"`
	Path     string      `json:"path"`
	Identity string      `json:"identity"`
	Modified time.Time   `json:"modified"`
	Mode     fs.FileMode `json:"mode"`
	Size     int64       `json:"size"`
	Retained *UndoItem   `json:"retained,omitempty"`
}

// StableFileIdentity compares an object across processes without mistaking a reused inode for the original.
func StableFileIdentity(path string, info fs.FileInfo) string {
	if info == nil {
		return ""
	}
	return fileIdentity(path, info)
}

func (result *Result) remember(original, path string, expected fs.FileInfo) {
	if path == "" || expected == nil {
		return
	}
	info, err := os.Lstat(path)
	if err != nil || !unchanged(expected, info) {
		return
	}
	var parentIdentity string
	if original != "" {
		parent := filepath.Dir(original)
		folder, err := os.Lstat(parent)
		if err != nil || !folder.IsDir() {
			return
		}
		parentIdentity = fileIdentity(parent, folder)
		if parentIdentity == "" {
			return
		}
	}
	if identity := fileIdentity(path, info); identity != "" {
		result.Undo = &UndoItem{
			Original: original, Parent: parentIdentity, Path: path, Identity: identity,
			Modified: info.ModTime(), Mode: info.Mode(), Size: info.Size(),
		}
	}
}

func Undo(ctx context.Context, action Action, item UndoItem) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	if !filepath.IsAbs(item.Path) || filepath.Dir(item.Path) == item.Path || item.Identity == "" {
		return Result{}, ErrSourceChanged
	}
	source, err := os.Lstat(item.Path)
	if err != nil {
		return Result{}, err
	}
	if fileIdentity(item.Path, source) != item.Identity || source.Mode() != item.Mode ||
		!source.ModTime().Equal(item.Modified) || (!source.IsDir() && source.Size() != item.Size) {
		return Result{}, ErrSourceChanged
	}
	if action == Move && item.Retained != nil {
		restored, err := Undo(ctx, Remove, *item.Retained)
		if err != nil {
			return Result{}, err
		}
		restored.RecoveryPath, err = retainOriginal(item.Path, source)
		if err != nil {
			return restored, fmt.Errorf("original restored at %s; could not retain the transferred copy at %s: %w", restored.Destination, item.Path, err)
		}
		return restored, nil
	}
	if item.Original == "" {
		if action != Copy && action != Mkdir && action != Create {
			return Result{}, errors.New("file operation has no recorded original location")
		}
		recovery, err := retainOriginal(item.Path, source)
		return Result{RecoveryPath: recovery}, err
	}
	if !filepath.IsAbs(item.Original) || filepath.Dir(item.Original) == item.Original {
		return Result{}, errors.New("invalid original path")
	}
	parent := filepath.Dir(item.Original)
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return Result{}, err
	}
	if resolved != parent {
		return Result{}, errors.New("the original parent directory now points to another location")
	}
	folder, err := os.Lstat(parent)
	if err != nil || !folder.IsDir() || item.Parent == "" || fileIdentity(parent, folder) != item.Parent {
		return Result{}, errors.New("the original parent directory was replaced")
	}
	if source.IsDir() {
		if err := rejectDescendant(source, parent); err != nil {
			return Result{}, err
		}
	}
	current, err := os.Lstat(item.Path)
	if err != nil || !unchanged(source, current) {
		return Result{}, ErrSourceChanged
	}
	if err := renameExclusive(item.Path, item.Original); err != nil {
		return Result{}, err
	}
	restored, err := os.Lstat(item.Original)
	if err != nil || !unchanged(source, restored) {
		if restoreErr := renameExclusive(item.Original, item.Path); restoreErr != nil {
			return Result{}, errors.Join(ErrSourceChanged, err, fmt.Errorf("check the item now at %s: %w", item.Original, restoreErr))
		}
		return Result{}, errors.Join(ErrSourceChanged, err)
	}
	result := Result{Destination: item.Original}
	if action == Trash {
		err = removeTrashInfo(item.Path, item.Original)
	}
	return result, err
}
