package browser

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Action string

const (
	View         Action = "view"
	GoTo         Action = "go"
	Enter        Action = "enter"
	Back         Action = "back"
	Forward      Action = "forward"
	Parent       Action = "parent"
	Home         Action = "home"
	Refresh      Action = "refresh"
	ToggleHidden Action = "toggle-hidden"
	setHidden    Action = "set-hidden"
	NewTab       Action = "new-tab"
	SelectTab    Action = "select-tab"
	CloseTab     Action = "close-tab"
	AdoptFolder  Action = "adopt-folder"
	SetView      Action = "set-view"
)

var snapshotRevision atomic.Uint64
var tabIdentifier atomic.Uint64

type Entry struct {
	Name      string    `json:"name"`
	Directory bool      `json:"directory"`
	Symlink   bool      `json:"symlink"`
	HasInfo   bool      `json:"hasInfo"`
	Size      int64     `json:"size"`
	Modified  time.Time `json:"modified"`
	Mode      string    `json:"mode"`
	info      os.FileInfo
}

type Snapshot struct {
	Revision     uint64        `json:"revision"`
	Path         string        `json:"path"`
	Breadcrumbs  []PathSegment `json:"breadcrumbs"`
	Entries      []Entry       `json:"entries"`
	CanBack      bool          `json:"canBack"`
	CanForward   bool          `json:"canForward"`
	CanParent    bool          `json:"canParent"`
	ShowHidden   bool          `json:"showHidden"`
	HideDSStore  bool          `json:"-"`
	MissingPath  string        `json:"missingPath"`
	TabID        uint64        `json:"tabId"`
	Tabs         []Tab         `json:"tabs"`
	ActiveTab    int           `json:"activeTab"`
	StateError   string        `json:"stateError"`
	ViewMode     string        `json:"viewMode"`
	StartingPath string        `json:"startingPath"`
}

type Tab struct {
	ID          uint64 `json:"id"`
	Path        string `json:"path"`
	Unavailable bool   `json:"unavailable"`
}

type Pane struct {
	mu       sync.Mutex
	view     Snapshot
	history  []string
	index    int
	fallback string
}

func NewPane(path string) (*Pane, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	pane := &Pane{view: Snapshot{TabID: tabIdentifier.Add(1)}}
	if _, err := pane.Apply(GoTo, path); err != nil {
		return nil, err
	}
	return pane, nil
}

// Apply publishes a new snapshot only after the destination has been read.
func (p *Pane) Apply(action Action, value string) (Snapshot, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	path, index, hidden := p.view.Path, p.index, p.view.ShowHidden
	missing := ""
	switch action {
	case View:
		return p.view, nil
	case SetView:
		if !validViewMode(value) {
			return p.view, fmt.Errorf("unknown view mode %q", value)
		}
		p.view.ViewMode = value
		return p.view, nil
	case GoTo, Home:
		if action == Home {
			value = "~"
		}
		resolved, err := resolve(path, value)
		if err != nil {
			return p.view, err
		}
		path = resolved
	case Enter:
		if value == "" || value == "." || value == ".." || filepath.Base(value) != value || filepath.VolumeName(value) != "" {
			return p.view, fmt.Errorf("invalid entry name %q", value)
		}
		path = filepath.Join(path, value)
	case Back:
		if !p.view.CanBack {
			return p.view, nil
		}
		index--
		path = p.history[index]
	case Forward:
		if !p.view.CanForward {
			return p.view, nil
		}
		index++
		path = p.history[index]
	case Parent:
		path = filepath.Dir(path)
	case Refresh:
		path = p.intendedPath()
	case AdoptFolder:
		if p.view.MissingPath == "" {
			return p.view, nil
		}
	case ToggleHidden, setHidden:
		hidden = action == ToggleHidden && !hidden || action == setHidden && value == "true"
		missing = p.view.MissingPath
	default:
		return p.view, fmt.Errorf("unknown browser action %q", action)
	}

	entries, err := readEntries(path, hidden, p.view.HideDSStore)
	if err != nil && (action == Refresh || action == Back || action == Forward || action == setHidden) {
		missing = path
		path, entries, err = availableParent(path, hidden, p.view.HideDSStore, err)
		if err != nil && p.fallback != "" {
			path = p.fallback
			entries, err = readEntries(path, hidden, p.view.HideDSStore)
			if err != nil {
				path, entries, err = availableParent(path, hidden, p.view.HideDSStore, err)
			}
		}
	}
	if err != nil {
		return p.view, err
	}
	if action != Back && action != Forward && action != Refresh && action != ToggleHidden && action != setHidden && path != p.intendedPath() {
		if len(p.history) > 0 {
			p.history = p.history[:p.index+1]
		}
		p.history = append(p.history, path)
		index = len(p.history) - 1
	}
	p.index = index
	p.view = Snapshot{
		Revision: snapshotRevision.Add(1), TabID: p.view.TabID,
		Path: path, Entries: entries, ShowHidden: hidden, HideDSStore: p.view.HideDSStore,
		MissingPath: missing, ViewMode: p.view.ViewMode,
		CanBack: index > 0, CanForward: index+1 < len(p.history), CanParent: filepath.Dir(path) != path,
	}
	return p.view, nil
}

func (p *Pane) intendedPath() string {
	if p.view.MissingPath != "" {
		return p.view.MissingPath
	}
	return p.view.Path
}

func availableParent(path string, hidden, hideDSStore bool, original error) (string, []Entry, error) {
	for parent := filepath.Dir(path); parent != path; parent = filepath.Dir(path) {
		entries, err := readEntries(parent, hidden, hideDSStore)
		if err == nil {
			return parent, entries, nil
		}
		path = parent
	}
	return "", nil, original
}

func resolve(current, input string) (string, error) {
	if input == "" {
		return "", fmt.Errorf("enter a folder path")
	}
	if input == "~" || strings.HasPrefix(input, "~/") || strings.HasPrefix(input, "~"+string(filepath.Separator)) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, input[1:]), nil
	}
	if filepath.IsAbs(input) {
		return filepath.Clean(input), nil
	}
	if filepath.VolumeName(input) != "" {
		return "", fmt.Errorf("use an absolute path or a path relative to the current folder")
	}
	if os.IsPathSeparator(input[0]) {
		return filepath.Clean(filepath.VolumeName(current) + input), nil
	}
	return filepath.Join(current, input), nil
}

func readEntries(path string, showHidden, hideDSStore bool) ([]Entry, error) {
	folder, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	return readOpenedEntries(folder, showHidden, hideDSStore, func(name string) (os.FileInfo, error) {
		return os.Stat(filepath.Join(path, name))
	}, nil)
}

func readOpenedEntries(folder *os.File, showHidden, hideDSStore bool, stat, lstat func(string) (os.FileInfo, error)) ([]Entry, error) {
	items, err := folder.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	type sortEntry struct {
		item      os.DirEntry
		fold      string
		directory bool
	}
	matched := make([]sortEntry, 0, len(items))
	for _, item := range items {
		if skipHidden(item.Name(), nil, showHidden, hideDSStore) {
			continue
		}
		directory := item.IsDir()
		if item.Type()&os.ModeSymlink != 0 {
			target, err := stat(item.Name())
			directory = err == nil && target.IsDir()
		}
		matched = append(matched, sortEntry{item, strings.ToLower(item.Name()), directory})
	}
	slices.SortFunc(matched, func(left, right sortEntry) int {
		if left.directory != right.directory {
			if left.directory {
				return -1
			}
			return 1
		}
		if order := cmp.Compare(left.fold, right.fold); order != 0 {
			return order
		}
		return cmp.Compare(left.item.Name(), right.item.Name())
	})
	entries := make([]Entry, 0, len(matched))
	for _, match := range matched {
		item := match.item
		var info os.FileInfo
		var err error
		if lstat != nil {
			info, err = lstat(item.Name())
		} else {
			info, err = item.Info()
		}
		if skipHidden(item.Name(), info, showHidden, hideDSStore) {
			continue
		}
		entry := Entry{Name: item.Name(), Directory: match.directory, Symlink: item.Type()&os.ModeSymlink != 0}
		if err == nil {
			entry.HasInfo, entry.Size, entry.Modified = true, info.Size(), info.ModTime()
			entry.Mode = displayMode(info.Mode())
			entry.info = info
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func displayMode(mode os.FileMode) string {
	text := mode.Perm().String()
	permissions := []byte(text)
	switch mode.Type() &^ os.ModeIrregular {
	case os.ModeDir:
		permissions[0] = 'd'
	case os.ModeSymlink:
		permissions[0] = 'l'
	case os.ModeNamedPipe:
		permissions[0] = 'p'
	case os.ModeSocket:
		permissions[0] = 's'
	case os.ModeDevice | os.ModeCharDevice:
		permissions[0] = 'c'
	case os.ModeDevice:
		permissions[0] = 'b'
	}
	for _, bit := range []struct {
		mode      os.FileMode
		index     int
		character byte
	}{
		{os.ModeSetuid, 3, 's'}, {os.ModeSetgid, 6, 's'}, {os.ModeSticky, 9, 't'},
	} {
		if mode&bit.mode != 0 {
			if permissions[bit.index] == '-' {
				bit.character -= 'a' - 'A'
			}
			permissions[bit.index] = bit.character
		}
	}
	return string(permissions)
}
