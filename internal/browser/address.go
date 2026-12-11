package browser

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type PathSegment struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type AddressCompletion struct {
	Name   string `json:"name"`
	Insert string `json:"insert"`
	Suffix string `json:"suffix"`
}

type AddressPreferences struct {
	Colored       bool `json:"colored"`
	Bottom        bool `json:"bottom"`
	HideHistory   bool `json:"hideHistory"`
	HideParent    bool `json:"hideParent"`
	HideRefresh   bool `json:"hideRefresh"`
	HideBookmarks bool `json:"hideBookmarks"`
	HideActions   bool `json:"hideActions"`
	ShortHome     bool `json:"shortHome"`
	CollapseTail  bool `json:"collapseTail"`
	ExpandOnHover bool `json:"expandOnHover"`
	Hidden        bool `json:"hidden"`
}

// Older state files keep the previous compact set of address controls.
func (s diskState) addressPreferences() AddressPreferences {
	if s.Address == nil {
		return AddressPreferences{HideRefresh: true, HideBookmarks: true, HideActions: true}
	}
	return *s.Address
}

func (w *Workspace) SaveAddressPreferences(prefs AddressPreferences) error {
	_, err := w.store.update(func(state *diskState) error {
		state.Address = &prefs
		return nil
	})
	return err
}

func pathSegments(path string) []PathSegment {
	segments := []PathSegment{}
	for path != "" {
		parent := filepath.Dir(path)
		if parent == path || path == filepath.VolumeName(path) {
			segments = append(segments, PathSegment{Name: path, Path: path})
			break
		}
		segments = append(segments, PathSegment{Name: filepath.Base(path), Path: path})
		path = parent
	}
	slices.Reverse(segments)
	return segments
}

func (w *Workspace) addressSnapshot(index int, revision uint64) (Snapshot, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if index < 0 || index >= w.visiblePaneCount() {
		return Snapshot{}, fmt.Errorf("unknown pane %d", index)
	}
	view := w.panes[index].selected().view
	if view.Revision != revision {
		return Snapshot{}, fmt.Errorf("pane folder changed")
	}
	return view, nil
}

func (w *Workspace) PanePath(index int, revision uint64) (string, error) {
	view, err := w.addressSnapshot(index, revision)
	return view.Path, err
}

func (w *Workspace) AddressChildren(index int, revision uint64, path string) ([]PathSegment, error) {
	view, err := w.addressSnapshot(index, revision)
	if err != nil {
		return nil, err
	}
	for _, segment := range pathSegments(view.Path) {
		if segment.Path == path {
			return addressDirectories(path, "", view.ShowHidden, 0)
		}
	}
	return nil, fmt.Errorf("folder is outside the current path")
}

func (w *Workspace) OpenAddressDrop(target, source int, revision uint64, row int) (Snapshot, error) {
	return w.openAddressDrop(target, source, revision, row, nil)
}

func (w *Workspace) OpenExpandedAddressDrop(target, source int, revision uint64, parts []string) (Snapshot, error) {
	return w.openAddressDrop(target, source, revision, -1, parts)
}

func (w *Workspace) openAddressDrop(target, source int, revision uint64, row int, parts []string) (Snapshot, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if target < 0 || target >= w.visiblePaneCount() {
		return Snapshot{}, fmt.Errorf("unknown pane %d", target)
	}
	view, err := w.checkPaneRevision(source, revision)
	if err != nil {
		return Snapshot{}, err
	}
	var path string
	if len(parts) != 0 {
		resolved, info, err := expandedEntryPath(view, parts)
		if err != nil {
			return Snapshot{}, err
		}
		if info.IsDir() {
			path = resolved
		}
	} else if row >= 0 && row < len(view.Entries) && view.Entries[row].Directory {
		path = filepath.Join(view.Path, view.Entries[row].Name)
	}
	if path == "" {
		return Snapshot{}, fmt.Errorf("drop a folder to open it")
	}
	if _, err := w.panes[target].selected().Apply(GoTo, path); err != nil {
		return Snapshot{}, err
	}
	w.active = target
	w.saveSession()
	return w.snapshot(target), nil
}

func (w *Workspace) CompleteAddress(index int, revision uint64, before, after string) ([]AddressCompletion, error) {
	view, err := w.addressSnapshot(index, revision)
	if err != nil {
		return nil, err
	}
	dir, prefix := filepath.Split(before)
	separator := string(filepath.Separator)
	if len(dir) > 0 && os.IsPathSeparator(dir[len(dir)-1]) {
		separator = dir[len(dir)-1:]
	}
	// Keep the path after the edited component and use its existing separator.
	suffix := ""
	for i := 0; i < len(after); i++ {
		if os.IsPathSeparator(after[i]) {
			separator, suffix = after[i:i+1], after[i+1:]
			break
		}
	}
	if after == "" && (before == "~" || prefix == "." || prefix == ".." || (before != "" && filepath.VolumeName(before) == before)) {
		dir, prefix = before+separator, ""
	}
	path := view.Path
	if dir != "" {
		path, err = resolve(view.Path, dir)
		if err != nil {
			return nil, err
		}
	}
	const completionLimit = 100
	directories, err := addressDirectories(path, prefix, view.ShowHidden || strings.HasPrefix(prefix, "."), completionLimit)
	if err != nil {
		return nil, err
	}
	items := make([]AddressCompletion, 0, len(directories))
	for _, item := range directories {
		items = append(items, AddressCompletion{Name: item.Name, Insert: dir + item.Name + separator, Suffix: suffix})
	}
	return items, nil
}

func addressDirectories(path, prefix string, showHidden bool, limit int) ([]PathSegment, error) {
	dir, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	folded := strings.ToLower(prefix)
	names := []string{}
	for {
		entries, err := dir.ReadDir(256)
		for _, entry := range entries {
			if !entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
				continue
			}
			name := entry.Name()
			if (!showHidden && strings.HasPrefix(name, ".")) || !strings.HasPrefix(strings.ToLower(name), folded) {
				continue
			}
			if !entry.IsDir() {
				info, err := os.Stat(filepath.Join(path, name))
				if err != nil || !info.IsDir() {
					continue
				}
			}
			names = append(names, name)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	slices.Sort(names)
	if limit > 0 && len(names) > limit {
		names = names[:limit]
	}
	items := make([]PathSegment, 0, len(names))
	for _, name := range names {
		items = append(items, PathSegment{Name: name, Path: filepath.Join(path, name)})
	}
	return items, nil
}
