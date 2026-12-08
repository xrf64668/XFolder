package main

import (
	"errors"
	"os"
)

func (b *Browser) ShareSelected(pane int, revision uint64, rows []int) error {
	paths := make([]string, 0, len(rows))
	for _, row := range rows {
		path, _, err := b.workspace.SelectedPath(pane, revision, row)
		if err != nil {
			return err
		}
		paths = append(paths, path)
	}
	return shareItemPaths(paths)
}

func (b *Browser) ShareShelf(paths []string) error {
	items, err := b.workspace.ShelfSelection(paths)
	if err != nil {
		return err
	}
	values := make([]string, 0, len(items))
	for _, item := range items {
		values = append(values, item.Path)
	}
	return shareItemPaths(values)
}

func (b *Browser) ShelfHashes(paths []string) ([]fileHashes, error) {
	if len(paths) == 0 || len(paths) > 32 {
		return nil, errors.New("select between one and 32 files to hash")
	}
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return nil, err
	}
	defer finish()
	items, err := b.workspace.ShelfSelection(paths)
	if err != nil {
		return nil, err
	}
	result := make([]fileHashes, 0, len(items))
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := os.Lstat(item.Path)
		if err != nil {
			return nil, err
		}
		value, err := digestFile(item.Path, info)
		if err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, nil
}
