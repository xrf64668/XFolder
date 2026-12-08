package fileops

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
)

func TestMkdirAndRenameRejectConflicts(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	request := Request{Action: Mkdir, SourceDir: dir, NewName: "资料"}
	if _, err := Run(ctx, request); err != nil {
		t.Fatal(err)
	}
	assertConflict(t, request)
	request.NewName = "../escape"
	if _, err := Run(ctx, request); err == nil {
		t.Fatal("directory traversal was accepted")
	}
	writeFile(t, dir, "old", "source")
	writeFile(t, dir, "existing", "keep")
	request = Request{Action: Rename, SourceDir: dir, Name: "old", NewName: "existing"}
	assertConflict(t, request)
	assertFile(t, filepath.Join(dir, "old"), "source")
	assertFile(t, filepath.Join(dir, "existing"), "keep")
	request.NewName = "new"
	if _, err := Run(ctx, request); err != nil {
		t.Fatal(err)
	}
	assertMissing(t, filepath.Join(dir, "old"))
	assertFile(t, filepath.Join(dir, "new"), "source")
}

func TestCopyAndMovePreserveEntries(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	if err := os.Mkdir(filepath.Join(source, "tree"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(source, "tree"), ".inside", "payload")
	request := Request{Action: Copy, SourceDir: source, TargetDir: target, Name: "tree"}
	if _, err := Run(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	assertFile(t, filepath.Join(source, "tree", ".inside"), "payload")
	assertFile(t, filepath.Join(target, "tree", ".inside"), "payload")
	assertConflict(t, request)
	request.Action = Move
	assertConflict(t, request)
	assertFile(t, filepath.Join(source, "tree", ".inside"), "payload")
	assertFile(t, filepath.Join(target, "tree", ".inside"), "payload")
	request.TargetDir = filepath.Join(source, "tree")
	for _, action := range []Action{Copy, Move} {
		request.Action = action
		if _, err := Run(context.Background(), request); err == nil {
			t.Fatalf("%s allowed a destination inside itself", action)
		}
		assertMissing(t, filepath.Join(source, "tree", "tree"))
	}
	request.Action, request.TargetDir = Move, t.TempDir()
	if _, err := Run(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	assertMissing(t, filepath.Join(source, "tree"))
	assertFile(t, filepath.Join(request.TargetDir, "tree", ".inside"), "payload")
}

func TestTransferFailureCleansStage(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	writeFile(t, source, "data", strings.Repeat("original", 100000))
	request := Request{Action: Copy, SourceDir: source, TargetDir: target, Name: "data"}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx = &afterStaging{Context: ctx, target: target, trigger: cancel}
	if _, err := Run(ctx, request); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation after staging, got %v", err)
	}
	assertMissing(t, filepath.Join(target, "data"))
	assertNoStage(t, target)
	assertFile(t, filepath.Join(source, "data"), strings.Repeat("original", 100000))
	ctx = &afterStaging{Context: context.Background(), target: target, trigger: func() {
		writeFile(t, target, "data", "competing writer")
	}}
	if _, err := Run(ctx, request); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("expected late conflict, got %v", err)
	}
	assertFile(t, filepath.Join(target, "data"), "competing writer")
	assertNoStage(t, target)
	assertFile(t, filepath.Join(source, "data"), strings.Repeat("original", 100000))
	request.TargetDir = filepath.Join(target, "data")
	if _, err := Run(context.Background(), request); err == nil {
		t.Fatal("copied into a destination that is a file")
	}
	assertFile(t, filepath.Join(source, "data"), strings.Repeat("original", 100000))
}

type afterStaging struct {
	context.Context
	target  string
	trigger func()
	fired   bool
}

func (c *afterStaging) Err() error {
	items, _ := filepath.Glob(filepath.Join(c.target, ".xfolder-copy-*", "item"))
	if !c.fired && len(items) != 0 {
		info, err := os.Stat(items[0])
		if err == nil && info.Size() > 0 {
			c.fired = true
			c.trigger()
		}
	}
	return c.Context.Err()
}

func TestCopyPreservesLinksWithoutReadingTargets(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	tree := filepath.Join(source, "tree")
	if err := os.Mkdir(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, tree, "ordinary", "keep")
	if err := os.Symlink("ordinary", filepath.Join(tree, "link")); err != nil {
		t.Skipf("could not create a symbolic link: %v", err)
	}
	if err := os.Symlink("../nonexistent", filepath.Join(tree, "dangling")); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(context.Background(), Request{Action: Copy, SourceDir: source, TargetDir: target, Name: "tree"}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"link": "ordinary", "dangling": "../nonexistent"} {
		got, err := os.Readlink(filepath.Join(target, "tree", name))
		if err != nil || got != want {
			t.Fatalf("%s: %q %v", name, got, err)
		}
	}
	assertNoStage(t, target)
	assertFile(t, filepath.Join(tree, "link"), "keep")
}

func TestExclusiveRenameConcurrent(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "one", "first")
	writeFile(t, dir, "two", "second")
	start := make(chan struct{})
	var wg sync.WaitGroup
	var results [2]error
	for index, name := range []string{"one", "two"} {
		wg.Go(func() {
			<-start
			results[index] = renameNoReplace(filepath.Join(dir, name), filepath.Join(dir, "out"))
		})
	}
	close(start)
	wg.Wait()
	switch {
	case results[0] == nil && errors.Is(results[1], fs.ErrExist):
		assertFile(t, filepath.Join(dir, "out"), "first")
		assertFile(t, filepath.Join(dir, "two"), "second")
	case results[1] == nil && errors.Is(results[0], fs.ErrExist):
		assertFile(t, filepath.Join(dir, "out"), "second")
		assertFile(t, filepath.Join(dir, "one"), "first")
	default:
		t.Fatalf("expected exactly one successful rename, got %v", results)
	}
}

func TestCrossVolumeMoveRecovery(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	name := "original"
	writeFile(t, source, name, "source bytes")
	path := filepath.Join(source, name)
	if volume := os.Getenv("XFOLDER_TEST_OTHER_VOLUME"); volume != "" {
		var err error
		target, err = os.MkdirTemp(volume, "xfolder-test-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(target) })
		if err := renameNoReplace(path, filepath.Join(target, "probe")); !errors.Is(err, crossDeviceError) {
			t.Fatalf("volume did not produce a cross-device error: %v", err)
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(target, name)
	var result Result
	if os.Getenv("XFOLDER_TEST_OTHER_VOLUME") == "" {
		result, err = transfer(context.Background(), path, destination, info, true)
	} else {
		result, err = Run(context.Background(), Request{Action: Move, SourceDir: source, TargetDir: target, Name: name})
	}
	if err != nil || result.RecoveryPath == "" {
		t.Fatalf("move result %+v, error %v", result, err)
	}
	assertMissing(t, path)
	assertFile(t, destination, "source bytes")
	assertFile(t, result.RecoveryPath, "source bytes")
	assertNoStage(t, target)
}

func TestCrossVolumeMoveDiskFull(t *testing.T) {
	volume := os.Getenv("XFOLDER_TEST_SMALL_VOLUME")
	if volume == "" {
		t.Skip("set XFOLDER_TEST_SMALL_VOLUME to a dedicated test volume smaller than 160 MiB")
	}
	source := t.TempDir()
	name, size := "large", int64(160<<20)
	path := filepath.Join(source, name)
	writeFile(t, source, name, "source survives")
	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}
	target, err := os.MkdirTemp(volume, "xfolder-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(target) })
	if err := renameNoReplace(path, filepath.Join(target, "probe")); !errors.Is(err, crossDeviceError) {
		t.Fatalf("test volume did not produce a cross-device error: %v", err)
	}
	result, err := Run(context.Background(), Request{Action: Move, SourceDir: source, TargetDir: target, Name: name})
	if !errors.Is(err, syscall.ENOSPC) || result != (Result{}) {
		t.Fatalf("expected disk-full failure without publication: %+v, %v", result, err)
	}
	assertMissing(t, filepath.Join(target, name))
	assertNoStage(t, target)
	info, err := os.Lstat(path)
	if err != nil || info.Size() != size {
		t.Fatalf("expected original file of size %d: %v, %v", size, info, err)
	}
}

func assertConflict(t *testing.T, request Request) {
	t.Helper()
	if _, err := Run(context.Background(), request); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("expected conflict, got %v", err)
	}
}

func writeFile(t *testing.T, dir, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func assertFile(t *testing.T, path, contents string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil || string(data) != contents {
		t.Fatalf("%s: expected %d bytes, got %d, error %v", path, len(contents), len(data), err)
	}
}

func assertMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("%s: expected absent, got %v", path, err)
	}
}

func assertNoStage(t *testing.T, dir string) {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, ".xfolder-copy-*"))
	if err != nil || len(paths) != 0 {
		t.Fatalf("expected no copy stages, got %v, error %v", paths, err)
	}
}
