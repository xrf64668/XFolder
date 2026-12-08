package browser

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"xfolder/internal/fileops"
	"xfolder/internal/remote"
)

func TestWorkspaceTabsBookmarksAndRestart(t *testing.T) {
	root := t.TempDir()
	left, right := newFolder(t, root, "left"), newFolder(t, root, "right")
	a, b := newFolder(t, left, "alpha"), newFolder(t, left, "beta")
	c := newFolder(t, right, "gamma")
	statePath := filepath.Join(root, "state.json")
	open := func() *Workspace {
		t.Helper()
		value, err := openWorkspace(statePath, [2]string{left, right}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	w := open()
	first := navigateTest(t, w, 0, GoTo, a)
	navigateTest(t, w, 0, ToggleHidden, "")
	second := navigateTest(t, w, 0, NewTab, "")
	if second.TabID == first.TabID || second.CanBack || !second.ShowHidden || len(second.Tabs) != 2 {
		t.Fatalf("expected independent new tab: %+v", second)
	}
	navigateTest(t, w, 0, GoTo, b)
	navigateTest(t, w, 0, ToggleHidden, "")
	navigateTest(t, w, 1, NewTab, "")
	navigateTest(t, w, 1, GoTo, c)
	libraryTest(t, w, AddBookmark, 1, "")
	libraryTest(t, w, SaveWorkspace, 1, "Review")
	if _, err := w.Library(SaveWorkspace, 1, "Review"); err == nil {
		t.Fatal("duplicate workspace name replaced the saved view")
	}

	w = open()
	view := libraryTest(t, w, ListLibrary, 0, "")
	if view.ActivePane != 1 || view.Panes[0].ActiveTab != 1 || view.Panes[1].ActiveTab != 1 ||
		view.Panes[0].Path != b || view.Panes[1].Path != c || len(view.Panes[0].Tabs) != 2 || len(view.Panes[1].Tabs) != 2 ||
		!slices.Equal(view.Workspaces, []string{"Review"}) || len(view.Bookmarks) != 1 || view.Bookmarks[0].Path != c {
		t.Fatalf("wrong restart state: %+v", view)
	}
	alpha := navigateTest(t, w, 0, SelectTab, "0")
	if !alpha.ShowHidden || !alpha.CanBack || alpha.Path != a {
		t.Fatalf("lost per-tab history or hidden state: %+v", alpha)
	}
	if got := navigateTest(t, w, 0, Back, ""); got.Path != left {
		t.Fatalf("restored Back went to %s", got.Path)
	}
	navigateTest(t, w, 1, CloseTab, "1")
	if len(navigateTest(t, w, 1, CloseTab, "0").Tabs) != 1 {
		t.Fatal("last tab was closed")
	}
	view = libraryTest(t, w, RestoreWorkspace, 0, "Review")
	if view.ActivePane != 1 || view.Panes[0].Path != b || view.Panes[1].Path != c || len(view.Panes[1].Tabs) != 2 {
		t.Fatalf("named workspace changed with the live session: %+v", view)
	}
	view = libraryTest(t, w, OpenBookmark, 0, c)
	if view.Panes[0].Path != c || view.Panes[0].ActiveTab != 1 || view.ActivePane != 0 {
		t.Fatalf("bookmark did not open in the current tab: %+v", view)
	}
}

func TestRecentsOptInAcrossWorkspaces(t *testing.T) {
	root := t.TempDir()
	first := newFolder(t, root, "first")
	second := newFolder(t, root, "second")
	hidden := newFolder(t, root, ".hidden")
	file := filepath.Join(first, "document.txt")
	if err := os.WriteFile(file, []byte("document"), 0600); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(root, "state.json")
	load := func() *Workspace {
		w, err := openWorkspace(statePath, [2]string{root, root}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	w := load()
	navigateTest(t, w, 0, GoTo, first)
	if err := w.RecordOpenedFile(file); err != nil {
		t.Fatal(err)
	}
	view := libraryTest(t, w, ListLibrary, 0, "")
	prefs := view.Browse
	prefs.TrackRecentFolders, prefs.TrackRecentFiles = true, true
	if err := w.SaveBrowsePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	if recent, err := w.RecentItems(); err != nil || len(recent.Folders)+len(recent.Files) != 0 {
		t.Fatalf("recorded before opt-in: %+v, %v", recent, err)
	}
	navigateTest(t, w, 0, GoTo, first)
	navigateTest(t, w, 0, GoTo, second)
	navigateTest(t, w, 0, GoTo, first)
	navigateTest(t, w, 0, GoTo, hidden)
	if _, err := w.Navigate(0, GoTo, filepath.Join(root, "missing")); err == nil {
		t.Fatal("unavailable folder opened")
	}
	if err := w.RecordOpenedFile(file); err != nil {
		t.Fatal(err)
	}
	restarted := load()
	recent, err := restarted.RecentItems()
	if err != nil || len(recent.Folders) != 2 || recent.Folders[0].Path != first || recent.Folders[1].Path != second || len(recent.Files) != 1 || recent.Files[0].Path != file {
		t.Fatalf("unexpected recent entries after reopen: %+v, %v", recent, err)
	}
	if err := restarted.RecentFile(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := restarted.RecentFile(file); err == nil {
		t.Fatal("removed file appears in recent entries")
	}
	prefs.TrackRecentFolders, prefs.TrackRecentFiles = false, false
	if err := restarted.SaveBrowsePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	state, err := restarted.store.read()
	if err != nil || len(state.RecentFolders)+len(state.RecentFiles) != 0 {
		t.Fatalf("entries remain after opt-out: %+v, %v", state, err)
	}
}

func TestPersistentShelfRenameAndReplacementProtection(t *testing.T) {
	root := t.TempDir()
	left, right := newFolder(t, root, "left"), newFolder(t, root, "right")
	statePath := filepath.Join(root, "state.json")
	load := func() *Workspace {
		w, err := openWorkspace(statePath, [2]string{left, right}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(path, expected string) {
		t.Helper()
		contents, err := os.ReadFile(path)
		if err != nil || string(contents) != expected {
			t.Fatalf("%s got %q, %v, want %q", path, contents, err, expected)
		}
	}
	w := load()
	source, conflict := filepath.Join(left, "report.txt"), filepath.Join(left, "existing.txt")
	write(source, "source")
	write(conflict, "conflict")
	if _, err := w.ChangeShelf("add", 0, 0, nil, []string{source}); err != nil {
		t.Fatal(err)
	}
	cache, err := w.ShelfCacheFolder()
	if err != nil {
		t.Fatal(err)
	}
	download := filepath.Join(cache, "download.txt")
	write(download, "download")
	second := load()
	if _, err := second.ImportShelfFile(download); err != nil {
		t.Fatal(err)
	}
	items, err := w.ShelfItems()
	if err != nil || len(items) != 2 || items[0].Unavailable || items[1].Unavailable {
		t.Fatalf("unexpected shelf after reopen: %+v, %v", items, err)
	}
	if _, err := second.RenameShelf(context.Background(), source, filepath.Base(conflict)); err == nil {
		t.Fatal("rename replaced the existing file")
	}
	check(source, "source")
	check(conflict, "conflict")
	renamed := filepath.Join(left, "renamed.txt")
	if _, err := second.RenameShelf(context.Background(), source, filepath.Base(renamed)); err != nil {
		t.Fatal(err)
	}
	check(renamed, "source")
	history, err := second.FileOperationHistory()
	if err != nil || len(history) != 1 || history[0].Undoable != 1 {
		t.Fatalf("rename was not logged: %+v, %v", history, err)
	}
	if result := second.UndoOperation(context.Background(), history[0].ID); result.Completed != 1 || result.Error != "" {
		t.Fatalf("undo shelf rename: %+v", result)
	}
	if _, err := w.ShelfSelection([]string{source}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(source, renamed); err != nil {
		t.Fatal(err)
	}
	write(source, "replacement")
	if _, err := w.ShelfSelection([]string{source}); err == nil {
		t.Fatal("shelf resolved to a replacement at the same path")
	}
	if _, err := w.RenameShelf(context.Background(), source, "changed.txt"); err == nil {
		t.Fatal("shelf renamed a replacement")
	}
	view := libraryTest(t, w, ListLibrary, 0, "")
	result := w.Operate(context.Background(), Operation{Action: fileops.Move, Pane: 0, SourceRevision: view.Panes[0].Revision, TargetRevision: view.Panes[1].Revision,
		Drop: &DropTarget{Pane: 1, Path: right}, Shelf: []string{download}})
	if result.Error != "" || result.Completed != 1 {
		t.Fatalf("move from persistent shelf: %+v", result)
	}
	check(filepath.Join(right, filepath.Base(download)), "download")
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Fatalf("cache was not cleaned after move: %v", err)
	}
	if _, err := second.ChangeShelf("clear", 0, 0, nil, nil); err != nil {
		t.Fatal(err)
	}
	check(source, "replacement")
	check(renamed, "source")
}

func TestShelfWithoutPersistentIdentityStaysSessionOnly(t *testing.T) {
	root := t.TempDir()
	statePath := filepath.Join(root, "state.json")
	path := filepath.Join(root, "remote.txt")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	first, err := openWorkspace(statePath, [2]string{root, root}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.updateShelf(func(items []shelfRecord) ([]shelfRecord, error) {
		return append(items, shelfRecord{Path: path, Identity: shelfSessionIdentity + "test", info: info}), nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := first.ShelfSelection([]string{path}); err != nil {
		t.Fatal(err)
	}
	second, err := openWorkspace(statePath, [2]string{root, root}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	items, err := second.ShelfItems()
	if err != nil || len(items) != 1 || !items[0].Unavailable {
		t.Fatalf("record without durable identity: %+v, %v", items, err)
	}
	if _, err := second.ShelfSelection([]string{path}); err == nil {
		t.Fatal("fresh workspace trusted an unverified file")
	}
}

func TestServerCopyRequiresTheSelectedProfile(t *testing.T) {
	root := t.TempDir()
	w, err := openWorkspace(filepath.Join(root, "state.json"), [2]string{root, root}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	profile := remote.Profile{Protocol: "webdav", Name: "Destination", Host: "first.example.test", Port: 443, User: "test", Start: "/dav"}
	if _, err := w.ServerProfiles("save", "", profile); err != nil {
		t.Fatal(err)
	}
	if directory, err := w.ServerCopyDirectory(profile); err != nil || directory != root {
		t.Fatalf("copy directory = %q, %v", directory, err)
	}
	updated := profile
	updated.Host = "second.example.test"
	if _, err := w.ServerProfiles("save", profile.Name, updated); err != nil {
		t.Fatal(err)
	}
	if _, err := w.ServerCopyDirectory(profile); err == nil {
		t.Fatal("accepted a destination whose host changed after selection")
	}
}

func TestServerConnectionPreferencesSurviveRestart(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state.json")
	paths := [2]string{root, root}
	w, err := openWorkspace(state, paths, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	first := remote.Profile{Protocol: "rclone", Name: "First", Host: "first", KeyFile: filepath.Join(root, "rclone.conf"), Icon: "folder", AutoStartup: true}
	second := first
	second.Name, second.Host, second.Icon, second.OnDemand = "Second", "second", "storage", true
	for _, profile := range []remote.Profile{first, second} {
		if _, err := w.ServerProfiles("save", "", profile); err != nil {
			t.Fatal(err)
		}
	}
	password := remote.Profile{Protocol: "webdav", Name: "Needs a password", Host: "example.test", Port: 443, User: "test", AutoStartup: true}
	if _, err := w.ServerProfiles("save", "", password); err == nil {
		t.Fatal("a password-only profile was enabled for automatic connection")
	}
	w, err = openWorkspace(state, paths, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	first.AutoStartup = false
	profiles, err := w.ServerProfiles("list", "", remote.Profile{})
	if err != nil || len(profiles) != 2 || profiles[0] != first || profiles[1] != second {
		t.Fatalf("restored profiles = %+v, %v", profiles, err)
	}
}

func TestStartingPositionAndSidebarAreSavedWithWorkspace(t *testing.T) {
	root := t.TempDir()
	left, right := newFolder(t, root, "left"), newFolder(t, root, "right")
	start := newFolder(t, left, "start")
	w, err := openWorkspace(filepath.Join(root, "state.json"), [2]string{left, right}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	view := navigateTest(t, w, 0, View, "")
	if _, err := w.SetPaneStart(0, view.Revision, 0, false); err != nil {
		t.Fatal(err)
	}
	if stateError := w.SetSidebar(false); stateError != "" {
		t.Fatal(stateError)
	}
	libraryTest(t, w, SaveWorkspace, 0, "Morning")
	w.SetSidebar(true)
	opened := libraryTest(t, w, RestoreWorkspace, 0, "Morning")
	if opened.Sidebar == nil || *opened.Sidebar || opened.Panes[0].Path != start || opened.Panes[0].StartingPath != start || opened.Panes[1].Path != right {
		t.Fatalf("wrong settings restored: %+v", opened.WorkspaceView)
	}
	if err := os.Remove(start); err != nil {
		t.Fatal(err)
	}
	opened = libraryTest(t, w, RestoreWorkspace, 0, "Morning")
	if opened.Panes[0].MissingPath != start || opened.Panes[0].Path != left {
		t.Fatalf("moved starting path was lost: %+v", opened.Panes[0])
	}
	if _, err := w.SetPaneStart(0, opened.Panes[0].Revision, -1, true); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceStartupPolicyAndTemporaryMode(t *testing.T) {
	root := t.TempDir()
	a, b := newFolder(t, root, "a"), newFolder(t, root, "b")
	path := filepath.Join(root, "state.json")
	open := func() *Workspace {
		t.Helper()
		w, err := openWorkspace(path, [2]string{a, b}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	w := open()
	libraryTest(t, w, SaveWorkspace, 0, "Opening")
	navigateTest(t, w, 0, GoTo, b)
	prefs := (diskState{}).browsePreferences()
	prefs.StartupWorkspace, prefs.Temporary = "named:Opening", true
	if err := w.SaveBrowsePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	w = open()
	if view := navigateTest(t, w, 0, View, ""); view.Path != a {
		t.Fatalf("named startup: %q", view.Path)
	}
	navigateTest(t, w, 0, NewTab, "")
	navigateTest(t, w, 0, GoTo, a)
	state, err := w.store.read()
	if err != nil || len(state.Session.Panes[0].Tabs) != 1 || state.Session.Panes[0].Tabs[0].Path != b {
		t.Fatalf("temporary mode overwrote previous session: %+v, %v", state.Session, err)
	}
	libraryTest(t, w, SaveWorkspace, 0, "Manual Save")
	state, err = w.store.read()
	if err != nil || len(state.Workspaces) != 2 || len(state.Workspaces[1].Workspace.Panes[0].Tabs) != 2 {
		t.Fatalf("temporary mode could not explicitly save a workspace: %+v, %v", state.Workspaces, err)
	}
	prefs.StartupWorkspace, prefs.StartupLayout, prefs.StartupPath, prefs.StartupView = "new", leftSplit, b, "icons"
	if err := w.SaveBrowsePreferences(prefs); err != nil {
		t.Fatal(err)
	}
	if view := libraryTest(t, open(), ListLibrary, 0, ""); view.Layout != leftSplit || len(view.Panes) != 3 || view.Panes[2].Path != b || view.Panes[2].ViewMode != "icons" {
		t.Fatalf("fresh startup preferences lost: %+v", view.WorkspaceView)
	}
}

func TestWorkspaceRecoveryRetainsMovedAndDeletedPaths(t *testing.T) {
	root := t.TempDir()
	left, right := newFolder(t, root, "left"), newFolder(t, root, "right")
	moved := newFolder(t, newFolder(t, left, "parent"), "moved")
	deleted := newFolder(t, right, "deleted")
	statePath := filepath.Join(root, "state.json")
	open := func() *Workspace {
		t.Helper()
		value, err := openWorkspace(statePath, [2]string{left, right}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	w := open()
	navigateTest(t, w, 0, GoTo, moved)
	navigateTest(t, w, 1, GoTo, deleted)
	libraryTest(t, w, AddBookmark, 0, "")
	libraryTest(t, w, AddBookmark, 1, "")
	libraryTest(t, w, SaveWorkspace, 0, "Before changes")
	newPath := filepath.Join(root, "relocated")
	if err := os.Rename(moved, newPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(deleted); err != nil {
		t.Fatal(err)
	}
	w = open()
	view := libraryTest(t, w, ListLibrary, 0, "")
	if view.Panes[0].MissingPath != moved || view.Panes[0].Path != filepath.Dir(moved) ||
		view.Panes[1].MissingPath != deleted || view.Panes[1].Path != right ||
		!view.Bookmarks[0].Unavailable || !view.Bookmarks[1].Unavailable {
		t.Fatalf("lost unavailable locations or selected the wrong fallback: %+v", view)
	}
	if _, err := w.Library(OpenBookmark, 0, moved); err == nil {
		t.Fatal("stale bookmark silently opened another folder")
	}
	if _, err := w.Library(AddBookmark, 0, ""); err == nil {
		t.Fatal("unconfirmed fallback became a bookmark")
	}
	name := "must-not-create"
	result := w.Operate(context.Background(), Operation{Action: fileops.Mkdir, Pane: 1, SourceRevision: view.Panes[1].Revision, Name: name})
	if result.Error == "" {
		t.Fatal("file operation used the fallback without approval")
	}
	if _, err := os.Stat(filepath.Join(right, name)); !os.IsNotExist(err) {
		t.Fatalf("unexpected file operation result: %v", err)
	}
	navigateTest(t, w, 1, AdoptFolder, "")
	w = open()
	if view := libraryTest(t, w, ListLibrary, 0, ""); view.Panes[0].MissingPath != moved || view.Panes[1].MissingPath != "" {
		t.Fatalf("adoption was not saved independently: %+v", view)
	}
	if err := os.Rename(newPath, moved); err != nil {
		t.Fatal(err)
	}
	if panel := navigateTest(t, w, 0, Refresh, ""); panel.Path != moved || panel.MissingPath != "" {
		t.Fatalf("retry did not recover original directory: %+v", panel)
	}
	view = libraryTest(t, w, RestoreWorkspace, 0, "Before changes")
	if view.Panes[0].Path != moved || view.Panes[1].MissingPath != deleted {
		t.Fatalf("named restore replaced original saved paths: %+v", view)
	}
}

func TestStateFailurePreservesFileAndConcurrentCatalogChanges(t *testing.T) {
	root := t.TempDir()
	left, right := newFolder(t, root, "left"), newFolder(t, root, "right")
	path := filepath.Join(root, "state.json")
	for _, bad := range []string{"{invalid", `{"version": 99}`} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		w, err := openWorkspace(path, [2]string{left, right}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		view := navigateTest(t, w, 0, NewTab, "")
		if view.StateError == "" || len(view.Tabs) != 2 {
			t.Fatalf("expected a useful session and state error: %+v", view)
		}
		contents, err := os.ReadFile(path)
		if err != nil || string(contents) != bad {
			t.Fatalf("unreadable state was modified: %q %v", contents, err)
		}
	}
	path = filepath.Join(root, "shared.json")
	w1, err := openWorkspace(path, [2]string{left, right}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	w2, err := openWorkspace(path, [2]string{left, right}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var failures [2]error
	wg.Go(func() { _, failures[0] = w1.Library(AddBookmark, 0, "") })
	wg.Go(func() { _, failures[1] = w2.Library(AddBookmark, 1, "") })
	wg.Wait()
	if failures[0] != nil || failures[1] != nil {
		t.Fatal(failures)
	}
	if view := libraryTest(t, w1, ListLibrary, 0, ""); len(view.Bookmarks) != 2 {
		t.Fatalf("one concurrent update was lost: %+v", view.Bookmarks)
	}
}

func TestBookmarkContextOperationsKeepTabsIndependent(t *testing.T) {
	root := t.TempDir()
	left, right := newFolder(t, root, "left"), newFolder(t, root, "right")
	bookmark := newFolder(t, left, "bookmark")
	state := filepath.Join(root, "state.json")
	w, err := Launch([]string{"--state", state}, [2]string{left, right})
	if err != nil {
		t.Fatal(err)
	}
	navigateTest(t, w, 0, GoTo, bookmark)
	if _, err := w.Library(AddBookmark, 0, ""); err != nil {
		t.Fatal(err)
	}
	navigateTest(t, w, 0, GoTo, left)
	view, err := w.Library(OpenBookmarkTab, 1, bookmark)
	if err != nil || view.ActivePane != 1 || len(view.Panes[1].Tabs) != 2 || view.Panes[1].Path != bookmark || view.Panes[0].Path != left {
		t.Fatalf("open bookmark tab: %+v, %v", view, err)
	}
	view, err = w.Library(StartAtBookmark, 0, bookmark)
	if err != nil || view.Panes[0].StartingPath != bookmark || view.Panes[0].Path != left {
		t.Fatalf("bookmark start: %+v, %v", view, err)
	}
	if err := os.Rename(bookmark, filepath.Join(left, "relocated")); err != nil {
		t.Fatal(err)
	}
	view, err = w.Library(OpenBookmarkTab, 1, bookmark)
	if err == nil || len(view.Panes[1].Tabs) != 2 {
		t.Fatalf("outdated bookmark created a fallback tab: %+v, %v", view, err)
	}
}

func newFolder(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func navigateTest(t *testing.T, w *Workspace, pane int, action Action, value string) Snapshot {
	t.Helper()
	result, err := w.Navigate(pane, action, value)
	if err != nil {
		t.Fatalf("%s %s: %v", action, value, err)
	}
	return result
}

func libraryTest(t *testing.T, w *Workspace, action LibraryAction, pane int, value string) LibraryView {
	t.Helper()
	result, err := w.Library(action, pane, value)
	if err != nil || strings.TrimSpace(result.StateError) != "" {
		t.Fatalf("%s %s: %v %s", action, value, err, result.StateError)
	}
	return result
}

func TestWorkspaceTabsAndWindowClone(t *testing.T) {
	base := t.TempDir()
	source := filepath.Join(base, "source")
	target := filepath.Join(base, "target")
	for _, path := range []string{source, target} {
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(base, "state.json")
	defaults := [2]string{source, target}
	launch := func() *Workspace {
		w, err := Launch([]string{"--state", state}, defaults)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	w := launch()
	if _, err := w.SetLayout("left-split"); err != nil {
		t.Fatal(err)
	}
	view, err := w.WorkspaceTabs("clone", "")
	if err != nil || view.Active != 1 || view.Layout != "left-split" || view.Panes[0].Path != source {
		t.Fatalf("clone: %+v, %v", view, err)
	}
	if _, err := w.Navigate(0, GoTo, target); err != nil {
		t.Fatal(err)
	}
	w = launch()
	view, err = w.WorkspaceTabs("list", "")
	if err != nil || view.Active != 1 || len(view.Titles) != 2 || view.Panes[0].Path != target {
		t.Fatalf("restore clone: %+v, %v", view, err)
	}
	view, err = w.WorkspaceTabs("select", "0")
	if err != nil || view.Panes[0].Path != source {
		t.Fatalf("original workspace changed: %+v, %v", view, err)
	}
	clonedPath, data, err := w.WindowLaunch(true)
	if err != nil {
		t.Fatal(err)
	}
	clone, err := LaunchWindow(clonedPath, defaults, strings.NewReader(string(data)))
	if err != nil {
		t.Fatal(err)
	}
	view, err = clone.WorkspaceTabs("list", "")
	if err != nil || view.Layout != "left-split" || view.Panes[0].Path != source {
		t.Fatalf("cloned window: %+v, %v", view, err)
	}
	if _, err := clone.Navigate(0, GoTo, target); err != nil {
		t.Fatal(err)
	}
	fresh, err := launch().WorkspaceTabs("list", "")
	if err != nil || fresh.Panes[0].Path != source {
		t.Fatalf("window overwrote primary session: %+v, %v", fresh, err)
	}
}

func TestRecoveryRecordRestoresWithoutOverwrite(t *testing.T) {
	base := t.TempDir()
	original := newFolder(t, base, "original")
	recovery := newFolder(t, original, ".xfolder-recovery-fixture")
	target := newFolder(t, base, "target")
	item := filepath.Join(recovery, "note")
	if err := os.WriteFile(item, []byte("old original"), 0o600); err != nil {
		t.Fatal(err)
	}
	occupied := filepath.Join(original, "note")
	if err := os.WriteFile(occupied, []byte("new original"), 0o600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--state", filepath.Join(base, "state.json")}
	w, err := Launch(args, [2]string{original, target})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.RecordRecoveries([]string{item}); err != nil {
		t.Fatal(err)
	}
	w, err = Launch(args, [2]string{original, target})
	if err != nil {
		t.Fatal(err)
	}
	got, err := w.Recoveries()
	if err != nil || len(got) != 1 || got[0].Original != occupied || got[0].Unavailable {
		t.Fatalf("recovery status: %+v %v", got, err)
	}
	if _, err := w.RestoreRecovery(context.Background(), item, ""); err == nil {
		t.Fatal("restoring must not overwrite the original name")
	}
	restored, err := w.RestoreRecovery(context.Background(), item, target)
	if err != nil || restored != filepath.Join(target, "note") {
		t.Fatalf("restore: %s %v", restored, err)
	}
	for path, want := range map[string]string{occupied: "new original", restored: "old original"} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatalf("%s: %q %v", path, data, err)
		}
	}
	if got, err := w.Recoveries(); err != nil || len(got) != 0 {
		t.Fatalf("restored recovery still listed: %+v %v", got, err)
	}
}
