package browser

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"xfolder/internal/fileops"
)

func TestAddressPreferencesSurviveSessionWrites(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state.json")
	open := func() *Workspace {
		t.Helper()
		w, err := openWorkspace(state, [2]string{root, root}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	w := open()
	if initial := libraryTest(t, w, ListLibrary, 0, "").Address; !initial.HideActions || initial.HideHistory {
		t.Fatalf("unexpected defaults: %+v", initial)
	}
	want := AddressPreferences{Bottom: true, Colored: true, HideHistory: true, CollapseTail: true, ShortHome: true, ExpandOnHover: true, Hidden: true}
	if err := w.SaveAddressPreferences(want); err != nil {
		t.Fatal(err)
	}
	navigateTest(t, w, 1, NewTab, "")
	if got := libraryTest(t, open(), ListLibrary, 0, "").Address; got != want {
		t.Fatalf("reloaded preferences = %+v, want %+v", got, want)
	}
}

func TestAddressDropUsesExplicitAncestorAndRejectsConflicts(t *testing.T) {
	root := t.TempDir()
	left := newFolder(t, root, "left")
	right := newFolder(t, root, "right")
	child := newFolder(t, right, "child")
	write := func(folder, name, content string) string {
		t.Helper()
		path := filepath.Join(folder, name)
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	sourcePath := write(left, "item.txt", "source")
	newFolder(t, left, "folder")
	w, err := NewWorkspace([2]string{left, child})
	if err != nil {
		t.Fatal(err)
	}
	source := navigateTest(t, w, 0, View, "")
	target := navigateTest(t, w, 1, View, "")
	row := slices.IndexFunc(source.Entries, func(entry Entry) bool { return entry.Name == "item.txt" })
	operation := Operation{
		Action: fileops.Copy, Pane: 0, SourceRevision: source.Revision, TargetRevision: target.Revision,
		Row: row, Drop: &DropTarget{Pane: 1, Path: right},
	}
	result := w.Operate(context.Background(), operation)
	if result.Error != "" || result.File.Destination != filepath.Join(right, "item.txt") || result.Completed != 1 {
		t.Fatalf("ancestor copy failed: %+v", result)
	}
	if _, err := os.Stat(filepath.Join(child, "item.txt")); !os.IsNotExist(err) {
		t.Fatalf("copy wrote to active child: %v", err)
	}
	operation.Action = fileops.Move
	operation.SourceRevision, operation.TargetRevision = result.Panes[0].Revision, result.Panes[1].Revision
	result = w.Operate(context.Background(), operation)
	if result.Code != "conflict" || result.Completed != 0 {
		t.Fatalf("expected conflict: %+v", result)
	}
	if data, err := os.ReadFile(sourcePath); err != nil || string(data) != "source" {
		t.Fatalf("source changed: %q, %v", data, err)
	}
	batchSource := write(root, "new.txt", "new")
	operation.Action = fileops.Copy
	operation.TargetRevision = result.Panes[1].Revision
	operation.Paths = []string{batchSource, sourcePath}
	result = w.Operate(context.Background(), operation)
	if result.Code != "conflict" || result.Completed != 1 {
		t.Fatalf("expected one committed item and a conflict: %+v", result)
	}
	operation.Drop.Path = left
	operation.TargetRevision = result.Panes[1].Revision
	if rejected := w.Operate(context.Background(), operation); rejected.Error == "" {
		t.Fatal("accepted a drop outside the target pane's address")
	}
	source = result.Panes[0]
	row = slices.IndexFunc(source.Entries, func(entry Entry) bool { return entry.Directory })
	opened, err := w.OpenAddressDrop(1, 0, source.Revision, row)
	if err != nil || opened.Path != filepath.Join(left, "folder") {
		t.Fatalf("open dropped folder = %q, %v", opened.Path, err)
	}
	if _, err := w.OpenAddressDrop(1, 0, source.Revision, row+1); err == nil {
		t.Fatal("opened a regular file as a dropped folder")
	}
}

func TestAddressBreadcrumbsAndChildren(t *testing.T) {
	root := t.TempDir()
	left, right := newFolder(t, root, "Left"), newFolder(t, root, "Right")
	nested := newFolder(t, left, "Nested")
	newFolder(t, left, "目录")
	newFolder(t, left, ".hidden")
	if err := os.WriteFile(filepath.Join(left, "file.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	link := os.Symlink(nested, filepath.Join(left, "Link")) == nil
	w, err := NewWorkspace([2]string{nested, right})
	if err != nil {
		t.Fatal(err)
	}
	view := navigateTest(t, w, 0, View, "")
	crumbs := view.Breadcrumbs
	if len(crumbs) < 3 || crumbs[len(crumbs)-2] != (PathSegment{Name: "Left", Path: left}) || crumbs[len(crumbs)-1].Path != nested {
		t.Fatalf("wrong breadcrumb chain: %+v", crumbs)
	}
	for i := 1; i < len(crumbs); i++ {
		if filepath.Dir(crumbs[i].Path) != crumbs[i-1].Path {
			t.Fatalf("wrong ancestor for %+v", crumbs[i])
		}
	}
	children, err := w.AddressChildren(0, view.Revision, left)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Nested", "目录"}
	if link {
		want = append([]string{"Link"}, want...)
	}
	names := []string{}
	for _, child := range children {
		names = append(names, child.Name)
		if child.Path != filepath.Join(left, child.Name) {
			t.Fatalf("invalid child path: %+v", child)
		}
	}
	if !slices.Equal(names, want) {
		t.Fatalf("children = %v, want %v", names, want)
	}
	if _, err := w.AddressChildren(0, view.Revision, right); err == nil {
		t.Fatal("expanded a directory from a different pane")
	}
	view = navigateTest(t, w, 0, ToggleHidden, "")
	children, err = w.AddressChildren(0, view.Revision, left)
	if err != nil || !slices.Contains(children, PathSegment{Name: ".hidden", Path: filepath.Join(left, ".hidden")}) {
		t.Fatalf("hidden folder unavailable: %v, %v", children, err)
	}
	if err := os.Remove(nested); err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddressChildren(0, view.Revision, nested); err == nil {
		t.Fatal("expanded a deleted directory")
	}
	if _, err := w.Navigate(0, GoTo, nested); err == nil {
		t.Fatal("navigated to a deleted directory")
	}
	view = navigateTest(t, w, 0, Refresh, "")
	if view.MissingPath != nested || view.Breadcrumbs[len(view.Breadcrumbs)-1].Path != left {
		t.Fatalf("wrong fallback breadcrumbs: %+v", view)
	}
	if _, err := w.AddressChildren(0, view.Revision, left); err != nil {
		t.Fatalf("could not expand available fallback directory: %v", err)
	}
}

func TestAddressCompletion(t *testing.T) {
	root := t.TempDir()
	left, right := newFolder(t, root, "Left"), newFolder(t, root, "Right")
	project := newFolder(t, left, "Project 资料")
	newFolder(t, project, "Reports")
	newFolder(t, right, "Project Right")
	newFolder(t, left, ".hidden")
	if err := os.WriteFile(filepath.Join(left, "project.txt"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if os.PathSeparator == '/' {
		t.Setenv("HOME", left)
	} else {
		t.Setenv("USERPROFILE", left)
	}
	w, err := NewWorkspace([2]string{left, right})
	if err != nil {
		t.Fatal(err)
	}
	first := navigateTest(t, w, 0, View, "")
	second := navigateTest(t, w, 1, View, "")
	sep := string(filepath.Separator)
	for _, test := range []struct {
		pane                 int
		revision             uint64
		before, after        string
		name, insert, suffix string
	}{
		{0, first.Revision, "pro", "", "Project 资料", "Project 资料" + sep, ""},
		{0, first.Revision, left + sep + "Pro", "ject" + sep + "Reports", "Project 资料", project + sep, "Reports"},
		{0, first.Revision, "~" + sep + "Pr", "", "Project 资料", "~" + sep + "Project 资料" + sep, ""},
		{0, first.Revision, ".." + sep + "Ri", "", "Right", ".." + sep + "Right" + sep, ""},
		{0, first.Revision, ".hi", "", ".hidden", ".hidden" + sep, ""},
		{1, second.Revision, "Pr", "", "Project Right", "Project Right" + sep, ""},
	} {
		t.Run(strings.Join([]string{test.before, test.after, test.name}, " "), func(t *testing.T) {
			got, err := w.CompleteAddress(test.pane, test.revision, test.before, test.after)
			want := []AddressCompletion{{Name: test.name, Insert: test.insert, Suffix: test.suffix}}
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("completion = %+v, %v; want %+v", got, err, want)
			}
		})
	}
	if items, err := w.CompleteAddress(0, first.Revision, "", ""); err != nil || len(items) != 1 || items[0].Name != "Project 资料" {
		t.Fatalf("empty input should show visible directories: %v, %v", items, err)
	}
	if _, err := w.CompleteAddress(0, first.Revision, "missing"+sep, ""); err == nil {
		t.Fatal("completed inside a missing directory")
	}
	navigateTest(t, w, 0, NewTab, "")
	if _, err := w.CompleteAddress(0, first.Revision, "Pr", ""); err == nil {
		t.Fatal("completed using the old tab revision")
	}
}
