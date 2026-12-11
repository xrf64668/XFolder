package browser

import (
	"errors"
	"os"
	"path/filepath"
)

func (w *Workspace) ExpandedDirectory(index int, revision uint64, parts []string) ([]Entry, error) {
	view, err := w.searchSnapshot(index, revision)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(view.Path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	relative, info, err := treeEntry(root, view, parts)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("请选择文件夹")
	}
	folder, err := root.Open(relative)
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	return readOpenedEntries(folder, view.ShowHidden, view.HideDSStore,
		func(name string) (os.FileInfo, error) { return root.Stat(filepath.Join(relative, name)) },
		func(name string) (os.FileInfo, error) { return root.Lstat(filepath.Join(relative, name)) })
}

func (w *Workspace) ExpandedEntryPath(index int, revision uint64, parts []string) (string, os.FileInfo, error) {
	view, err := w.searchSnapshot(index, revision)
	if err != nil {
		return "", nil, err
	}
	return expandedEntryPath(view, parts)
}

func expandedEntryPath(view Snapshot, parts []string) (string, os.FileInfo, error) {
	root, err := os.OpenRoot(view.Path)
	if err != nil {
		return "", nil, err
	}
	defer root.Close()
	path, info, err := treeEntry(root, view, parts)
	if err != nil {
		return "", nil, err
	}
	if !info.IsDir() && !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		return "", nil, errors.New("无法打开此类项目")
	}
	return filepath.Join(view.Path, path), info, nil
}

// RevealExpandedEntry selects the verified item in its containing folder.
func (w *Workspace) RevealExpandedEntry(index int, revision uint64, parts []string) (SearchLocation, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	result := SearchLocation{Selected: -1}
	view, err := w.checkPaneRevision(index, revision)
	if err != nil {
		return result, err
	}
	root, err := os.OpenRoot(view.Path)
	if err != nil {
		return result, err
	}
	defer root.Close()
	relative, info, err := treeEntry(root, view, parts)
	if err != nil {
		return result, err
	}
	if _, err := w.panes[index].selected().Apply(GoTo, filepath.Join(view.Path, filepath.Dir(relative))); err != nil {
		return result, err
	}
	w.active = index
	w.saveSession()
	result.Pane = w.snapshot(index)
	for row, entry := range result.Pane.Entries {
		if entry.Name == filepath.Base(relative) && entry.info != nil && os.SameFile(info, entry.info) {
			result.Selected = row
			break
		}
	}
	return result, nil
}

func treeEntry(root *os.Root, view Snapshot, parts []string) (string, os.FileInfo, error) {
	if len(parts) == 0 || len(parts) > 64 {
		return "", nil, errors.New("无效的目录层级")
	}
	var expected os.FileInfo
	for _, entry := range view.Entries {
		if entry.Name == parts[0] {
			expected = entry.info
			break
		}
	}
	if expected == nil || !expected.IsDir() {
		return "", nil, errors.New("目录已变化，请刷新列表")
	}
	var relative string
	var info os.FileInfo
	for index, part := range parts {
		if !filepath.IsLocal(part) || filepath.Base(part) != part || part == "." {
			return "", nil, errors.New("无效的目录名称")
		}
		relative = filepath.Join(relative, part)
		found, err := root.Lstat(relative)
		if err != nil {
			return "", nil, err
		}
		if index == 0 && !os.SameFile(expected, found) {
			return "", nil, errors.New("目录已变化，请刷新列表")
		}
		if index+1 < len(parts) && !found.IsDir() {
			return "", nil, errors.New("无法展开链接或非目录项目")
		}
		if skipHidden(part, found, view.ShowHidden, view.HideDSStore) {
			return "", nil, errors.New("此项目当前处于隐藏状态")
		}
		info = found
	}
	return relative, info, nil
}
