package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"xfolder/internal/browser"
)

func TestFolderSizeBatchesCacheAndCancellation(t *testing.T) {
	dir := t.TempDir()
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 300; i++ {
		if err := os.WriteFile(filepath.Join(sub, fmt.Sprint(i)), []byte("1234"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(dir, filepath.Join(sub, "loop")); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, err = cachedFolderSize(ctx, dir, info, ctx.Err, func(int64) { cancel() })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled scan: %v", err)
	}
	if _, ok := lookupFolderSize(dir, info); ok {
		t.Fatal("canceled result was cached")
	}
	result, err := cachedFolderSize(t.Context(), dir, info, t.Context().Err, nil)
	if err != nil || result.Bytes != 1200 || result.Skipped != 0 {
		t.Fatalf("size %+v: %v", result, err)
	}
	cached, err := cachedFolderSize(t.Context(), dir, info, t.Context().Err, func(int64) { t.Fatal("unexpected rescan") })
	if err != nil || cached != result {
		t.Fatalf("cached size %+v: %v", cached, err)
	}
}

func TestFolderSizeInaccessibleSubdirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix permissions")
	}
	dir := t.TempDir()
	sub := filepath.Join(dir, "private")
	if err := os.Mkdir(sub, 0000); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(sub, 0700)
	if _, err := os.ReadDir(sub); !errors.Is(err, os.ErrPermission) {
		t.Skip("directory is readable with current privileges")
	}
	if err := os.WriteFile(filepath.Join(dir, "visible"), []byte("visible"), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	result, err := scanFolderSize(dir, info, t.Context().Err, nil)
	if err != nil || result.Bytes != 7 || result.Skipped != 1 {
		t.Fatalf("partial size %+v: %v", result, err)
	}
	info, err = os.Stat(sub)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := scanFolderSize(sub, info, t.Context().Err, nil); !errors.Is(err, os.ErrPermission) {
		t.Fatalf("inaccessible root: %v", err)
	}
}

func TestFolderSizeSharedScanLeavesSlotForOtherDirectories(t *testing.T) {
	dir := t.TempDir()
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := cachedFolderSize(ctx, dir, info, ctx.Err, func(int64) {
			close(started)
			<-ctx.Done()
		})
		done <- err
	}()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("scan ended before progress: %v", err)
	}
	// A duplicate request must wait without claiming the second slot.
	waiter, stop := context.WithCancel(ctx)
	defer stop()
	checked := make(chan struct{})
	duplicate := make(chan error, 1)
	go func() {
		_, err := cachedFolderSize(waiter, dir, info, func() error {
			select {
			case <-checked:
			default:
				close(checked)
			}
			return waiter.Err()
		}, func(int64) { t.Error("duplicate scan") })
		duplicate <- err
	}()
	<-checked
	other := t.TempDir()
	otherInfo, err := os.Stat(other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cachedFolderSize(ctx, other, otherInfo, ctx.Err, nil); err != nil {
		t.Fatal(err)
	}
	stop()
	if err := <-duplicate; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel waiting scan: %v", err)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel first scan: %v", err)
	}
}

func TestSelectionSizeBudgetAndManualRetry(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a", "b"} {
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "data"), []byte("abc"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	w, err := browser.Launch([]string{"--state", filepath.Join(t.TempDir(), "state.json")}, [2]string{root, root})
	if err != nil {
		t.Fatal(err)
	}
	view, err := w.Navigate(0, browser.Refresh, "")
	if err != nil {
		t.Fatal(err)
	}
	b := &Browser{workspace: w}
	rows := []int{0, 1}
	path, info, err := w.SelectedPath(0, view.Revision, rows[1])
	if err != nil {
		t.Fatal(err)
	}
	// Simulate another pane still scanning the second folder.
	wait := make(chan struct{})
	folderSizeCache.Lock()
	folderSizeCache.running[path] = wait
	folderSizeCache.Unlock()
	quick, err := b.FolderSizes(0, view.Revision, rows, 1, false)
	folderSizeCache.Lock()
	delete(folderSizeCache.running, path)
	close(wait)
	folderSizeCache.Unlock()
	if err != nil || !quick.Limited || quick.Bytes != 0 {
		t.Fatalf("partial selection must not look complete: %+v, %v", quick, err)
	}
	if _, ok := lookupFolderSize(path, info); ok {
		t.Fatal("cached an incomplete scan")
	}
	for i, full := range []bool{true, false} {
		got, err := b.FolderSizes(0, view.Revision, rows, uint64(2+i), full)
		if err != nil || got.Limited || got.Bytes != 6 {
			t.Fatalf("full=%v: %+v, %v", full, got, err)
		}
	}
}

func TestCancelSelectionSizeMatchesTicket(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := &Browser{}
	b.sizes[0] = &selectionSizeJob{ticket: 2, cancel: cancel}
	b.CancelFolderSizes(0, 1)
	b.CancelFolderSizes(1, 2)
	if ctx.Err() != nil {
		t.Fatal("stale or unrelated cancellation stopped current selection")
	}
	b.CancelFolderSizes(0, 2)
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("current scan was not canceled")
	}
}
