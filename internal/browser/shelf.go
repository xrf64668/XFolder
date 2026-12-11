package browser

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"xfolder/internal/fileops"
)

type ShelfItem struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Unavailable bool   `json:"unavailable"`
}

type shelfRecord struct {
	Path     string `json:"path"`
	Identity string `json:"identity"`
	Cached   bool   `json:"cached,omitempty"`
	info     fs.FileInfo
}

const shelfSessionIdentity = "session:"

func (w *Workspace) ShelfItems() ([]ShelfItem, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	items, err := w.readShelf()
	return shelfView(items), err
}

func (w *Workspace) readShelf() ([]shelfRecord, error) {
	if w.store.path == "" {
		return w.shelf, nil
	}
	state, err := w.store.read()
	return w.restoreShelfInfo(state.Shelf), err
}

func (w *Workspace) restoreShelfInfo(items []shelfRecord) []shelfRecord {
	for i := range items {
		if !strings.HasPrefix(items[i].Identity, shelfSessionIdentity) {
			continue
		}
		if saved := slices.IndexFunc(w.shelf, func(item shelfRecord) bool { return item.Identity == items[i].Identity }); saved >= 0 {
			items[i].info = w.shelf[saved].info
		}
	}
	return items
}

func (w *Workspace) updateShelf(change func([]shelfRecord) ([]shelfRecord, error)) ([]ShelfItem, error) {
	if w.store.path == "" {
		next, err := change(slices.Clone(w.shelf))
		if err == nil {
			w.shelf = next
		}
		return shelfView(w.shelf), err
	}
	var previous, next []shelfRecord
	_, err := w.store.updateAndThen(func(state *diskState) error {
		state.Shelf = w.restoreShelfInfo(state.Shelf)
		previous = slices.Clone(state.Shelf)
		var err error
		next, err = change(state.Shelf)
		if err == nil {
			state.Shelf = next
		}
		return err
	}, func() {
		for _, item := range previous {
			if item.Cached && !slices.ContainsFunc(next, func(record shelfRecord) bool { return record.Path == item.Path }) {
				w.removeShelfCache(item)
			}
		}
	})
	if err != nil {
		return nil, err
	}
	w.shelf = w.shelf[:0]
	for _, item := range next {
		if item.info != nil && strings.HasPrefix(item.Identity, shelfSessionIdentity) {
			w.shelf = append(w.shelf, item)
		}
	}
	return shelfView(next), nil
}

func (w *Workspace) ChangeShelf(action string, pane int, revision uint64, rows []int, external []string) ([]ShelfItem, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch action {
	case "clear":
		return w.updateShelf(func([]shelfRecord) ([]shelfRecord, error) { return nil, nil })
	case "remove":
		return w.updateShelf(func(items []shelfRecord) ([]shelfRecord, error) {
			return slices.DeleteFunc(items, func(item shelfRecord) bool { return slices.Contains(external, item.Path) }), nil
		})
	case "add":
		var additions []shelfRecord
		if len(rows) > 0 {
			view, err := w.checkPaneRevision(pane, revision)
			if err != nil {
				return nil, err
			}
			for _, row := range rows {
				if row < 0 || row >= len(view.Entries) {
					return nil, fileops.ErrSourceChanged
				}
				entry := view.Entries[row]
				additions = append(additions, shelfRecord{Path: filepath.Join(view.Path, entry.Name), info: entry.info})
			}
		}
		for _, path := range external {
			if !filepath.IsAbs(path) || filepath.Dir(path) == path {
				return nil, errors.New("choose a file or folder instead of a drive root")
			}
			path = filepath.Clean(path)
			info, err := os.Lstat(path)
			if err != nil {
				return nil, err
			}
			additions = append(additions, shelfRecord{Path: path, info: info})
		}
		return w.addShelfRecords(additions)
	default:
		return nil, errors.New("unknown shelf action")
	}
}

func (w *Workspace) AddExpandedToShelf(pane int, revision uint64, parts []string) ([]ShelfItem, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	view, err := w.checkPaneRevision(pane, revision)
	if err != nil {
		return nil, err
	}
	path, info, err := expandedEntryPath(view, parts)
	if err != nil {
		return nil, err
	}
	return w.addShelfRecords([]shelfRecord{{Path: path, info: info}})
}

func (w *Workspace) addShelfRecords(additions []shelfRecord) ([]ShelfItem, error) {
	return w.updateShelf(func(items []shelfRecord) ([]shelfRecord, error) {
		for _, item := range additions {
			info, err := os.Lstat(item.Path)
			if err != nil || !item.matches(info) {
				return nil, fileops.ErrSourceChanged
			}
			item.Identity = fileops.StableFileIdentity(item.Path, info)
			if w.store.path != "" && item.Identity == "" {
				// Without a stable identifier, keep the original available in this process only.
				item.Identity = shelfSessionIdentity + rand.Text()
			}
			i := slices.IndexFunc(items, func(existing shelfRecord) bool { return existing.Path == item.Path })
			if i < 0 {
				items = append(items, item)
			} else {
				item.Cached = item.Cached || items[i].Cached && items[i].matches(info)
				items[i] = item
			}
		}
		return items, nil
	})
}

func (item shelfRecord) matches(info fs.FileInfo) bool {
	if info == nil {
		return false
	}
	if item.Identity != "" && !strings.HasPrefix(item.Identity, shelfSessionIdentity) {
		return fileops.StableFileIdentity(item.Path, info) == item.Identity
	}
	return item.info != nil && os.SameFile(item.info, info)
}

func shelfView(items []shelfRecord) []ShelfItem {
	view := make([]ShelfItem, 0, len(items))
	for _, item := range items {
		info, _ := os.Lstat(item.Path)
		view = append(view, ShelfItem{Name: filepath.Base(item.Path), Path: item.Path, Unavailable: !item.matches(info)})
	}
	return view
}

func (w *Workspace) shelfRequests(operation Operation, panes []Snapshot) ([]fileops.Request, []shelfRecord, error) {
	if len(operation.Paths) != 0 || len(operation.Rows) != 0 {
		return nil, nil, errors.New("shelf transfers require only shelf paths")
	}
	items, err := w.readShelf()
	if err != nil {
		return nil, nil, err
	}
	operation.Paths = operation.Shelf
	requests, err := operation.requests(panes)
	if err != nil {
		return nil, nil, err
	}
	sources := make([]shelfRecord, 0, len(requests))
	checked := make(map[string]bool, len(operation.Shelf))
	for i, path := range operation.Shelf {
		index := slices.IndexFunc(items, func(item shelfRecord) bool { return item.Path == path })
		if index < 0 || checked[path] {
			return nil, nil, errors.New("shelf selection changed")
		}
		if !items[index].matches(requests[i].SourceInfo) {
			return nil, nil, fileops.ErrSourceChanged
		}
		sources = append(sources, items[index])
		checked[path] = true
	}
	return requests, sources, nil
}

func (w *Workspace) removeMovedShelfItems(moved []shelfRecord) error {
	_, err := w.updateShelf(func(items []shelfRecord) ([]shelfRecord, error) {
		return slices.DeleteFunc(items, func(item shelfRecord) bool {
			return slices.ContainsFunc(moved, func(source shelfRecord) bool {
				return item.Path == source.Path && item.Identity == source.Identity
			})
		}), nil
	})
	return err
}

func (w *Workspace) RenameShelf(ctx context.Context, path, name string) ([]ShelfItem, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.renameShelf(ctx, path, name)
}

func (w *Workspace) RenameShelfBatch(ctx context.Context, paths, names []string) ([]ShelfItem, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(paths) == 0 || len(paths) > 100 || len(paths) != len(names) {
		return nil, errors.New("choose up to 100 paths and provide a name for each")
	}
	records, err := w.readShelf()
	if err != nil {
		return nil, err
	}
	groups := make(map[string][]fileops.RenameItem)
	for i, source := range paths {
		index := slices.IndexFunc(records, func(item shelfRecord) bool { return item.Path == source })
		info, err := os.Lstat(source)
		if err != nil || index < 0 || !records[index].matches(info) {
			return nil, fileops.ErrSourceChanged
		}
		dir, err := filepath.EvalSymlinks(filepath.Dir(source))
		if err != nil {
			return nil, err
		}
		groups[dir] = append(groups[dir], fileops.RenameItem{From: filepath.Base(source), To: names[i], Info: info})
	}
	for dir, group := range groups {
		if err := fileops.ValidateRenames(dir, group); err != nil {
			return nil, err
		}
		for _, item := range group {
			if item.From == item.To {
				continue
			}
			for _, other := range group {
				if item.To == other.From {
					return nil, fmt.Errorf("%s: %w", item.To, os.ErrExist)
				}
			}
			if item.Info.IsDir() {
				source := filepath.Join(dir, item.From)
				for otherDir := range groups {
					relative, err := filepath.Rel(source, otherDir)
					if err == nil && filepath.IsLocal(relative) {
						return nil, errors.New("rename parent folders and their descendants separately")
					}
				}
			}
		}
	}
	view := shelfView(records)
	changed := 0
	for i, source := range paths {
		if filepath.Base(source) == names[i] {
			continue
		}
		next, err := w.renameShelf(ctx, source, names[i])
		if err != nil {
			return view, fmt.Errorf("%d changes saved before a failure: %w", changed, err)
		}
		view = next
		changed++
	}
	return view, nil
}

func (w *Workspace) renameShelf(ctx context.Context, path, name string) ([]ShelfItem, error) {
	var request fileops.Request
	var renamed fileops.Result
	view, err := w.updateShelf(func(items []shelfRecord) ([]shelfRecord, error) {
		index := slices.IndexFunc(items, func(item shelfRecord) bool { return item.Path == path })
		if index < 0 {
			return nil, errors.New("shelf selection changed")
		}
		item := &items[index]
		info, err := os.Lstat(path)
		if err != nil || !item.matches(info) {
			return nil, fileops.ErrSourceChanged
		}
		request = fileops.Request{Action: fileops.Rename, SourceDir: filepath.Dir(path), Name: filepath.Base(path), NewName: name, SourceInfo: info}
		renamed, err = fileops.Run(ctx, request)
		if err != nil {
			return nil, err
		}
		item.Path = filepath.Join(request.SourceDir, name)
		if info, err := os.Lstat(item.Path); err != nil || !item.matches(info) {
			return nil, fileops.ErrSourceChanged
		}
		return items, nil
	})
	if renamed.Destination == "" {
		return view, err
	}
	if err != nil {
		restore := fileops.Request{Action: fileops.Rename, SourceDir: filepath.Dir(renamed.Destination), Name: name, NewName: request.Name, SourceInfo: request.SourceInfo}
		if _, restoreErr := fileops.Run(context.Background(), restore); restoreErr != nil {
			return nil, errors.Join(err, fmt.Errorf("the file was renamed to %s and could not be restored: %w", renamed.Destination, restoreErr))
		}
		return nil, fmt.Errorf("the rename was rolled back because the shelf could not be saved: %w", err)
	}
	if logErr := w.recordOperation(FileOperationLog{Time: time.Now(), Action: fileops.Rename, Requested: 1, Completed: 1,
		Items: []OperationItemLog{operationItemRecord(request, renamed, nil)}}); logErr != nil {
		w.stateError = w.formatStateError(logErr)
	}
	return view, nil
}

func (w *Workspace) ShelfCacheFolder() (string, error) {
	if w.store.path == "" {
		return "", errors.New("shelf storage is unavailable")
	}
	root := filepath.Join(filepath.Dir(w.store.path), "shelf")
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", err
	}
	info, err := os.Lstat(root)
	if err != nil || !info.IsDir() {
		return "", errors.New("shelf storage is unavailable")
	}
	return os.MkdirTemp(root, "item-")
}

func (w *Workspace) ImportShelfFile(path string) ([]ShelfItem, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.isShelfCacheFile(path) {
		return nil, errors.New("shelf import is outside the cache")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("shelf import must be a regular file")
	}
	view, err := w.addShelfRecords([]shelfRecord{{Path: path, info: info, Cached: true}})
	if err != nil {
		w.removeShelfCache(shelfRecord{Path: path, info: info, Cached: true})
	}
	return view, err
}

func (w *Workspace) isShelfCacheFile(path string) bool {
	if w.store.path == "" || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return false
	}
	folder := filepath.Dir(path)
	root := filepath.Join(filepath.Dir(w.store.path), "shelf")
	if filepath.Dir(folder) != root || !strings.HasPrefix(filepath.Base(folder), "item-") {
		return false
	}
	for _, directory := range []string{root, folder} {
		info, err := os.Lstat(directory)
		if err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

func (w *Workspace) removeShelfCache(item shelfRecord) {
	if !item.Cached || !w.isShelfCacheFile(item.Path) {
		return
	}
	info, err := os.Lstat(item.Path)
	if err == nil && item.matches(info) {
		_ = os.Remove(item.Path)
	}
	_ = os.Remove(filepath.Dir(item.Path))
}

func (w *Workspace) ShelfSelection(paths []string) ([]ShelfItem, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	items, err := w.readShelf()
	if err != nil {
		return nil, err
	}
	selected := make([]ShelfItem, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	view := shelfView(items)
	for _, path := range paths {
		index := slices.IndexFunc(view, func(item ShelfItem) bool { return item.Path == path })
		if index < 0 || seen[path] || view[index].Unavailable {
			return nil, errors.New("the shelf selection changed or contains an unavailable item")
		}
		selected = append(selected, view[index])
		seen[path] = true
	}
	return selected, nil
}
