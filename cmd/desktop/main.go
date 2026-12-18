package main

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"net/rpc"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"xfolder/internal/browser"
	"xfolder/internal/remote"
)

//go:embed ui/*
var assets embed.FS

type Browser struct {
	terminals        terminalPool
	workspace        *browser.Workspace
	mu               sync.Mutex
	settingsMu       sync.Mutex
	panelJumpMu      sync.Mutex
	utilityMu        sync.Mutex
	utilityWindows   map[string]*os.File
	globalBindings   []systemBinding
	startupSelection string
	secondary        bool
	floatingShelf    bool
	cancel           context.CancelFunc
	restartUpdate    func() error
	syncPlan         *folderSyncJob
	remote           *serverConnection
	transfers        []*transferJob
	closingTransfers bool
	transferWorkers  sync.WaitGroup
	installing       bool
	connections      []*serverConnection
	remoteText       *remote.TextEdit
	remoteTextToken  string
	remoteGeneration uint64
	remoteStartup    context.CancelFunc
	searches         [browser.MaxPanes]*searchJob
	sizes            [browser.MaxPanes]*searchJob
	archivePreviews  [browser.MaxPanes]*searchJob
	spotlightClient  *rpc.Client
	ctx              context.Context
}

type searchJob struct{ cancel context.CancelFunc }

func (b *Browser) Search(pane int, revision uint64, request browser.SearchRequest) (browser.SearchResult, error) {
	if pane < 0 || pane >= len(b.searches) {
		return browser.SearchResult{}, fmt.Errorf("unknown pane %d", pane)
	}
	ctx, cancel := context.WithCancel(context.Background())
	job := &searchJob{cancel: cancel}
	b.mu.Lock()
	if previous := b.searches[pane]; previous != nil {
		previous.cancel()
	}
	b.searches[pane] = job
	b.mu.Unlock()
	defer func() {
		cancel()
		b.mu.Lock()
		if b.searches[pane] == job {
			b.searches[pane] = nil
		}
		b.mu.Unlock()
	}()
	return b.workspace.Search(ctx, pane, revision, request)
}

func (b *Browser) CancelSearch(pane int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if pane >= 0 && pane < len(b.searches) && b.searches[pane] != nil {
		b.searches[pane].cancel()
	}
}

func (b *Browser) RevealSearch(pane int, revision uint64, relative string) (browser.SearchLocation, error) {
	return b.workspace.RevealSearch(pane, revision, relative)
}

func (b *Browser) Columns(pane int, revision uint64, row int) (browser.ColumnView, error) {
	return b.workspace.Columns(pane, revision, row)
}

func (b *Browser) ExpandedDirectory(pane int, revision uint64, parts []string) ([]browser.Entry, error) {
	return b.workspace.ExpandedDirectory(pane, revision, parts)
}

func (b *Browser) RevealExpandedEntry(pane int, revision uint64, parts []string) (browser.SearchLocation, error) {
	return b.workspace.RevealExpandedEntry(pane, revision, parts)
}

func (b *Browser) OpenExpandedEntry(pane int, revision uint64, parts []string) (*browser.Snapshot, error) {
	path, info, err := b.workspace.ExpandedEntryPath(pane, revision, parts)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, b.openRecentTrackedFile(path)
	}
	view, err := b.workspace.Navigate(pane, browser.GoTo, path)
	return &view, err
}

func (b *Browser) Navigate(pane int, action string, value string) (browser.Snapshot, error) {
	return b.workspace.Navigate(pane, browser.Action(action), value)
}

func (b *Browser) SetLayout(layout string) (browser.WorkspaceView, error) {
	return b.workspace.SetLayout(browser.Layout(layout))
}

func (b *Browser) SavePaneTracks(layout string, tracks browser.PaneTracks) (string, error) {
	return b.workspace.SavePaneTracks(browser.Layout(layout), tracks)
}

func (b *Browser) SwapPanes(source, target int, sourceRevision, targetRevision uint64) (browser.WorkspaceView, error) {
	return b.workspace.SwapPanes(source, target, sourceRevision, targetRevision)
}

func (b *Browser) SetSidebar(visible bool) string { return b.workspace.SetSidebar(visible) }

func (b *Browser) SetPaneStart(index int, revision uint64, row int, clear bool) (browser.Snapshot, error) {
	return b.workspace.SetPaneStart(index, revision, row, clear)
}

func (b *Browser) AddressChildren(pane int, revision uint64, path string) ([]browser.PathSegment, error) {
	return b.workspace.AddressChildren(pane, revision, path)
}

func (b *Browser) CompleteAddress(pane int, revision uint64, before, after string) ([]browser.AddressCompletion, error) {
	return b.workspace.CompleteAddress(pane, revision, before, after)
}

func (b *Browser) SaveAddressPreferences(prefs browser.AddressPreferences) error {
	return b.workspace.SaveAddressPreferences(prefs)
}

func (b *Browser) SaveFolderDisplay(pane int, revision uint64, display *browser.FolderDisplay) (map[string]browser.FolderDisplay, error) {
	return b.workspace.SaveFolderDisplay(pane, revision, display)
}

func (b *Browser) SaveBrowsePreferences(prefs browser.BrowsePreferences) error {
	return b.workspace.SaveBrowsePreferences(prefs)
}

func (b *Browser) FontScale() (string, error) { return b.workspace.FontScale() }

func (b *Browser) ChooseLocalFile() (string, error) {
	return wailsruntime.OpenFileDialog(b.ctx, wailsruntime.OpenDialogOptions{})
}

func (b *Browser) FileTemplates() ([]browser.TemplateView, error) { return b.workspace.FileTemplates() }

func (b *Browser) SaveFileTemplate(previous string, template browser.FileTemplate) error {
	return b.workspace.SaveFileTemplate(previous, template)
}

func (b *Browser) RemoveFileTemplate(name string) error { return b.workspace.RemoveFileTemplate(name) }

func (b *Browser) OpenAddressDrop(target, source int, revision uint64, row int) (browser.Snapshot, error) {
	return b.workspace.OpenAddressDrop(target, source, revision, row)
}

func (b *Browser) OpenExpandedAddressDrop(target, source int, revision uint64, parts []string) (browser.Snapshot, error) {
	return b.workspace.OpenExpandedAddressDrop(target, source, revision, parts)
}

func (b *Browser) EditBookmark(path string, details browser.BookmarkDetails, before string) (browser.LibraryView, error) {
	return b.workspace.EditBookmark(path, details, before)
}

func (b *Browser) EditBookmarkGroup(action, name, value string, collapsed bool) (browser.LibraryView, error) {
	return b.workspace.EditBookmarkGroup(action, name, value, collapsed)
}

func (b *Browser) FileColors() (browser.FileColorPreferences, error) {
	return b.workspace.FileColors()
}

func (b *Browser) SaveFileColors(prefs browser.FileColorPreferences) error {
	return b.workspace.SaveFileColors(prefs)
}

func (b *Browser) CommandPreferences() (browser.CommandPreferences, error) {
	return b.workspace.CommandPreferences()
}

func (b *Browser) WorkspaceTabs(action, value string) (browser.WorkspaceTabsView, error) {
	return b.workspace.WorkspaceTabs(action, value)
}

func (b *Browser) OpenWorkspaceWindow(clone bool) error {
	return b.openWorkspaceWindow(clone, "")
}

func (b *Browser) openWorkspaceWindow(clone bool, selection string) error {
	return b.startWorkspaceWindow("--workspace-window", clone, selection)
}

func (b *Browser) OpenFloatingShelf() error {
	if b.floatingShelf {
		return nil
	}
	return b.startWorkspaceWindow("--shelf-window", true, "")
}

func (b *Browser) IsFloatingShelf() bool { return b.floatingShelf }

func (b *Browser) startWorkspaceWindow(mode string, clone bool, selection string) error {
	path, state, err := b.workspace.WindowLaunch(clone)
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	args := []string{mode, path}
	if selection != "" {
		args = append(args, selection)
	}
	cmd := exec.Command(executable, args...)
	cmd.Stdin = bytes.NewReader(state)
	if mode == "--shelf-window" {
		_, err := b.startUtilityWindow("shelf", cmd)
		return err
	}
	return startDesktopWindow(cmd)
}

func (b *Browser) Focus(pane int) string { return b.workspace.Focus(pane) }

func (b *Browser) ConfirmAction(message string) (bool, error) {
	answer, err := wailsruntime.MessageDialog(b.ctx, wailsruntime.MessageDialogOptions{
		Type: wailsruntime.QuestionDialog, Title: "XFolder", Message: message,
		Buttons: []string{"继续", "取消"}, DefaultButton: "取消", CancelButton: "取消",
	})
	return answer == "继续", err
}

func (b *Browser) Library(action string, pane int, value string) (browser.LibraryView, error) {
	return b.workspace.Library(browser.LibraryAction(action), pane, value)
}

func (b *Browser) ShelfItems() ([]browser.ShelfItem, error) { return b.workspace.ShelfItems() }

func (b *Browser) AddExpandedToShelf(pane int, revision uint64, parts []string) ([]browser.ShelfItem, error) {
	return b.workspace.AddExpandedToShelf(pane, revision, parts)
}

func (b *Browser) ChangeShelf(action string, pane int, revision uint64, rows []int, external []string) ([]browser.ShelfItem, error) {
	if action == "drop" {
		// Wails sends paths separated by newlines. Recover the original macOS
		// file URLs only when their encoded list matches this drop event.
		if paths := draggedFiles(); len(paths) > 0 && strings.Join(paths, "\n") == strings.Join(external, "\n") {
			external = paths
		}
		action = "add"
	}
	return b.workspace.ChangeShelf(action, pane, revision, rows, external)
}

func (b *Browser) RenameShelf(path, name string) ([]browser.ShelfItem, error) {
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return nil, err
	}
	defer finish()
	return b.workspace.RenameShelf(ctx, path, name)
}

func (b *Browser) RenameShelfBatch(paths, names []string) ([]browser.ShelfItem, error) {
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return nil, err
	}
	defer finish()
	return b.workspace.RenameShelfBatch(ctx, paths, names)
}

func (b *Browser) RunShelfService(name string, paths []string) error {
	if len(paths) == 0 || len(paths) > 100 {
		return errors.New("choose up to 100 available shelf items")
	}
	commands, err := b.workspace.QuickLaunches("list", "", browser.QuickLaunch{})
	if err != nil {
		return err
	}
	for _, command := range commands {
		if command.Type == "service" && command.Name == name {
			if _, err := b.workspace.ShelfSelection(paths); err != nil {
				return err
			}
			return performFileService(command.Program, paths)
		}
	}
	return errors.New("choose a configured file service")
}

func (b *Browser) FileOperationHistory() ([]browser.FileOperationLog, error) {
	return b.workspace.FileOperationHistory()
}

func (b *Browser) UndoFileOperation(id string) (browser.OperationResult, error) {
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return browser.OperationResult{}, err
	}
	defer finish()
	return b.workspace.UndoOperation(ctx, id), nil
}

func (b *Browser) Recoveries() ([]browser.FileRecovery, error) { return b.workspace.Recoveries() }

func (b *Browser) RestoreRecovery(path string, pane int, revision uint64) (string, error) {
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return "", err
	}
	defer finish()
	var target string
	if pane >= 0 {
		if target, err = b.workspace.PanePath(pane, revision); err != nil {
			return "", err
		}
	}
	return b.workspace.RestoreRecovery(ctx, path, target)
}

func (b *Browser) Perform(request browser.Operation) (browser.OperationResult, error) {
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return browser.OperationResult{}, err
	}
	defer finish()
	return b.workspace.Operate(ctx, request), nil
}

func (b *Browser) beginOperation() (context.Context, func(), error) {
	b.mu.Lock()
	if b.cancel != nil || b.restartUpdate != nil {
		b.mu.Unlock()
		return nil, nil, fmt.Errorf("a file operation is already running")
	}
	ctx, cancel := context.WithCancel(context.Background())
	b.cancel = cancel
	b.mu.Unlock()
	finish := func() {
		cancel()
		b.mu.Lock()
		b.cancel = nil
		b.mu.Unlock()
	}
	return ctx, finish, nil
}

func (b *Browser) CancelOperation() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cancel == nil {
		return false
	}
	b.cancel()
	return true
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if runtime.GOOS == "darwin" && len(args) > 0 && args[0] == "--finish-mac-update" {
		return finishMacUpdate(args[1:])
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	var workspace *browser.Workspace
	defaults := [2]string{home, home}
	spotlightWindow := len(args) == 2 && args[0] == "--spotlight-window"
	floatingShelf := len(args) == 2 && args[0] == "--shelf-window"
	if spotlightWindow && runtime.GOOS != "darwin" {
		return fmt.Errorf("Spotlight is available on macOS")
	}
	secondary := spotlightWindow || floatingShelf || (len(args) == 2 || len(args) == 3) && args[0] == "--workspace-window"
	if secondary {
		workspace, err = browser.LaunchWindow(args[1], defaults, os.Stdin)
	} else {
		workspace, err = browser.Launch(args, defaults)
	}
	if err != nil {
		return err
	}
	app := &Browser{workspace: workspace, secondary: secondary, floatingShelf: floatingShelf}
	if !secondary {
		app.restoreTransfers()
	}
	if secondary && len(args) == 3 {
		app.startupSelection = args[2]
	}
	assetOptions := &assetserver.Options{Assets: assets}
	titleBar := mac.TitleBarHiddenInset()
	title, width, height, minWidth, minHeight := "XFolder", 1160, 720, 640, 500
	var savedSize browser.WindowSize
	if !secondary {
		savedSize = workspace.MainWindowSize()
		width, height = prepareDesktopStartup(title, savedSize)
	}
	if spotlightWindow {
		app.spotlightClient, err = connectSpotlightParent()
		if err != nil {
			return err
		}
		defer app.spotlightClient.Close()
		assetOptions.Middleware = spotlightWindowAssets
		titleBar = mac.TitleBarDefault()
		title, width, height, minWidth, minHeight = "Spotlight 搜索", 580, 600, 430, 380
	}
	if floatingShelf {
		titleBar = mac.TitleBarDefault()
		title, width, height, minWidth, minHeight = "XFolder 暂存架", 545, 460, 390, 320
	}
	var utilityFocus *os.File
	if spotlightWindow || floatingShelf {
		utilityFocus = inheritedUtilityFocus(spotlightWindow)
		if utilityFocus != nil {
			defer utilityFocus.Close()
		}
	}
	if runtime.GOOS == "linux" && strings.Contains(strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP")), "gnome") {
		if _, configured := os.LookupEnv("GTK_CSD"); !configured {
			_ = os.Setenv("GTK_CSD", "1")
		}
	}
	mica := micaAvailable()
	err = wails.Run(&options.App{
		Title: title, Width: width, Height: height, MinWidth: minWidth, MinHeight: minHeight,
		AlwaysOnTop:      floatingShelf,
		BackgroundColour: options.NewRGB(243, 244, 246),
		AssetServer:      assetOptions,
		Bind:             []interface{}{app},
		OnStartup: func(ctx context.Context) {
			app.ctx = ctx
			activeDesktop.Store(app)
			installNativeFileDrag()
			if utilityFocus != nil {
				go listenUtilityFocus(ctx, utilityFocus)
			}
			if secondary {
				return
			}
			if prefs, err := app.workspace.CommandPreferences(); err == nil {
				if bindings, err := hotKeyBindings(prefs); err == nil {
					_ = app.applyGlobalBindings(bindings)
				}
			}
		},
		DragAndDrop: &options.DragAndDrop{EnableFileDrop: true},
		Mac:         &mac.Options{TitleBar: titleBar},
		Windows:     &windows.Options{Theme: windows.SystemDefault, BackdropType: windows.Mica, WindowIsTranslucent: mica, WebviewIsTransparent: mica},
		OnBeforeClose: func(ctx context.Context) bool {
			if app.CancelOperation() {
				return true
			}
			if !secondary {
				if size := closingWindowSize(ctx); size != savedSize {
					if err := workspace.SaveMainWindowSize(size); err != nil {
						fmt.Fprintln(os.Stderr, "保存主窗口大小失败", err)
					}
				}
			}
			return false
		},
		OnShutdown: func(context.Context) {
			app.terminals.shutdown()
			app.closeServers()
			activeDesktop.Store(nil)
		},
	})
	app.mu.Lock()
	restart := app.restartUpdate
	app.mu.Unlock()
	if restart != nil {
		return errors.Join(err, restart())
	}
	return err
}
