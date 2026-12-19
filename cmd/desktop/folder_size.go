package main

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"sync"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"xfolder/internal/fileops"
)

const automaticSizeBudget = 200 * time.Millisecond
const folderSizeTTL = 30 * time.Second
const folderSizeCacheLimit = 256

type selectionSizeJob struct {
	ticket uint64
	cancel context.CancelFunc
}

type folderSizeResult struct {
	Limited   bool  `json:"limited,omitempty"`
	Skipped   int   `json:"skipped,omitempty"`
	Bytes     int64 `json:"bytes"`
	ExpiresAt int64 `json:"expiresAt"`
}

type folderSizeCacheEntry struct {
	info os.FileInfo
	folderSizeResult
}

var folderSizeScan = make(chan struct{}, 2)
var folderSizeRequests = make(chan struct{}, 16)
var folderSizeCache = struct {
	sync.Mutex
	running map[string]chan struct{}
	entries map[string]folderSizeCacheEntry
}{entries: make(map[string]folderSizeCacheEntry), running: make(map[string]chan struct{})}

func (b *Browser) FolderSizes(pane int, revision uint64, rows []int, ticket uint64, full bool) (folderSizeResult, error) {
	if pane < 0 || pane >= len(b.sizes) {
		return folderSizeResult{}, errors.New("unknown pane")
	}
	var ctx context.Context
	var cancel context.CancelFunc
	if full {
		ctx, cancel = context.WithCancel(context.Background())
	} else {
		// One budget for the whole selection, including contention for a scan slot.
		ctx, cancel = context.WithTimeout(context.Background(), automaticSizeBudget)
	}
	job := &selectionSizeJob{ticket: ticket, cancel: cancel}
	b.mu.Lock()
	if previous := b.sizes[pane]; previous != nil {
		previous.cancel()
	}
	b.sizes[pane] = job
	b.mu.Unlock()
	defer func() {
		cancel()
		b.mu.Lock()
		if b.sizes[pane] == job {
			b.sizes[pane] = nil
		}
		b.mu.Unlock()
	}()
	var progress func(int64)
	if full && b.ctx != nil {
		var last time.Time
		progress = func(bytes int64) {
			if time.Since(last) >= 350*time.Millisecond {
				wailsruntime.EventsEmit(b.ctx, "xfolder:selection-size", pane, ticket, bytes)
				last = time.Now()
			}
		}
	}
	size, err := b.selectionSize(ctx, pane, revision, rows, progress)
	if !full && errors.Is(err, context.DeadlineExceeded) {
		return folderSizeResult{Limited: true}, nil
	}
	return size, err
}

func (b *Browser) selectionSize(ctx context.Context, pane int, revision uint64, rows []int, progress func(int64)) (folderSizeResult, error) {
	var size folderSizeResult
	var report func(int64)
	if progress != nil {
		report = func(bytes int64) { progress(size.Bytes + bytes) }
	}
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return folderSizeResult{}, err
		}
		path, expected, err := b.workspace.SelectedPath(pane, revision, row)
		if err != nil {
			return folderSizeResult{}, err
		}
		if !expected.IsDir() {
			continue
		}
		result, err := cachedFolderSize(ctx, path, expected, ctx.Err, report)
		if err != nil {
			return folderSizeResult{}, err
		}
		if result.Bytes > math.MaxInt64-size.Bytes {
			return folderSizeResult{}, errors.New("目录大小超出可显示范围")
		}
		size.Bytes += result.Bytes
		size.Skipped += result.Skipped
	}
	return size, nil
}

func (b *Browser) CancelFolderSizes(pane int, ticket uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if pane >= 0 && pane < len(b.sizes) && b.sizes[pane] != nil && b.sizes[pane].ticket == ticket {
		b.sizes[pane].cancel()
	}
}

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
	}, func(bytes int64) {
		if b.ctx != nil {
			wailsruntime.EventsEmit(b.ctx, "xfolder:folder-size", pane, revision, row, bytes)
		}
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

func cachedFolderSize(ctx context.Context, path string, info os.FileInfo, current func() error, progress func(int64)) (folderSizeResult, error) {
	// A selection total and a size-column click can request the same folder.
	// Wait for its cache entry without taking up another scan slot.
	for {
		if err := current(); err != nil {
			return folderSizeResult{}, err
		}
		if result, ok := lookupFolderSize(path, info); ok {
			return result, nil
		}
		folderSizeCache.Lock()
		wait := folderSizeCache.running[path]
		if wait == nil {
			wait = make(chan struct{})
			folderSizeCache.running[path] = wait
			folderSizeCache.Unlock()
			defer func() {
				folderSizeCache.Lock()
				delete(folderSizeCache.running, path)
				close(wait)
				folderSizeCache.Unlock()
			}()
			break
		}
		folderSizeCache.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return folderSizeResult{}, ctx.Err()
		}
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
	result, err := scanFolderSize(path, info, current, progress)
	if err != nil {
		return folderSizeResult{}, err
	}
	result.ExpiresAt = time.Now().Add(folderSizeTTL).UnixMilli()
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

func scanFolderSize(path string, expected os.FileInfo, current func() error, progress func(int64)) (folderSizeResult, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return folderSizeResult{}, err
	}
	defer root.Close()
	info, err := root.Stat(".")
	if err != nil {
		return folderSizeResult{}, err
	}
	if !sameFolderSizeSource(expected, info) {
		return folderSizeResult{}, fileops.ErrSourceChanged
	}
	var result folderSizeResult
	var lastProgress time.Time
	var scan func(*os.Root, os.FileInfo) error
	scan = func(parent *os.Root, expected os.FileInfo) error {
		if err := current(); err != nil {
			return err
		}
		dir, err := parent.Open(".")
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
			if progress != nil && time.Since(lastProgress) >= 350*time.Millisecond {
				progress(result.Bytes)
				lastProgress = time.Now()
			}
			// Readdir obtains metadata relative to this open directory. Avoid
			// walking every ancestor again for each file in a deep tree.
			entries, readErr := dir.Readdir(128)
			for _, info := range entries {
				if info.IsDir() {
					child, err := parent.OpenRoot(info.Name())
					if err == nil {
						err = scan(child, info)
						child.Close()
					}
					if err != nil {
						if errors.Is(err, os.ErrPermission) || errors.Is(err, os.ErrNotExist) {
							result.Skipped++
							continue
						}
						return err
					}
				} else if info.Mode().IsRegular() {
					if info.Size() > math.MaxInt64-result.Bytes {
						return errors.New("目录大小超出可显示范围")
					}
					result.Bytes += info.Size()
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
	if err := scan(root, expected); err != nil {
		return folderSizeResult{}, err
	}
	info, err = root.Stat(".")
	if err != nil {
		return folderSizeResult{}, err
	}
	if !sameFolderSizeSource(expected, info) {
		return folderSizeResult{}, fileops.ErrSourceChanged
	}
	return result, current()
}
