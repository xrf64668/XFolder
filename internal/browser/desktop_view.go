package browser

import (
	"errors"
	"os"
	"path/filepath"
)

func validViewMode(value string) bool {
	switch value {
	case "list", "icons", "columns", "gallery":
		return true
	}
	return false
}

type ColumnItem struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Directory bool   `json:"directory"`
	Current   bool   `json:"current"`
}

type ColumnView struct {
	Parent    []ColumnItem `json:"parent"`
	Children  []ColumnItem `json:"children"`
	ParentDir string       `json:"parentDir"`
	ChildDir  string       `json:"childDir"`
}

func (w *Workspace) Columns(index int, revision uint64, row int) (ColumnView, error) {
	view, err := w.searchSnapshot(index, revision)
	if err != nil {
		return ColumnView{}, err
	}
	result := ColumnView{Parent: []ColumnItem{}, Children: []ColumnItem{}}
	if dir := filepath.Dir(view.Path); dir != view.Path {
		result.ParentDir = dir
		if entries, err := readEntries(dir, view.ShowHidden, view.HideDSStore); err == nil {
			for _, entry := range entries {
				if !entry.Directory {
					continue
				}
				path := filepath.Join(dir, entry.Name)
				result.Parent = append(result.Parent, ColumnItem{Name: entry.Name, Path: path, Directory: true, Current: path == view.Path})
			}
		}
	}
	if row >= 0 && row < len(view.Entries) && view.Entries[row].Directory && !view.Entries[row].Symlink {
		entry := view.Entries[row]
		result.ChildDir = filepath.Join(view.Path, entry.Name)
		if entries, err := readEntries(result.ChildDir, view.ShowHidden, view.HideDSStore); err == nil {
			for _, child := range entries {
				result.Children = append(result.Children, ColumnItem{Name: child.Name, Path: filepath.Join(entry.Name, child.Name), Directory: child.Directory})
			}
		}
	}
	return result, nil
}

func (w *Workspace) SelectedPath(index int, revision uint64, row int) (string, os.FileInfo, error) {
	view, err := w.searchSnapshot(index, revision)
	if err != nil {
		return "", nil, err
	}
	if row < 0 || row >= len(view.Entries) || view.Entries[row].info == nil {
		return "", nil, errors.New("select a file or folder first")
	}
	entry := view.Entries[row]
	path := filepath.Join(view.Path, entry.Name)
	info, err := os.Lstat(path)
	if err != nil {
		return "", nil, err
	}
	if !os.SameFile(info, entry.info) {
		return "", nil, errors.New("selected item changed; refresh the folder")
	}
	return path, info, nil
}
