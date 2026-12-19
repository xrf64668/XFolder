package browser

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"xfolder/internal/remote"
)

type savedTab struct {
	Path       string   `json:"path"`
	History    []string `json:"history"`
	Index      int      `json:"index"`
	ShowHidden bool     `json:"showHidden"`
	ViewMode   string   `json:"viewMode,omitempty"`
}

type savedPane struct {
	Tabs   []savedTab `json:"tabs"`
	Active int        `json:"active"`
	Start  string     `json:"start,omitempty"`
}

type savedWorkspace struct {
	Panes      []savedPane           `json:"panes"`
	Layout     Layout                `json:"layout,omitempty"`
	Sidebar    *bool                 `json:"sidebar,omitempty"`
	ActivePane int                   `json:"activePane"`
	PaneTracks map[Layout]PaneTracks `json:"paneTracks,omitempty"`
}

type namedWorkspace struct {
	Name      string         `json:"name"`
	Workspace savedWorkspace `json:"workspace"`
}

type diskState struct {
	Version         int                        `json:"version"`
	MainWindow      *WindowSize                `json:"mainWindow,omitempty"`
	GlobalHidden    bool                       `json:"globalHidden,omitempty"`
	WindowTabs      []savedWorkspace           `json:"windowTabs,omitempty"`
	ActiveWindowTab int                        `json:"activeWindowTab,omitempty"`
	Session         savedWorkspace             `json:"session"`
	BookmarkDetails map[string]BookmarkDetails `json:"bookmarkDetails,omitempty"`
	BookmarkGroups  []BookmarkGroup            `json:"bookmarkGroups,omitempty"`
	Bookmarks       []string                   `json:"bookmarks"`
	Workspaces      []namedWorkspace           `json:"workspaces"`
	Address         *AddressPreferences        `json:"address,omitempty"`
	Browse          *BrowsePreferences         `json:"browse,omitempty"`
	Templates       *[]FileTemplate            `json:"templates,omitempty"`
	ServerProfiles  []remote.Profile           `json:"serverProfiles,omitempty"`
	Spotlight       *SpotlightPreferences      `json:"spotlight,omitempty"`
	Archive         *ArchivePreferences        `json:"archive,omitempty"`
	FileColors      *FileColorPreferences      `json:"fileColors,omitempty"`
	FolderDisplays  map[string]FolderDisplay   `json:"folderDisplays,omitempty"`
	Operations      []FileOperationLog         `json:"operations,omitempty"`
	Recoveries      []FileRecovery             `json:"recoveries,omitempty"`
	Commands        *CommandPreferences        `json:"commands,omitempty"`
	QuickLaunches   []QuickLaunch              `json:"quickLaunches,omitempty"`
	SyncPresets     []SyncPreset               `json:"syncPresets,omitempty"`
	RenameHistory   []RenameLog                `json:"renameHistory,omitempty"`
	RenamePresets   []RenameRule               `json:"renamePresets,omitempty"`
	RecentFolders   []string                   `json:"recentFolders,omitempty"`
	RecentFiles     []string                   `json:"recentFiles,omitempty"`
	LegacyShelf     json.RawMessage            `json:"shelf,omitempty"`
}

type stateStore struct{ path string }

// WindowSize is shared by all workspace layouts, in logical screen units.
type WindowSize struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

func (s WindowSize) valid() bool {
	return s.Width >= 640 && s.Height >= 500 && s.Width <= 32768 && s.Height <= 32768
}

func (w *Workspace) MainWindowSize() WindowSize {
	state, err := w.store.read()
	if err != nil || state.MainWindow == nil || !state.MainWindow.valid() {
		return WindowSize{}
	}
	return *state.MainWindow
}

func (w *Workspace) SaveMainWindowSize(size WindowSize) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.separateWindow || w.terminal || w.temporary || !size.valid() {
		return nil
	}
	_, err := w.store.update(func(state *diskState) error {
		state.MainWindow = &size
		return nil
	})
	return err
}

func (w *Workspace) TransferDirectory() string { return w.store.path + ".transfers" }

func (w *Workspace) FolderSizeDirectory() string {
	if w.store.path == "" {
		return ""
	}
	return w.store.path + ".folder-sizes"
}

// StateDirectory is the location of per-workspace data and integration files.
func (w *Workspace) StateDirectory() string { return filepath.Dir(w.store.path) }

const stateVersion = 2
const maxStateSize = 8 << 20

func (w *Workspace) ItemIconDirectory(create bool) (string, error) {
	if w.store.path == "" {
		return "", os.ErrNotExist
	}
	directory := filepath.Join(filepath.Dir(w.store.path), "item-icons")
	if create {
		if err := os.MkdirAll(directory, 0700); err != nil {
			return "", err
		}
	}
	info, err := os.Lstat(directory)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("item icon storage is unavailable")
	}
	return directory, nil
}

func (s stateStore) read() (diskState, error) {
	file, err := os.Open(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return diskState{Version: stateVersion}, nil
	}
	if err != nil {
		return diskState{}, err
	}
	defer file.Close()
	bytes, err := io.ReadAll(io.LimitReader(file, maxStateSize+1))
	if err != nil {
		return diskState{}, err
	}
	if len(bytes) > maxStateSize {
		return diskState{}, errors.New("state file is too large")
	}
	var state diskState
	if err := json.Unmarshal(bytes, &state); err != nil {
		return diskState{}, fmt.Errorf("invalid state file: %w", err)
	}
	if state.Version < 1 || state.Version > stateVersion {
		return diskState{}, fmt.Errorf("unsupported state version %d", state.Version)
	}
	return state, nil
}

func (s stateStore) update(change func(*diskState) error) (diskState, error) {
	return s.updateAndThen(change, nil)
}

func (s stateStore) updateAndThen(change func(*diskState) error, committed func()) (diskState, error) {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return diskState{}, err
	}
	lock, err := os.OpenFile(s.path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return diskState{}, err
	}
	defer lock.Close()
	if err := lockState(lock); err != nil {
		return diskState{}, err
	}
	state, err := s.read()
	if err != nil {
		return diskState{}, err
	}
	if err := change(&state); err != nil {
		return state, err
	}
	state.Version = stateVersion
	bytes, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return state, err
	}
	if len(bytes) > maxStateSize {
		return state, errors.New("state file would exceed its size limit")
	}
	temp, err := os.CreateTemp(dir, ".xfolder-state-*")
	if err != nil {
		return state, err
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(bytes)
	if err == nil {
		err = temp.Sync()
	}
	if err = errors.Join(err, temp.Close()); err != nil {
		return state, err
	}
	if err := os.Rename(temp.Name(), s.path); err != nil {
		return state, err
	}
	if committed != nil {
		committed()
	}
	return state, nil
}

// Launch restores the shared session. Positional directories open or select tabs.
func Launch(args []string, defaults [2]string) (*Workspace, error) {
	return launch(args, defaults, false)
}

func LaunchTerminal(args []string, defaults [2]string) (*Workspace, error) {
	return launch(args, defaults, true)
}

func launch(args []string, defaults [2]string, terminal bool) (*Workspace, error) {
	var path string
	if len(args) >= 2 && args[0] == "--state" {
		path, args = args[1], args[2:]
		if path == "" {
			return nil, errors.New("--state requires a file path")
		}
	} else if len(args) == 1 && args[0] == "--state" {
		return nil, errors.New("--state requires a file path")
	}
	if len(args) > 2 {
		return nil, errors.New("usage: XFolder [--state file] [left-folder [right-folder]]")
	}
	if path == "" {
		path = os.Getenv("XFOLDER_STATE_PATH")
		if path == "" {
			var err error
			path, err = defaultStatePath()
			if err != nil {
				return nil, err
			}
		}
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	return openWorkspace(path, defaults, args, terminal)
}

func defaultStatePath() (string, error) {
	if executable, err := os.Executable(); err == nil {
		for dir := filepath.Dir(executable); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
			if filepath.Base(dir) == ".build" {
				return filepath.Join(dir, "state.json"), nil
			}
		}
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "XFolder", "state.json"), nil
}

func openWorkspace(path string, defaults [2]string, directories []string, terminal bool) (*Workspace, error) {
	w := &Workspace{store: stateStore{path: path}, defaults: defaults, terminal: terminal}
	state, loadErr := w.store.read()
	w.loadHiddenSettings(state)
	session := state.Session
	if !terminal && loadErr == nil {
		prefs := state.browsePreferences()
		if prefs.StartupWorkspace == "last" && len(state.WindowTabs) > 1 && len(state.WindowTabs) <= 12 {
			w.windowTabs = state.WindowTabs
			w.activeWindowTab = max(0, min(state.ActiveWindowTab, len(w.windowTabs)-1))
		}
		w.temporary = prefs.Temporary
		if name, ok := strings.CutPrefix(prefs.StartupWorkspace, "named:"); ok {
			for _, item := range state.Workspaces {
				if item.Name == name {
					session = item.Workspace
					break
				}
			}
		}
		if prefs.StartupWorkspace == "new" || !hasSession(session) {
			session = state.newSession()
		}
	}
	if err := w.restore(session); err != nil {
		return nil, err
	}
	for side, path := range directories {
		absolute, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		group := &w.panes[side]
		found := -1
		for index, tab := range group.tabs {
			if tab.intendedPath() == absolute {
				found = index
				break
			}
		}
		if found < 0 {
			tab, err := loadTab(savedTab{Path: absolute, ViewMode: group.selected().view.ViewMode}, defaults[side])
			if err != nil {
				return nil, err
			}
			if err := w.applyTabHiddenOptions(tab, false); err != nil {
				return nil, err
			}
			if side >= len(state.Session.Panes) || len(state.Session.Panes[side].Tabs) == 0 {
				group.tabs = []*Pane{tab}
			} else {
				group.tabs = append(group.tabs, tab)
			}
			found = len(group.tabs) - 1
		}
		group.active = found
	}
	if loadErr != nil {
		w.stateError = w.formatStateError(loadErr)
	} else if len(directories) > 0 || !hasSession(state.Session) {
		w.saveSession()
	}
	return w, nil
}

func hasSession(state savedWorkspace) bool {
	for _, pane := range state.Panes {
		if len(pane.Tabs) > 0 {
			return true
		}
	}
	return false
}

func (w *Workspace) capture() savedWorkspace {
	state := savedWorkspace{ActivePane: w.active, Layout: w.layout, Sidebar: w.sidebar, Panes: make([]savedPane, len(w.panes)), PaneTracks: copyPaneTracks(w.paneTracks)}
	for index, group := range w.panes {
		state.Panes[index].Active = group.active
		state.Panes[index].Start = group.start
		for _, tab := range group.tabs {
			state.Panes[index].Tabs = append(state.Panes[index].Tabs, savedTab{
				Path: tab.intendedPath(), History: append([]string(nil), tab.history...), Index: tab.index, ShowHidden: tab.view.ShowHidden, ViewMode: tab.view.ViewMode,
			})
		}
	}
	return state
}

func (w *Workspace) restore(state savedWorkspace) error {
	return w.restoreWorkspace(state, true)
}

func (w *Workspace) restoreWorkspace(state savedWorkspace, applyStarts bool) error {
	layout := state.Layout
	if layout.paneCount() == 0 {
		layout = Automatic
	}
	panes := make([]tabGroup, min(MaxPanes, max(2, layout.paneCount(), len(state.Panes))))
	for index := range panes {
		var saved savedPane
		if index < len(state.Panes) {
			saved = state.Panes[index]
		}
		start := saved.Start
		if !applyStarts {
			saved.Start = ""
		}
		group, err := loadPane(saved, w.defaults[min(index, 1)])
		if !applyStarts && filepath.IsAbs(start) {
			group.start = filepath.Clean(start)
		}
		if err != nil {
			return err
		}
		for _, tab := range group.tabs {
			if err := w.applyTabHiddenOptions(tab, applyStarts); err != nil {
				return err
			}
		}
		panes[index] = group
	}
	w.panes, w.layout, w.sidebar = panes, layout, state.Sidebar
	w.paneTracks = copyPaneTracks(state.PaneTracks)
	w.active = max(0, min(state.ActivePane, w.visiblePaneCount()-1))
	return nil
}

func loadPane(saved savedPane, fallback string) (tabGroup, error) {
	if len(saved.Tabs) == 0 {
		saved.Tabs = []savedTab{{}}
	}
	group := tabGroup{tabs: make([]*Pane, 0, len(saved.Tabs)), active: max(0, min(saved.Active, len(saved.Tabs)-1))}
	if filepath.IsAbs(saved.Start) {
		group.start = filepath.Clean(saved.Start)
	}
	for index, state := range saved.Tabs {
		if index == group.active && group.start != "" && group.start != state.Path {
			if state.Index >= 0 && state.Index < len(state.History) && state.History[state.Index] == state.Path {
				state.History = append(append([]string(nil), state.History[:state.Index+1]...), group.start)
			} else {
				state.History = []string{group.start}
			}
			state.Path, state.Index = group.start, len(state.History)-1
		}
		tab, err := loadTab(state, fallback)
		if err != nil {
			return tabGroup{}, err
		}
		group.tabs = append(group.tabs, tab)
	}
	return group, nil
}

func loadTab(saved savedTab, fallback string) (*Pane, error) {
	fallback, err := filepath.Abs(fallback)
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(saved.Path) {
		saved.Path = fallback
	}
	if saved.Index < 0 || saved.Index >= len(saved.History) || saved.History[saved.Index] != saved.Path {
		saved.History, saved.Index = []string{saved.Path}, 0
	}
	for _, path := range saved.History {
		if !filepath.IsAbs(path) {
			saved.History, saved.Index = []string{saved.Path}, 0
			break
		}
	}
	if !validViewMode(saved.ViewMode) {
		saved.ViewMode = "list"
	}
	tab := &Pane{view: Snapshot{Path: saved.Path, TabID: tabIdentifier.Add(1), ShowHidden: saved.ShowHidden, ViewMode: saved.ViewMode}, history: saved.History, index: saved.Index, fallback: fallback}
	if _, err := tab.Apply(Refresh, ""); err != nil {
		return nil, err
	}
	return tab, nil
}

func (w *Workspace) formatStateError(err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprintf("%s: %v", w.store.path, err)
}

func (w *Workspace) saveSession(visitedFolder ...string) {
	if w.store.path == "" || w.temporary && len(visitedFolder) == 0 {
		return
	}
	active := w.capture()
	_, err := w.store.update(func(state *diskState) error {
		prefs := state.browsePreferences()
		if prefs.TrackRecentFolders {
			for _, path := range visitedFolder {
				if len(visibleRecents([]string{path}, true, prefs)) != 0 {
					state.RecentFolders = rememberRecent(state.RecentFolders, path)
				}
			}
		}
		if w.temporary {
			return nil
		}
		state.Session = active
		if !w.terminal {
			if len(w.windowTabs) > 1 {
				w.windowTabs[w.activeWindowTab] = active
				state.WindowTabs = w.windowTabs
				state.ActiveWindowTab = w.activeWindowTab
			} else {
				state.WindowTabs, state.ActiveWindowTab = nil, 0
			}
		}
		return nil
	})
	w.stateError = w.formatStateError(err)
}
