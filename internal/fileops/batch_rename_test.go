package fileops

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestBatchRenameSwapConflictAndCancellation(t *testing.T) {
	dir := t.TempDir()
	items := []RenameItem{{From: "a", To: "b"}, {From: "b", To: "a"}}
	for i := range items {
		path := filepath.Join(dir, items[i].From)
		if err := os.WriteFile(path, []byte(items[i].From), 0o600); err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		items[i].Info = info
	}
	conflict := append([]RenameItem{}, items...)
	conflict[0].To = "a"
	if _, _, err := BatchRename(context.Background(), dir, conflict); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("duplicate target: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, recovery, err := BatchRename(ctx, dir, items); !errors.Is(err, context.Canceled) || recovery != "" {
		t.Fatalf("cancelled: recovery=%q, %v", recovery, err)
	}
	changed, recovery, err := BatchRename(context.Background(), dir, items)
	if err != nil || changed != 2 || recovery != "" {
		t.Fatalf("swap: changed=%d, recovery=%q, %v", changed, recovery, err)
	}
	for _, item := range items {
		data, err := os.ReadFile(filepath.Join(dir, item.To))
		if err != nil || string(data) != item.From {
			t.Fatalf("%s: data=%q, %v", item.To, data, err)
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Fatalf("unexpected staging data: %v, %v", entries, err)
	}
}

type cancelOnPublication struct {
	context.Context
	path string
}

func (c cancelOnPublication) Err() error {
	if _, err := os.Stat(c.path); err == nil {
		return context.Canceled
	}
	return c.Context.Err()
}

func TestBatchRenameCancellationAfterFirstPublicationRollsBack(t *testing.T) {
	dir := t.TempDir()
	items := []RenameItem{{From: "a", To: "new-a"}, {From: "b", To: "new-b"}}
	for i, item := range items {
		writeFile(t, dir, item.From, item.From)
		info, err := os.Lstat(filepath.Join(dir, item.From))
		if err != nil {
			t.Fatal(err)
		}
		items[i].Info = info
	}
	ctx := cancelOnPublication{Context: context.Background(), path: filepath.Join(dir, "new-a")}
	changed, recovery, err := BatchRename(ctx, dir, items)
	if changed != 0 || recovery != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("rollback: changed=%d, recovery=%q, %v", changed, recovery, err)
	}
	for _, item := range items {
		assertFile(t, filepath.Join(dir, item.From), item.From)
		assertMissing(t, filepath.Join(dir, item.To))
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 2 {
		t.Fatalf("unexpected staging data after rollback: %v, %v", entries, err)
	}
}
