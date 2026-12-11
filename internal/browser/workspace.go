package browser

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"xfolder/internal/fileops"
)

type Workspace struct {
	mu              sync.Mutex
	panes           []tabGroup
	layout          Layout
	paneTracks      map[Layout]PaneTracks
	terminal        bool
	active          int
	store           stateStore
	defaults        [2]string
	stateError      string
	sidebar         *bool
	temporary       bool
	shelf           []shelfRecord
	windowTabs      []savedWorkspace
	activeWindowTab int
	separateWindow  bool
	hiddenScope     string
	rememberHidden  bool
	hideDSStore     bool
	globalHidden    bool
}

type tabGroup struct {
	tabs   []*Pane
	active int
	start  string
}

func (g *tabGroup) selected() *Pane { return g.tabs[g.active] }

type Operation struct {
	Action         fileops.Action `json:"action"`
	Pane           int            `json:"pane"`
	SourceRevision uint64         `json:"sourceRevision"`
	TargetRevision uint64         `json:"targetRevision"`
	TargetPane     *int           `json:"targetPane,omitempty"`
	FolderRow      *int           `json:"folderRow,omitempty"`
	Row            int            `json:"row"`
	Rows           []int          `json:"rows,omitempty"`
	Parts          []string       `json:"parts,omitempty"`
	Name           string         `json:"name"`
	Template       string         `json:"template"`
	Drop           *DropTarget    `json:"drop,omitempty"`
	Shelf          []string       `json:"shelf,omitempty"`
	Paths          []string       `json:"paths,omitempty"`
}

type DropTarget struct {
	Pane int    `json:"pane"`
	Path string `json:"path"`
}

type OperationResult struct {
	Panes        []Snapshot     `json:"panes"`
	File         fileops.Result `json:"file"`
	Error        string         `json:"error"`
	Code         string         `json:"code"`
	RefreshError []string       `json:"refreshError"`
	Completed    int            `json:"completed"`
	Recoveries   []string       `json:"recoveries"`
}

func NewWorkspace(paths [2]string) (*Workspace, error) {
	w := &Workspace{layout: Automatic, defaults: paths, panes: make([]tabGroup, len(paths))}
	for index, path := range paths {
		pane, err := NewPane(path)
		if err != nil {
			return nil, err
		}
		w.panes[index].tabs = []*Pane{pane}
	}
	return w, nil
}

func (w *Workspace) Navigate(index int, action Action, value string) (Snapshot, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if index < 0 || index >= w.visiblePaneCount() {
		return Snapshot{}, fmt.Errorf("unknown pane %d", index)
	}
	group := &w.panes[index]
	previousPath := group.selected().view.Path
	switch action {
	case ToggleHidden:
		if err := w.setVisibleHidden(index, !group.selected().view.ShowHidden); err != nil {
			return w.snapshot(index), err
		}
	case NewTab:
		current := group.selected()
		fallback := current.fallback
		if fallback == "" {
			fallback = current.view.Path
		}
		pane, err := loadTab(savedTab{Path: current.intendedPath(), ShowHidden: current.view.ShowHidden, ViewMode: current.view.ViewMode}, fallback)
		if err != nil {
			return w.snapshot(index), err
		}
		if err := w.applyTabHiddenOptions(pane, false); err != nil {
			return w.snapshot(index), err
		}
		group.tabs = append(group.tabs, pane)
		group.active = len(group.tabs) - 1
	case SelectTab, CloseTab:
		tab, err := strconv.Atoi(value)
		if err != nil || tab < 0 || tab >= len(group.tabs) {
			return w.snapshot(index), fmt.Errorf("unknown tab %q", value)
		}
		if action == SelectTab {
			if _, err := group.tabs[tab].Apply(Refresh, ""); err != nil {
				return w.snapshot(index), err
			}
			group.active = tab
		} else if len(group.tabs) > 1 {
			group.tabs = append(group.tabs[:tab], group.tabs[tab+1:]...)
			if tab < group.active || group.active == len(group.tabs) {
				group.active--
			}
			_, _ = group.selected().Apply(Refresh, "")
		}
	default:
		if _, err := group.selected().Apply(action, value); err != nil {
			return w.snapshot(index), err
		}
	}
	if action != View && action != Refresh {
		w.active = index
		view := group.selected().view
		switch action {
		case GoTo, Enter, Back, Forward, Parent, Home, AdoptFolder:
			if view.MissingPath == "" && (view.Path != previousPath || action == GoTo || action == AdoptFolder) {
				w.saveSession(view.Path)
				break
			}
			fallthrough
		default:
			w.saveSession()
		}
	}
	return w.snapshot(index), nil
}

func (w *Workspace) snapshot(index int) Snapshot {
	group := &w.panes[index]
	view := group.selected().view
	view.Breadcrumbs = pathSegments(view.Path)
	view.StartingPath = group.start
	view.Tabs = make([]Tab, 0, len(group.tabs))
	for _, tab := range group.tabs {
		view.Tabs = append(view.Tabs, Tab{ID: tab.view.TabID, Path: tab.intendedPath(), Unavailable: tab.view.MissingPath != ""})
	}
	view.ActiveTab, view.StateError = group.active, w.stateError
	return view
}

func (w *Workspace) Operate(ctx context.Context, operation Operation) OperationResult {
	w.mu.Lock()
	defer w.mu.Unlock()
	result := OperationResult{Panes: w.view().Panes, RefreshError: make([]string, w.visiblePaneCount())}
	var requests []fileops.Request
	var shelfSources []shelfRecord
	var err error
	if len(operation.Shelf) > 0 && len(operation.Parts) > 0 {
		err = errors.New("请选择一个操作来源")
	} else if len(operation.Shelf) > 0 {
		requests, shelfSources, err = w.shelfRequests(operation, result.Panes)
	} else {
		requests, err = operation.requests(result.Panes)
	}
	if err == nil && operation.Action == fileops.Create {
		err = w.applyFileTemplate(&requests[0], operation.Template)
	}
	if err != nil {
		result.setError(err)
		return result
	}
	record := FileOperationLog{Time: time.Now(), Action: operation.Action, Requested: len(requests)}
	for _, request := range requests {
		result.File, err = fileops.Run(ctx, request)
		if len(record.Items) < 64 {
			record.Items = append(record.Items, operationItemRecord(request, result.File, err))
		}
		if result.File.RecoveryPath != "" {
			result.Recoveries = append(result.Recoveries, result.File.RecoveryPath)
		}
		if err != nil {
			break
		}
		result.Completed++
	}
	if recordErr := w.RecordRecoveries(result.Recoveries); recordErr != nil {
		err = errors.Join(err, fmt.Errorf("could not record recovery paths: %w", recordErr))
	}
	if operation.Action == fileops.Move && len(shelfSources) != 0 && result.Completed != 0 {
		if shelfErr := w.removeMovedShelfItems(shelfSources[:result.Completed]); shelfErr != nil {
			err = errors.Join(err, fmt.Errorf("could not update shelf after moving files: %w", shelfErr))
		}
	}
	result.setError(err)
	record.Completed, record.Error = result.Completed, result.Error
	if logErr := w.recordOperation(record); logErr != nil {
		w.stateError = w.formatStateError(logErr)
	}
	w.refreshOperationPanes(&result)
	return result
}

func (w *Workspace) refreshOperationPanes(result *OperationResult) {
	for index := range result.Panes {
		_, err := w.panes[index].selected().Apply(Refresh, "")
		result.Panes[index] = w.snapshot(index)
		if err != nil {
			result.RefreshError[index] = ErrorMessage(err)
		}
	}
}

func (operation Operation) requests(panes []Snapshot) ([]fileops.Request, error) {
	if operation.Pane < 0 || operation.Pane >= len(panes) {
		return nil, fmt.Errorf("unknown pane %d", operation.Pane)
	}
	transfer := operation.Action == fileops.Copy || operation.Action == fileops.Move
	source := panes[operation.Pane]
	var target Snapshot
	var targetPath string
	if operation.Drop != nil {
		if !transfer || operation.TargetPane != nil || operation.Drop.Pane < 0 || operation.Drop.Pane >= len(panes) {
			return nil, errors.New("invalid drop target")
		}
		target = panes[operation.Drop.Pane]
		for _, segment := range target.Breadcrumbs {
			if segment.Path == operation.Drop.Path {
				targetPath = segment.Path
				break
			}
		}
		if targetPath == "" {
			return nil, errors.New("the drop destination is no longer in the address bar")
		}
	} else if transfer {
		var index int
		switch {
		case operation.TargetPane != nil:
			index = *operation.TargetPane
		case len(panes) == 2:
			index = 1 - operation.Pane
		default:
			return nil, errors.New("choose a destination pane")
		}
		if index < 0 || index >= len(panes) || index == operation.Pane {
			return nil, errors.New("invalid destination pane")
		}
		target = panes[index]
		targetPath = target.Path
	}
	if source.MissingPath != "" || transfer && target.MissingPath != "" {
		return nil, errors.New("confirm the fallback directory before performing file operations")
	}
	if transfer && operation.TargetRevision != target.Revision {
		return nil, errors.New("target folder changed; check the destination and try again")
	}
	if len(operation.Paths) > 0 {
		if operation.Drop == nil || len(operation.Rows) != 0 || len(operation.Parts) != 0 {
			return nil, errors.New("external paths require a drop destination")
		}
		requests := make([]fileops.Request, 0, len(operation.Paths))
		for _, path := range operation.Paths {
			if !filepath.IsAbs(path) {
				return nil, errors.New("external drag requires absolute item paths")
			}
			path = filepath.Clean(path)
			name := filepath.Base(path)
			if name == "." || filepath.Dir(path) == path {
				return nil, errors.New("a filesystem root cannot be transferred")
			}
			info, err := os.Lstat(path)
			if err != nil {
				return nil, err
			}
			requests = append(requests, fileops.Request{
				Action: operation.Action, SourceDir: filepath.Dir(path), TargetDir: targetPath, Name: name, SourceInfo: info,
			})
		}
		return requests, nil
	}
	if operation.SourceRevision != source.Revision {
		return nil, fileops.ErrSourceChanged
	}
	request := fileops.Request{Action: operation.Action, SourceDir: source.Path, NewName: operation.Name}
	if transfer {
		request.TargetDir = targetPath
	}
	if len(operation.Parts) != 0 {
		if len(operation.Parts) < 2 || len(operation.Rows) != 0 || (!transfer && operation.Action != fileops.Rename) {
			return nil, errors.New("无效的展开项操作")
		}
		path, info, err := expandedEntryPath(source, operation.Parts)
		if err != nil {
			return nil, err
		}
		request.SourceDir, request.Name, request.SourceInfo = filepath.Dir(path), filepath.Base(path), info
		return []fileops.Request{request}, nil
	}
	if operation.Action == fileops.Mkdir || operation.Action == fileops.Create {
		if operation.FolderRow != nil {
			row := *operation.FolderRow
			if row < 0 || row >= len(source.Entries) || !source.Entries[row].Directory || source.Entries[row].Symlink {
				return nil, errors.New("choose an available destination folder")
			}
			chosen := source.Entries[row]
			directory := filepath.Join(source.Path, chosen.Name)
			info, err := os.Lstat(directory)
			if err != nil || chosen.info == nil || !os.SameFile(chosen.info, info) {
				return nil, fileops.ErrSourceChanged
			}
			request.SourceDir = directory
		}
		return []fileops.Request{request}, nil
	}
	rows := operation.Rows
	if len(rows) == 0 {
		rows = []int{operation.Row}
	}
	if !transfer && operation.Action != fileops.Remove && operation.Action != fileops.Trash && len(rows) > 1 {
		return nil, errors.New("choose a single source item for this operation")
	}
	requests := make([]fileops.Request, 0, len(rows))
	seen := make(map[int]bool, len(rows))
	for _, row := range rows {
		if row < 0 || row >= len(source.Entries) || source.Entries[row].info == nil || seen[row] {
			return nil, fileops.ErrSourceChanged
		}
		seen[row] = true
		entry := source.Entries[row]
		request.Name, request.SourceInfo = entry.Name, entry.info
		requests = append(requests, request)
	}
	return requests, nil
}

func (result *OperationResult) setError(err error) {
	if err == nil {
		return
	}
	result.Error = ErrorMessage(err)
	if result.File.StagePath != "" {
		return
	}
	switch {
	case errors.Is(err, fs.ErrExist):
		result.Code = "conflict"
	case errors.Is(err, context.Canceled):
		result.Code = "cancelled"
	}
}

func ErrorMessage(err error) string {
	switch e := err.(type) {
	case *os.PathError:
		return fmt.Sprintf("%v: %s", e.Err, e.Path)
	case *os.LinkError:
		return fmt.Sprintf("%v: %s → %s", e.Err, e.Old, e.New)
	default:
		return err.Error()
	}
}
