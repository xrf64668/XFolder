package fileops

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestLinuxTrashMetadataAndRestore(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	t.Setenv("XDG_DATA_HOME", data)
	ctx := context.Background()
	name := "a #?.txt"
	var entries []Result
	for _, label := range []string{"one", "two"} {
		dir := filepath.Join(root, label)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		source := filepath.Join(dir, name)
		if err := os.WriteFile(source, []byte(label), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := Run(ctx, Request{Action: Trash, SourceDir: dir, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		if out.Undo == nil {
			t.Skip("filesystem does not expose stable file identities")
		}
		record := filepath.Join(data, "Trash", "info", filepath.Base(out.Destination)+".trashinfo")
		metadata, err := os.ReadFile(record)
		if err != nil || !strings.HasPrefix(string(metadata), trashInfoHeader(source)) ||
			!strings.Contains(string(metadata), "a%20%23%3F.txt") {
			t.Fatalf("metadata = %q, %v", metadata, err)
		}
		entries = append(entries, out)
	}
	if entries[0].Destination == entries[1].Destination {
		t.Fatal("second item overwrote the first")
	}
	first := entries[0]
	if err := os.WriteFile(first.Undo.Original, []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Undo(ctx, Trash, *first.Undo); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("want conflict, got %v", err)
	}
	if err := os.Rename(first.Undo.Original, filepath.Join(root, "new")); err != nil {
		t.Fatal(err)
	}
	for i, entry := range entries {
		result, err := Undo(ctx, Trash, *entry.Undo)
		if err != nil {
			t.Fatal(err)
		}
		expected := []string{"one", "two"}[i]
		data, err := os.ReadFile(result.Destination)
		if err != nil || string(data) != expected {
			t.Fatalf("restored payload = %q, %v", data, err)
		}
	}
	for _, path := range []string{"files", "info"} {
		items, err := os.ReadDir(filepath.Join(data, "Trash", path))
		if err != nil || len(items) != 0 {
			t.Fatalf("Trash %s: %v, %v", path, items, err)
		}
	}
}

func TestLinuxTrashUsesTheMountedVolume(t *testing.T) {
	mount := os.Getenv("XFOLDER_TEST_TRASH_VOLUME")
	if mount == "" {
		t.Skip("set XFOLDER_TEST_TRASH_VOLUME to an isolated mounted filesystem")
	}
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	if mountID(mount) == 0 || mountID(mount) == mountID(os.Getenv("XDG_DATA_HOME")) {
		t.Fatal("test requires a separate mounted filesystem")
	}
	ctx := context.Background()
	uid := strconv.Itoa(os.Geteuid())
	for _, relative := range []string{".Trash-" + uid, ".Trash/" + uid} {
		if strings.HasPrefix(relative, ".Trash/") {
			if err := os.Mkdir(filepath.Join(mount, ".Trash"), 0o777|os.ModeSticky); err != nil {
				t.Fatal(err)
			}
		}
		folder, err := os.MkdirTemp(mount, "qa-")
		if err != nil {
			t.Fatal(err)
		}
		source := filepath.Join(folder, "file")
		if err := os.WriteFile(source, []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}
		out, err := Run(ctx, Request{Action: Trash, SourceDir: folder, Name: "file"})
		if err != nil || out.Undo == nil {
			t.Fatalf("move to mounted-volume Trash: %+v, %v", out, err)
		}
		trash := filepath.Join(mount, relative)
		if filepath.Dir(out.Destination) != filepath.Join(trash, "files") {
			t.Fatalf("unexpected Trash path %s", out.Destination)
		}
		if _, err := Run(ctx, Request{Action: Trash, SourceDir: filepath.Dir(out.Destination), Name: filepath.Base(out.Destination)}); err == nil {
			t.Fatal("an existing Trash entry was moved again")
		}
		infoFile := filepath.Join(trash, "info", filepath.Base(out.Destination)+".trashinfo")
		metadata, err := os.ReadFile(infoFile)
		if err != nil || !strings.HasPrefix(string(metadata), trashInfoHeader(filepath.Join(filepath.Base(folder), "file"))) {
			t.Fatalf("volume Trash metadata = %q, %v", metadata, err)
		}
		if _, err := Undo(ctx, Trash, *out.Undo); err != nil {
			t.Fatal(err)
		}
		original, err := os.ReadFile(source)
		if err != nil || string(original) != "original" {
			t.Fatalf("restored volume data = %q, %v", original, err)
		}
		if _, err := os.Lstat(infoFile); !os.IsNotExist(err) {
			t.Fatalf("Trash metadata remains after restore: %v", err)
		}
	}
}
