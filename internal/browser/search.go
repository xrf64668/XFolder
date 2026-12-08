package browser

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
)

type SearchRequest struct {
	Query     string `json:"query"`
	Mode      string `json:"mode"`
	Recursive bool   `json:"recursive"`
}

type SearchHit struct {
	Name      string `json:"name"`
	Relative  string `json:"relative"`
	Directory bool   `json:"directory"`
}

type SearchResult struct {
	Hits    []SearchHit `json:"hits"`
	Limited bool        `json:"limited"`
	Skipped int         `json:"skipped"`
}

type SearchLocation struct {
	Pane     Snapshot `json:"pane"`
	Selected int      `json:"selected"`
}

const searchLimit = 1000

func (w *Workspace) Search(ctx context.Context, index int, revision uint64, request SearchRequest) (SearchResult, error) {
	view, err := w.searchSnapshot(index, revision)
	if err != nil {
		return SearchResult{}, err
	}
	result := SearchResult{Hits: []SearchHit{}}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	match, err := searchMatcher(request)
	if err != nil || match == nil {
		return result, err
	}
	add := func(name, relative string, directory bool) bool {
		if !match(name) {
			return true
		}
		if len(result.Hits) == searchLimit {
			result.Limited = true
			return false
		}
		result.Hits = append(result.Hits, SearchHit{Name: name, Relative: relative, Directory: directory})
		return true
	}
	if !request.Recursive {
		for _, entry := range view.Entries {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			if !add(entry.Name, entry.Name, entry.Directory && !entry.Symlink) {
				break
			}
		}
		return result, nil
	}
	root, err := os.OpenRoot(view.Path)
	if err != nil {
		return result, err
	}
	defer root.Close()
	err = fs.WalkDir(searchFS{root.FS(), ctx}, ".", func(path string, entry fs.DirEntry, walkErr error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if walkErr != nil {
			if path == "." {
				return walkErr
			}
			result.Skipped++
			return nil
		}
		if path == "." {
			return nil
		}
		var info fs.FileInfo
		if !view.ShowHidden && (runtime.GOOS == "darwin" || runtime.GOOS == "windows") && !strings.HasPrefix(entry.Name(), ".") {
			info, _ = entry.Info()
		}
		if skipHidden(entry.Name(), info, view.ShowHidden, view.HideDSStore) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !add(entry.Name(), filepath.FromSlash(path), entry.IsDir()) {
			return fs.SkipAll
		}
		return nil
	})
	return result, err
}

type searchFS struct {
	fs.FS
	ctx context.Context
}

func (s searchFS) ReadDir(name string) ([]fs.DirEntry, error) {
	directory, err := s.Open(name)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	reader := directory.(fs.ReadDirFile)
	var entries []fs.DirEntry
	for {
		if err := s.ctx.Err(); err != nil {
			return nil, err
		}
		batch, err := reader.ReadDir(256)
		entries = append(entries, batch...)
		if errors.Is(err, io.EOF) {
			slices.SortFunc(entries, func(left, right fs.DirEntry) int { return cmp.Compare(left.Name(), right.Name()) })
			return entries, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

func (w *Workspace) searchSnapshot(index int, revision uint64) (Snapshot, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.checkPaneRevision(index, revision)
}

func (w *Workspace) checkPaneRevision(index int, revision uint64) (Snapshot, error) {
	if index < 0 || index >= w.visiblePaneCount() {
		return Snapshot{}, fmt.Errorf("unknown pane %d", index)
	}
	view := w.panes[index].selected().view
	if view.Revision != revision || view.MissingPath != "" {
		return Snapshot{}, errors.New("pane folder changed or is unavailable")
	}
	return view, nil
}

func (w *Workspace) RevealSearch(index int, revision uint64, relative string) (SearchLocation, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	result := SearchLocation{Selected: -1}
	view, err := w.checkPaneRevision(index, revision)
	if err != nil {
		return result, err
	}
	if !filepath.IsLocal(relative) || filepath.Clean(relative) != relative || relative == "." {
		return result, errors.New("invalid search result path")
	}
	root, err := os.OpenRoot(view.Path)
	if err != nil {
		return result, err
	}
	defer root.Close()
	info, err := root.Lstat(relative)
	if err != nil {
		return result, fmt.Errorf("search result no longer available: %w", err)
	}
	target := relative
	if !info.IsDir() {
		target = filepath.Dir(relative)
	}
	if _, err := w.panes[index].selected().Apply(GoTo, filepath.Join(view.Path, target)); err != nil {
		return result, err
	}
	w.active = index
	w.saveSession()
	result.Pane = w.snapshot(index)
	if !info.IsDir() {
		name := filepath.Base(relative)
		for row, entry := range result.Pane.Entries {
			if entry.Name == name && os.SameFile(info, entry.info) {
				result.Selected = row
				break
			}
		}
	}
	return result, nil
}

func searchMatcher(request SearchRequest) (func(string) bool, error) {
	if len(request.Query) > 4096 {
		return nil, errors.New("search query is too long")
	}
	switch request.Mode {
	case "", "keyword":
		terms := strings.Fields(strings.ToLower(request.Query))
		if len(terms) == 0 {
			return nil, nil
		}
		return func(name string) bool {
			name = strings.ToLower(name)
			for _, term := range terms {
				if !strings.Contains(name, term) {
					return false
				}
			}
			return true
		}, nil
	case "glob", "regex":
		if request.Query == "" {
			return nil, nil
		}
		pattern := request.Query
		if request.Mode == "glob" {
			var expression strings.Builder
			expression.WriteString(`(?s)\A`)
			for _, char := range pattern {
				switch char {
				case '*':
					expression.WriteString(".*")
				case '?':
					expression.WriteByte('.')
				default:
					expression.WriteString(regexp.QuoteMeta(string(char)))
				}
			}
			expression.WriteString(`\z`)
			pattern = expression.String()
		}
		expression, err := regexp.Compile("(?i)" + pattern)
		if err != nil {
			return nil, fmt.Errorf("invalid regular expression: %w", err)
		}
		return expression.MatchString, nil
	default:
		return nil, fmt.Errorf("unknown search mode %q", request.Mode)
	}
}

func (w *Workspace) SearchDirectories() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	paths := make([]string, 0, w.visiblePaneCount())
	for index := 0; index < w.visiblePaneCount(); index++ {
		view := w.panes[index].selected().view
		if view.MissingPath == "" && !slices.Contains(paths, view.Path) {
			paths = append(paths, view.Path)
		}
	}
	return paths
}

func (w *Workspace) ActiveDirectory() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	view := w.panes[w.active].selected().view
	if view.MissingPath != "" {
		return ""
	}
	return view.Path
}

func (w *Workspace) RevealPath(pane int, path string, newTab bool) (SearchLocation, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.revealPath(pane, path, newTab)
}

func (w *Workspace) RevealActivePath(path string, newTab bool) (int, SearchLocation, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	pane := w.active
	result, err := w.revealPath(pane, path, newTab)
	return pane, result, err
}

func (w *Workspace) revealPath(pane int, path string, newTab bool) (SearchLocation, error) {
	result := SearchLocation{Selected: -1}
	if pane < 0 || pane >= w.visiblePaneCount() || !filepath.IsAbs(path) {
		return result, errors.New("invalid pane or result path")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return result, err
	}
	target := path
	if !info.IsDir() {
		target = filepath.Dir(path)
	}
	group := &w.panes[pane]
	current := group.selected()
	if newTab {
		tab, err := loadTab(savedTab{Path: target, ViewMode: current.view.ViewMode, ShowHidden: current.view.ShowHidden}, w.defaults[min(pane, 1)])
		if err != nil {
			return result, err
		}
		if err := w.applyTabHiddenOptions(tab, false); err != nil {
			return result, err
		}
		group.tabs = append(group.tabs, tab)
		group.active = len(group.tabs) - 1
	} else if _, err := current.Apply(GoTo, target); err != nil {
		return result, err
	}
	w.active = pane
	w.saveSession()
	result.Pane = w.snapshot(pane)
	if !info.IsDir() {
		for index, entry := range result.Pane.Entries {
			if entry.Name == filepath.Base(path) && entry.info != nil && os.SameFile(info, entry.info) {
				result.Selected = index
				break
			}
		}
	}
	return result, nil
}
