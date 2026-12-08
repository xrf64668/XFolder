package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPaneSearchModesAndReveal(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	nested := newFolder(t, root, "child")
	hidden := newFolder(t, root, ".hidden")
	for dir, names := range map[string][]string{
		root:   {"ALPHA budget.txt", "alpha.txt", "notes[1].txt", "图.txt"},
		nested: {"alpha budget nested.TXT"}, hidden: {"alpha budget hidden.txt"}, other: {"alpha budget elsewhere.txt"},
	} {
		for _, name := range names {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("data"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	_ = os.Symlink(other, filepath.Join(root, "linked"))
	w, err := NewWorkspace([2]string{root, other})
	if err != nil {
		t.Fatal(err)
	}
	left := navigateTest(t, w, 0, View, "")
	check := func(request SearchRequest, expected ...string) {
		t.Helper()
		result, err := w.Search(context.Background(), 0, left.Revision, request)
		var actual []string
		for _, hit := range result.Hits {
			actual = append(actual, hit.Relative)
		}
		if err != nil || !slices.Equal(actual, expected) {
			t.Fatalf("%+v: got %v, error %v", request, actual, err)
		}
	}
	check(SearchRequest{Query: "budget alpha", Mode: "keyword"}, "ALPHA budget.txt")
	check(SearchRequest{Query: "budget alpha", Mode: "keyword", Recursive: true}, "ALPHA budget.txt", filepath.Join("child", "alpha budget nested.TXT"))
	check(SearchRequest{Query: "?.txt", Mode: "glob"}, "图.txt")
	check(SearchRequest{Query: "notes[?].txt", Mode: "glob"}, "notes[1].txt")
	check(SearchRequest{Query: `^alpha( budget)?\.txt$`, Mode: "regex"}, "ALPHA budget.txt", "alpha.txt")
	if _, err := w.Search(context.Background(), 0, left.Revision, SearchRequest{Query: "[", Mode: "regex"}); err == nil {
		t.Fatal("accepted invalid regex")
	}
	left = navigateTest(t, w, 0, ToggleHidden, "")
	check(SearchRequest{Query: "budget hidden", Mode: "keyword", Recursive: true}, filepath.Join(".hidden", "alpha budget hidden.txt"))
	if _, err := w.RevealSearch(0, left.Revision, filepath.Join("..", "outside")); err == nil {
		t.Fatal("reveal accepted traversal")
	}
	if _, err := w.RevealSearch(0, left.Revision, filepath.Join("linked", "alpha budget elsewhere.txt")); err == nil {
		t.Fatal("reveal crossed an external link")
	}
	revealed, err := w.RevealSearch(0, left.Revision, filepath.Join("child", "alpha budget nested.TXT"))
	if err != nil || revealed.Pane.Path != nested || revealed.Selected < 0 || revealed.Pane.Entries[revealed.Selected].Name != "alpha budget nested.TXT" {
		t.Fatalf("wrong reveal %+v %v", revealed, err)
	}
	if _, err := w.Search(context.Background(), 0, left.Revision, SearchRequest{Query: "alpha"}); err == nil {
		t.Fatal("stale search was accepted")
	}
}

func TestSearchLimitsAndCancellation(t *testing.T) {
	root := t.TempDir()
	for i := 0; i <= searchLimit; i++ {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("result-%04d", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w, err := NewWorkspace([2]string{root, root})
	if err != nil {
		t.Fatal(err)
	}
	view := navigateTest(t, w, 0, View, "")
	result, err := w.Search(context.Background(), 0, view.Revision, SearchRequest{Query: "result", Recursive: true})
	if err != nil || !result.Limited || len(result.Hits) != searchLimit {
		t.Fatalf("unexpected limit %d %v %v", len(result.Hits), result.Limited, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := w.Search(ctx, 0, view.Revision, SearchRequest{Query: "result", Recursive: true}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestDesktopViewsPersistPerTabAndListColumns(t *testing.T) {
	root := t.TempDir()
	parent := newFolder(t, root, "parent")
	other := newFolder(t, root, "other")
	child := newFolder(t, parent, "child")
	if err := os.WriteFile(filepath.Join(child, "nested.txt"), []byte("file"), 0o700); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, "state.json")
	w, err := openWorkspace(state, [2]string{parent, other}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	left := navigateTest(t, w, 0, SetView, "columns")
	column, err := w.Columns(0, left.Revision, 0)
	if err != nil || len(column.Parent) != 2 || len(column.Children) != 1 || column.Children[0].Path != filepath.Join("child", "nested.txt") {
		t.Fatalf("wrong columns %+v %v", column, err)
	}
	navigateTest(t, w, 0, NewTab, "")
	navigateTest(t, w, 0, SetView, "gallery")
	w, err = openWorkspace(state, [2]string{parent, other}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if got := navigateTest(t, w, 0, View, ""); got.ViewMode != "gallery" {
		t.Fatal(got.ViewMode)
	}
	if got := navigateTest(t, w, 0, SelectTab, "0"); got.ViewMode != "columns" {
		t.Fatal(got.ViewMode)
	}
	if got := navigateTest(t, w, 1, View, ""); got.ViewMode != "list" {
		t.Fatal(got.ViewMode)
	}
	if displayMode(os.ModeDir|os.ModeSetgid|0o755) != "drwxr-sr-x" || displayMode(os.ModeSymlink|0o777) != "lrwxrwxrwx" {
		t.Fatal("wrong POSIX permission display")
	}
}

func BenchmarkLargeDirectory(b *testing.B) {
	dir := b.TempDir()
	for index := range 6000 {
		if index%20 == 0 {
			if err := os.Mkdir(filepath.Join(dir, fmt.Sprintf("Project-%06d", index)), 0700); err != nil {
				b.Fatal(err)
			}
		} else if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("Report-%06d.txt", index)), nil, 0600); err != nil {
			b.Fatal(err)
		}
	}
	b.Run("List", func(b *testing.B) {
		for b.Loop() {
			entries, err := readEntries(dir, false, false)
			if err != nil || len(entries) != 6000 {
				b.Fatalf("listing: %d, %v", len(entries), err)
			}
		}
	})
	b.Run("Complete", func(b *testing.B) {
		for b.Loop() {
			entries, err := addressDirectories(dir, "PROJ", false, 100)
			if err != nil || len(entries) != 100 {
				b.Fatalf("completion: %d, %v", len(entries), err)
			}
		}
	})
}
