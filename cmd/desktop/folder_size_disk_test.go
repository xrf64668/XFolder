package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Each child gets an empty in-memory cache and exits before the next mutation.
func TestFolderSizeAcrossProcesses(t *testing.T) {
	if phase := os.Getenv("XFOLDER_TEST_SIZE_PHASE"); phase != "" {
		dir := os.Getenv("XFOLDER_TEST_SIZE_ROOT")
		path := filepath.Join(dir, "tree")
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		store := sizeStore(filepath.Join(dir, "cache"))
		defer clearFolderSizes()
		scanned := false
		read := func(only bool) folderSizeResult {
			t.Helper()
			got, err := store.loadSize(t.Context(), path, info, t.Context().Err, func(int64) { scanned = true }, only)
			if err != nil {
				t.Fatal(err)
			}
			return got
		}
		switch phase {
		case "first":
			if got := read(false); !scanned || got.Bytes != 3 {
				t.Fatalf("cold read: %+v, scanned=%v", got, scanned)
			}
		case "reuse":
			if got := read(true); scanned || got.Limited || got.Bytes != 3 {
				t.Fatalf("restart: %+v, scanned=%v", got, scanned)
			}
		case "changed":
			if got := read(true); scanned || !got.Limited {
				t.Fatalf("stale cache used: %+v", got)
			}
			if got := read(false); !scanned || got.Bytes != 10 {
				t.Fatalf("refresh: %+v", got)
			}
		case "updated":
			if got := read(false); scanned || got.Bytes != 10 {
				t.Fatalf("updated size not reused: %+v", got)
			}
		case "missing":
			if got := read(true); scanned || !got.Limited {
				t.Fatalf("unexpected hit: %+v", got)
			}
		}
		return
	}

	dir := t.TempDir()
	nested := filepath.Join(dir, "tree", "a", "b")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	run := func(phase string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestFolderSizeAcrossProcesses$")
		cmd.Env = append(os.Environ(), "XFOLDER_TEST_SIZE_PHASE="+phase, "XFOLDER_TEST_SIZE_ROOT="+dir)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", phase, err, output)
		}
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(nested, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		settleSizeFixture()
	}
	write("file", "abc")
	run("first")
	run("reuse")
	write("file", "0123456789")
	run("changed")
	run("updated")
	write("second", "xyz")
	run("missing")
}

func TestFolderSizeDiskRejectsIncompleteAndDamagedCache(t *testing.T) {
	root := t.TempDir()
	t.Cleanup(clearFolderSizes)
	dir := filepath.Join(root, "dir")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	settleSizeFixture()
	store := sizeStore(filepath.Join(root, "cache"))
	file := filepath.Join(string(store), sizeRecordKey(dir))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err = store.loadSize(ctx, dir, info, ctx.Err, func(int64) { cancel() }, false)
	if err == nil {
		t.Fatal("expected cancellation")
	}
	if _, err = os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("canceled scan persisted")
	}
	got, err := store.loadSize(t.Context(), dir, info, t.Context().Err, nil, false)
	if err != nil || got.Bytes != 0 {
		t.Fatal("empty directory", got, err)
	}
	clearFolderSizes()
	got, err = store.loadSize(t.Context(), dir, info, t.Context().Err, nil, true)
	if err != nil || got.Limited || got.Bytes != 0 {
		t.Fatal("empty cache miss", got, err)
	}
	clearFolderSizes()
	if err := os.WriteFile(file, make([]byte, 100), 0600); err != nil {
		t.Fatal(err)
	}
	got, err = store.loadSize(t.Context(), dir, info, t.Context().Err, nil, true)
	if err != nil || !got.Limited {
		t.Fatal("damaged entry trusted", got, err)
	}
}
