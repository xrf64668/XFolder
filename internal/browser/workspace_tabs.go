package browser

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
)

type WorkspaceTabsView struct {
	WorkspaceView
	Active int      `json:"active"`
	Titles []string `json:"titles"`
}

func (state diskState) newSession() savedWorkspace {
	prefs := state.browsePreferences()
	session := savedWorkspace{Layout: prefs.StartupLayout}
	for index := 0; index < max(2, prefs.StartupLayout.paneCount()); index++ {
		session.Panes = append(session.Panes, savedPane{Tabs: []savedTab{{Path: prefs.StartupPath, ViewMode: prefs.StartupView}}})
	}
	return session
}

func (w *Workspace) workspaceTabsView() WorkspaceTabsView {
	titles := make([]string, max(1, len(w.windowTabs)))
	for i := range titles {
		titles[i] = fmt.Sprintf("工作区 %d", i+1)
	}
	return WorkspaceTabsView{WorkspaceView: w.view(), Active: w.activeWindowTab, Titles: titles}
}

func (w *Workspace) WorkspaceTabs(action, value string) (WorkspaceTabsView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.terminal {
		return WorkspaceTabsView{}, errors.New("workspace tabs are available on the desktop")
	}
	if action == "list" {
		return w.workspaceTabsView(), nil
	}
	if w.windowTabs == nil {
		w.windowTabs = []savedWorkspace{w.capture()}
	}
	index := w.activeWindowTab
	w.windowTabs[index] = w.capture()
	switch action {
	case "new", "clone":
		if len(w.windowTabs) >= 12 {
			return WorkspaceTabsView{}, errors.New("close a workspace tab before opening more than twelve")
		}
		next := w.windowTabs[index]
		if action == "new" {
			state, err := w.store.read()
			if err != nil {
				return WorkspaceTabsView{}, err
			}
			next = state.newSession()
		}
		if err := w.restoreWorkspace(next, false); err != nil {
			return WorkspaceTabsView{}, err
		}
		w.windowTabs = append(w.windowTabs, next)
		w.activeWindowTab = len(w.windowTabs) - 1
	case "select", "close":
		target, err := strconv.Atoi(value)
		if err != nil || target < 0 || target >= len(w.windowTabs) {
			return WorkspaceTabsView{}, errors.New("workspace tab was not found")
		}
		if action == "select" {
			if target == index {
				return w.workspaceTabsView(), nil
			}
			if err := w.restoreWorkspace(w.windowTabs[target], false); err != nil {
				return WorkspaceTabsView{}, err
			}
			w.activeWindowTab = target
		} else if len(w.windowTabs) > 1 {
			if index == target {
				next := target + 1
				if next == len(w.windowTabs) {
					next = target - 1
				}
				if err := w.restoreWorkspace(w.windowTabs[next], false); err != nil {
					return WorkspaceTabsView{}, err
				}
				w.activeWindowTab = min(target, len(w.windowTabs)-2)
			} else if target < index {
				w.activeWindowTab--
			}
			w.windowTabs = append(w.windowTabs[:target], w.windowTabs[target+1:]...)
		}
	default:
		return WorkspaceTabsView{}, errors.New("unknown workspace tab action")
	}
	w.saveSession()
	return w.workspaceTabsView(), nil
}

func (w *Workspace) WindowLaunch(clone bool) (string, []byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	var session savedWorkspace
	if clone {
		session = w.capture()
	} else {
		state, err := w.store.read()
		if err != nil {
			return "", nil, err
		}
		session = state.newSession()
	}
	data, err := json.Marshal(session)
	if len(data) > maxStateSize {
		return "", nil, errors.New("window snapshot is too large")
	}
	return w.store.path, data, err
}

func LaunchWindow(path string, defaults [2]string, input io.Reader) (*Workspace, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("window state file must be absolute")
	}
	data, err := io.ReadAll(io.LimitReader(input, maxStateSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxStateSize {
		return nil, errors.New("window snapshot is too large")
	}
	var session savedWorkspace
	if err := json.Unmarshal(data, &session); err != nil {
		return nil, err
	}
	w := &Workspace{store: stateStore{path}, defaults: defaults, temporary: true, separateWindow: true}
	state, err := w.store.read()
	if err != nil {
		return nil, err
	}
	w.loadHiddenSettings(state)
	if err := w.restoreWorkspace(session, false); err != nil {
		return nil, err
	}
	return w, nil
}
