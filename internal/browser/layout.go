package browser

import (
	"fmt"
	"os"
	"path/filepath"
)

const MaxPanes = 4

type Layout string

const (
	Automatic Layout = "auto"
	leftSplit Layout = "left-split"
)

func (layout Layout) paneCount() int {
	switch layout {
	case "single":
		return 1
	case Automatic, "two-columns", "two-rows":
		return 2
	case leftSplit, "right-split", "top-split", "bottom-split", "three-columns", "three-rows":
		return 3
	case "grid", "four-columns", "four-rows":
		return 4
	default:
		return 0
	}
}

type WorkspaceView struct {
	Layout     Layout     `json:"layout"`
	Panes      []Snapshot `json:"panes"`
	ActivePane int        `json:"activePane"`
	StateError string     `json:"stateError"`
	Sidebar    *bool      `json:"sidebar"`
}

func (w *Workspace) visiblePaneCount() int {
	if w.terminal {
		return 2
	}
	return w.layout.paneCount()
}

func (w *Workspace) view() WorkspaceView {
	view := WorkspaceView{Layout: w.layout, ActivePane: w.active, StateError: w.stateError, Sidebar: w.sidebar, Panes: make([]Snapshot, w.visiblePaneCount())}
	for index := range view.Panes {
		view.Panes[index] = w.snapshot(index)
	}
	return view
}

func (w *Workspace) SetSidebar(visible bool) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.sidebar = &visible
	w.saveSession()
	return w.stateError
}

func (w *Workspace) SetPaneStart(index int, revision uint64, row int, clear bool) (Snapshot, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if index < 0 || index >= w.visiblePaneCount() {
		return Snapshot{}, fmt.Errorf("unknown pane %d", index)
	}
	group := &w.panes[index]
	view := group.selected().view
	if view.Revision != revision {
		return Snapshot{}, fmt.Errorf("pane folder changed")
	}
	path := ""
	if !clear {
		if view.MissingPath != "" {
			return Snapshot{}, fmt.Errorf("confirm the fallback folder first")
		}
		path = view.Path
		if row != -1 {
			if row < 0 || row >= len(view.Entries) || !view.Entries[row].Directory {
				return Snapshot{}, fmt.Errorf("choose a directory as the starting position")
			}
			path = filepath.Join(path, view.Entries[row].Name)
		}
		info, err := os.Stat(path)
		if err != nil {
			return Snapshot{}, err
		}
		if !info.IsDir() {
			return Snapshot{}, fmt.Errorf("starting position is not a directory")
		}
	}
	group.start = path
	w.saveSession()
	return w.snapshot(index), nil
}

func (w *Workspace) SetLayout(layout Layout) (WorkspaceView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	count := layout.paneCount()
	if count == 0 || w.terminal {
		return WorkspaceView{}, fmt.Errorf("unavailable workspace layout %q", layout)
	}
	if layout == w.layout {
		return w.view(), nil
	}

	panes := w.panes
	for index := len(panes); index < count; index++ {
		group, err := loadPane(savedPane{}, w.defaults[1])
		if err != nil {
			return WorkspaceView{}, err
		}
		if err := w.applyTabHiddenOptions(group.selected(), false); err != nil {
			return WorkspaceView{}, err
		}
		panes = append(panes, group)
	}
	for index := w.visiblePaneCount(); index < min(count, len(w.panes)); index++ {
		if _, err := panes[index].selected().Apply(Refresh, ""); err != nil {
			return WorkspaceView{}, err
		}
	}
	w.panes, w.layout = panes, layout
	w.active = min(w.active, count-1)
	w.saveSession()
	return w.view(), nil
}

// SwapPanes moves the whole tab group and focuses that group in its new position.
func (w *Workspace) SwapPanes(source, target int, sourceRevision, targetRevision uint64) (WorkspaceView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	count := w.visiblePaneCount()
	if w.terminal || source < 0 || source >= count || target < 0 || target >= count || source == target {
		return WorkspaceView{}, fmt.Errorf("invalid pane positions %d and %d", source, target)
	}
	if w.panes[source].selected().view.Revision != sourceRevision || w.panes[target].selected().view.Revision != targetRevision {
		return WorkspaceView{}, fmt.Errorf("pane locations changed; choose a position again")
	}
	w.panes[source], w.panes[target] = w.panes[target], w.panes[source]
	w.active = target
	w.saveSession()
	return w.view(), nil
}
