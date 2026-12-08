package browser

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

type LibraryAction string

const (
	ListLibrary      LibraryAction = "list"
	AddBookmark      LibraryAction = "bookmark-add"
	OpenBookmark     LibraryAction = "bookmark-open"
	OpenBookmarkTab  LibraryAction = "bookmark-open-tab"
	StartAtBookmark  LibraryAction = "bookmark-start"
	RemoveBookmark   LibraryAction = "bookmark-remove"
	SaveWorkspace    LibraryAction = "workspace-save"
	RestoreWorkspace LibraryAction = "workspace-restore"
	RemoveWorkspace  LibraryAction = "workspace-remove"
)

type Bookmark struct {
	Path        string          `json:"path"`
	Name        string          `json:"name"`
	Unavailable bool            `json:"unavailable"`
	Details     BookmarkDetails `json:"details"`
}

type LibraryView struct {
	WorkspaceView
	BookmarkGroups []BookmarkGroup          `json:"bookmarkGroups"`
	Bookmarks      []Bookmark               `json:"bookmarks"`
	Workspaces     []string                 `json:"workspaces"`
	Address        AddressPreferences       `json:"address"`
	Browse         BrowsePreferences        `json:"browse"`
	FolderDisplays map[string]FolderDisplay `json:"folderDisplays"`
}

func (w *Workspace) Focus(index int) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if index >= 0 && index < w.visiblePaneCount() && w.active != index {
		w.active = index
		w.saveSession()
	}
	return w.stateError
}

func (w *Workspace) Library(action LibraryAction, index int, value string) (LibraryView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if index < 0 || index >= w.visiblePaneCount() {
		return LibraryView{}, fmt.Errorf("unknown pane %d", index)
	}
	state, err := w.store.read()
	if err != nil {
		w.stateError = w.formatStateError(err)
		if action == ListLibrary {
			return w.libraryView(state), nil
		}
		return w.libraryView(state), errors.New(w.stateError)
	}
	if err := w.syncHiddenSettings(state); err != nil {
		return w.libraryView(state), err
	}
	switch action {
	case ListLibrary:
	case OpenBookmark, OpenBookmarkTab, StartAtBookmark:
		if err := bookmarkDirectory(state, value); err != nil {
			return w.libraryView(state), err
		}
		group := &w.panes[index]
		switch action {
		case OpenBookmark:
			if _, err := group.selected().Apply(GoTo, value); err != nil {
				return w.libraryView(state), fmt.Errorf("bookmark is unavailable: %w", err)
			}
		case OpenBookmarkTab:
			current := group.selected().view
			tab, err := loadTab(savedTab{Path: value, ShowHidden: current.ShowHidden, ViewMode: current.ViewMode}, w.defaults[min(index, 1)])
			if err != nil || tab.view.MissingPath != "" {
				return w.libraryView(state), errors.New("bookmark is unavailable")
			}
			if err := w.applyTabHiddenOptions(tab, false); err != nil {
				return w.libraryView(state), err
			}
			group.tabs = append(group.tabs, tab)
			group.active = len(group.tabs) - 1
		case StartAtBookmark:
			group.start = value
		}
		w.active = index
		if action == StartAtBookmark {
			w.saveSession()
		} else {
			w.saveSession(group.selected().view.Path)
		}
	case RestoreWorkspace:
		found := slices.IndexFunc(state.Workspaces, func(item namedWorkspace) bool { return item.Name == value })
		if found < 0 {
			return w.libraryView(state), errors.New("saved workspace was not found")
		}
		if err := w.restore(state.Workspaces[found].Workspace); err != nil {
			return w.libraryView(state), err
		}
		w.saveSession()
	case AddBookmark, RemoveBookmark, SaveWorkspace, RemoveWorkspace:
		state, err = w.store.update(func(state *diskState) error { return w.changeLibrary(state, action, index, value) })
		if err != nil {
			return w.libraryView(state), err
		}
		w.stateError = ""
	default:
		return w.libraryView(state), fmt.Errorf("unknown library action %q", action)
	}
	return w.libraryView(state), nil
}

func bookmarkDirectory(state diskState, value string) error {
	if !slices.Contains(state.Bookmarks, value) {
		return errors.New("bookmark was not found")
	}
	info, err := os.Stat(value)
	if err != nil {
		return fmt.Errorf("bookmark is unavailable: %w", err)
	}
	if !info.IsDir() {
		return errors.New("the bookmark no longer points to a directory")
	}
	return nil
}

func (w *Workspace) BookmarkDirectory(value string) error {
	state, err := w.store.read()
	if err != nil {
		return err
	}
	return bookmarkDirectory(state, value)
}

func (w *Workspace) changeLibrary(state *diskState, action LibraryAction, index int, value string) error {
	switch action {
	case AddBookmark:
		view := w.panes[index].selected().view
		if view.MissingPath != "" {
			return errors.New("confirm the fallback directory before saving a bookmark")
		}
		if !slices.Contains(state.Bookmarks, view.Path) {
			state.Bookmarks = append(state.Bookmarks, view.Path)
		}
	case RemoveBookmark:
		delete(state.BookmarkDetails, value)
		state.Bookmarks = slices.DeleteFunc(state.Bookmarks, func(path string) bool { return path == value })
	case SaveWorkspace:
		name := strings.TrimSpace(value)
		if name == "" || utf8.RuneCountInString(name) > 80 {
			return errors.New("workspace names must contain 1–80 characters")
		}
		for _, item := range state.Workspaces {
			if item.Name == name {
				return errors.New("a workspace with this name already exists")
			}
		}
		state.Workspaces = append(state.Workspaces, namedWorkspace{Name: name, Workspace: w.capture()})
	case RemoveWorkspace:
		state.Workspaces = slices.DeleteFunc(state.Workspaces, func(item namedWorkspace) bool { return item.Name == value })
		if state.Browse != nil && state.Browse.StartupWorkspace == "named:"+value {
			state.Browse.StartupWorkspace = "last"
		}
	}
	return nil
}

func (w *Workspace) libraryView(state diskState) LibraryView {
	view := LibraryView{WorkspaceView: w.view(), Address: state.addressPreferences(), Browse: state.browsePreferences(), FolderDisplays: state.FolderDisplays,
		BookmarkGroups: append([]BookmarkGroup{}, state.BookmarkGroups...), Bookmarks: make([]Bookmark, 0, len(state.Bookmarks)), Workspaces: make([]string, 0, len(state.Workspaces))}
	for _, path := range state.Bookmarks {
		info, err := os.Stat(path)
		details := state.BookmarkDetails[path]
		name := details.Name
		if name == "" {
			name = filepath.Base(path)
		}
		view.Bookmarks = append(view.Bookmarks, Bookmark{Path: path, Name: name, Details: details, Unavailable: err != nil || !info.IsDir()})
	}
	for _, workspace := range state.Workspaces {
		view.Workspaces = append(view.Workspaces, workspace.Name)
	}
	return view
}
