package main

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"xfolder/internal/fileops"
)

const folderSizeTTL = 30 * time.Second
const folderSizeCacheLimit = 256

type folderSizeResult struct {
	Bytes     int64 `json:"bytes"`
	ExpiresAt int64 `json:"expiresAt"`
}

type folderSizeCacheEntry struct {
	info os.FileInfo
	folderSizeResult
}

var folderSizeScan = make(chan struct{}, 1)
var folderSizeRequests = make(chan struct{}, 16)
var folderSizeCache = struct {
	sync.Mutex
	entries map[string]folderSizeCacheEntry
}{entries: make(map[string]folderSizeCacheEntry)}

// FolderSize scans a single requested list row. Navigating away invalidates its revision.
func (b *Browser) FolderSize(pane int, revision uint64, row int) (folderSizeResult, error) {
	select {
	case folderSizeRequests <- struct{}{}:
		defer func() { <-folderSizeRequests }()
	default:
		return folderSizeResult{}, errors.New("已有多个目录等待计算，请稍后重试")
	}
	path, info, err := b.workspace.SelectedPath(pane, revision, row)
	if err != nil {
		return folderSizeResult{}, err
	}
	if !info.IsDir() {
		return folderSizeResult{}, errors.New("请选择文件夹")
	}
	return cachedFolderSize(context.Background(), path, info, func() error {
		_, err := b.workspace.PanePath(pane, revision)
		return err
	})
}

func sameFolderSizeSource(expected, current os.FileInfo) bool {
	return current.IsDir() && os.SameFile(expected, current) && expected.ModTime().Equal(current.ModTime())
}

func lookupFolderSize(path string, info os.FileInfo) (folderSizeResult, bool) {
	folderSizeCache.Lock()
	defer folderSizeCache.Unlock()
	entry, ok := folderSizeCache.entries[path]
	if ok && (entry.ExpiresAt <= time.Now().UnixMilli() || !sameFolderSizeSource(info, entry.info)) {
		delete(folderSizeCache.entries, path)
		ok = false
	}
	return entry.folderSizeResult, ok
}

func cachedFolderSize(ctx context.Context, path string, info os.FileInfo, current func() error) (folderSizeResult, error) {
	if err := current(); err != nil {
		return folderSizeResult{}, err
	}
	if result, ok := lookupFolderSize(path, info); ok {
		return result, nil
	}
	select {
	case folderSizeScan <- struct{}{}:
		defer func() { <-folderSizeScan }()
	case <-ctx.Done():
		return folderSizeResult{}, ctx.Err()
	}
	if err := current(); err != nil {
		return folderSizeResult{}, err
	}
	if result, ok := lookupFolderSize(path, info); ok {
		return result, nil
	}
	size, err := scanFolderSize(path, info, current)
	if err != nil {
		return folderSizeResult{}, err
	}
	result := folderSizeResult{Bytes: size, ExpiresAt: time.Now().Add(folderSizeTTL).UnixMilli()}
	folderSizeCache.Lock()
	defer folderSizeCache.Unlock()
	if len(folderSizeCache.entries) >= folderSizeCacheLimit {
		var oldest string
		var expires int64
		for key, entry := range folderSizeCache.entries {
			if oldest == "" || entry.ExpiresAt < expires {
				oldest, expires = key, entry.ExpiresAt
			}
		}
		delete(folderSizeCache.entries, oldest)
	}
	folderSizeCache.entries[path] = folderSizeCacheEntry{info: info, folderSizeResult: result}
	return result, nil
}

func scanFolderSize(path string, expected os.FileInfo, current func() error) (int64, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil {
		return 0, err
	}
	if !sameFolderSizeSource(expected, info) {
		return 0, fileops.ErrSourceChanged
	}
	var total int64
	var scan func(string, os.FileInfo) error
	scan = func(relative string, expected os.FileInfo) error {
		if err := current(); err != nil {
			return err
		}
		dir, err := root.Open(relative)
		if err != nil {
			return err
		}
		defer dir.Close()
		opened, err := dir.Stat()
		if err != nil {
			return err
		}
		if !opened.IsDir() || !os.SameFile(expected, opened) {
			return fileops.ErrSourceChanged
		}
		for {
			if err := current(); err != nil {
				return err
			}
			entries, readErr := dir.ReadDir(128)
			for _, entry := range entries {
				if !entry.IsDir() && !entry.Type().IsRegular() {
					continue
				}
				name := filepath.Join(relative, entry.Name())
				info, err := root.Lstat(name)
				if err != nil {
					return err
				}
				if info.IsDir() {
					if err := scan(name, info); err != nil {
						return err
					}
				} else if info.Mode().IsRegular() {
					if info.Size() > math.MaxInt64-total {
						return errors.New("目录大小超出可显示范围")
					}
					total += info.Size()
				}
			}
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			if readErr != nil {
				return readErr
			}
		}
	}
	if err := scan(".", expected); err != nil {
		return 0, err
	}
	info, err = root.Stat(".")
	if err != nil {
		return 0, err
	}
	if !sameFolderSizeSource(expected, info) {
		return 0, fileops.ErrSourceChanged
	}
	return total, current()
}
