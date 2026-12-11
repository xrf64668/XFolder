package main

import (
	"errors"
	"os"
)

func (b *Browser) StartFileDrag(pane int, revision uint64, rows []int, sequence int) (bool, error) {
	if len(rows) == 0 || len(rows) > 4096 || sequence <= 0 || sequence > 1<<31-1 {
		return false, errors.New("拖放项目无效")
	}
	paths := make([]string, 0, len(rows))
	for _, row := range rows {
		path, info, err := b.workspace.SelectedPath(pane, revision, row)
		if err != nil {
			return false, err
		}
		if !info.Mode().IsRegular() && !info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			return false, errors.New("请选择可拖放的文件或文件夹")
		}
		paths = append(paths, path)
	}
	return startNativeFileDrag(paths, sequence)
}

func (b *Browser) StartExpandedFileDrag(pane int, revision uint64, parts []string, sequence int) (bool, error) {
	if len(parts) < 2 || sequence <= 0 || sequence > 1<<31-1 {
		return false, errors.New("拖放项目无效")
	}
	path, _, err := b.workspace.ExpandedEntryPath(pane, revision, parts)
	if err != nil {
		return false, err
	}
	return startNativeFileDrag([]string{path}, sequence)
}
