package browser

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestServiceLaunchUsesCurrentValidatedSelection(t *testing.T) {
	root := t.TempDir()
	left, right := newFolder(t, root, "left"), newFolder(t, root, "right")
	files := []string{filepath.Join(left, "a #.txt"), filepath.Join(left, "b 中文.txt")}
	for _, path := range files {
		if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(root, "state.json")
	defaults := [2]string{left, right}
	w, err := Launch([]string{"--state", state}, defaults)
	if err != nil {
		t.Fatal(err)
	}
	item := QuickLaunch{Name: "Compare", Type: "service", Program: "  Compare Files  ", Args: []string{"$shelf"}}
	if _, err := w.QuickLaunches("save", "", item); err == nil {
		t.Fatal("service preset accepted custom arguments")
	}
	item.Args = nil
	if _, err := w.QuickLaunches("save", "", item); err != nil {
		t.Fatal(err)
	}
	w, err = Launch([]string{"--state", state}, defaults)
	if err != nil {
		t.Fatal(err)
	}
	view := navigateTest(t, w, 0, View, "")
	if _, err := w.PrepareLaunch(item.Name, 0, view.Revision, nil); err == nil {
		t.Fatal("service accepted an empty selection")
	}
	request, err := w.PrepareLaunch(item.Name, 0, view.Revision, []int{0, 1})
	if err != nil || request.Item.Program != "Compare Files" || !slices.Equal(files, request.Args) {
		t.Fatalf("unexpected service request: %+v, %v", request, err)
	}
	if err := os.Rename(files[0], files[0]+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(files[0], []byte("replacement"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := w.PrepareLaunch(item.Name, 0, view.Revision, []int{0, 1}); err == nil {
		t.Fatal("service accepted a replaced file")
	}
}

func TestQuickLaunchExpandsShelfPathsAsSeparateArguments(t *testing.T) {
	root := t.TempDir()
	left, right := newFolder(t, root, "left"), newFolder(t, root, "right")
	files := []string{filepath.Join(left, "a #.txt"), filepath.Join(right, "b 中文.txt")}
	for _, path := range files {
		if err := os.WriteFile(path, []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w, err := Launch([]string{"--state", filepath.Join(root, "state.json")}, [2]string{left, right})
	if err != nil {
		t.Fatal(err)
	}
	view := navigateTest(t, w, 0, View, "")
	if _, err := w.ChangeShelf("add", 0, view.Revision, nil, files); err != nil {
		t.Fatal(err)
	}
	for _, variable := range []string{"$stash_items", "$shelf"} {
		item := QuickLaunch{Name: variable, Type: "exec", Program: files[0], Args: []string{"--", variable}}
		if _, err := w.QuickLaunches("save", "", item); err != nil {
			t.Fatal(err)
		}
		request, err := w.PrepareLaunch(item.Name, 0, view.Revision, nil)
		if err != nil || !slices.Equal(request.Args, append([]string{"--"}, files...)) {
			t.Fatalf("%s was not expanded into individual paths: %+v, %v", variable, request.Args, err)
		}
	}
}
