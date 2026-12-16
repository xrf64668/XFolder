package fileops

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func archiveFixture(t *testing.T, dir string, files map[string]string) LocalItem {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for name, contents := range files {
		item, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := item.Write([]byte(contents)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "sample.zip")
	if err := os.WriteFile(path, buf.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return LocalItem{Path: path, Info: info}
}

func assertArchiveFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("%s = %q, %v; expected %q", path, got, err, want)
	}
}

func TestArchiveOverwrite(t *testing.T) {
	for _, mode := range []string{"here", "named", "chosen", "partial", "cancel", "changed", "merge", "fresh"} {
		t.Run(mode, func(t *testing.T) {
			parent := t.TempDir()
			source := archiveFixture(t, parent, map[string]string{"docs/a": "new A", "docs/b": "new B", "new": "added"})
			target := parent
			dest := ArchiveDestination{}
			var selection []string
			if mode == "named" || mode == "partial" {
				folder := "sample"
				dest.Folder = &folder
				target = filepath.Join(parent, folder)
			} else if mode == "chosen" {
				target = t.TempDir()
				dest.Directory = target
			}
			if mode == "partial" {
				selection = []string{"docs/a"}
			}
			a, b := filepath.Join(target, "docs/a"), filepath.Join(target, "docs/b")
			keep := filepath.Join(target, "docs/keep")
			if mode != "fresh" {
				if err := os.MkdirAll(filepath.Dir(a), 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(keep, []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
				if mode != "merge" {
					for _, path := range []string{a, b} {
						if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			prompts := 0
			dest.Confirm = func(c ArchiveConflict) (bool, error) {
				prompts++
				expected := 2
				if mode == "partial" {
					expected = 1
				}
				if mode == "merge" {
					expected = 0
				}
				if c.Files != expected || c.Destination != target || (expected > 0 && c.FirstPath != a) {
					t.Fatalf("unexpected conflict %+v", c)
				}
				if mode == "changed" {
					if err := os.WriteFile(b, []byte("changed while waiting"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				return mode != "cancel", nil
			}
			result, err := ExtractArchiveTo(t.Context(), source, dest, selection, "")
			if (mode == "fresh" && prompts != 0) || (mode != "fresh" && prompts != 1) {
				t.Fatalf("prompt count %d", prompts)
			}
			if mode != "fresh" {
				assertArchiveFile(t, keep, "keep")
			}
			if mode == "cancel" || mode == "changed" {
				if err == nil || (mode == "cancel" && err != ErrArchiveDeclined) {
					t.Fatalf("error: %v", err)
				}
				assertArchiveFile(t, a, "original")
				if mode == "changed" {
					assertArchiveFile(t, b, "changed while waiting")
				} else {
					assertArchiveFile(t, b, "original")
				}
			} else {
				if err != nil || result.Destination != target {
					t.Fatalf("%+v, %v", result, err)
				}
				assertArchiveFile(t, a, "new A")
				if mode == "partial" {
					assertArchiveFile(t, b, "original")
				} else {
					assertArchiveFile(t, b, "new B")
				}
			}
			added := filepath.Join(target, "new")
			if mode == "partial" || mode == "cancel" || mode == "changed" {
				if _, err := os.Stat(added); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("unexpected new item: %v", err)
				}
			} else {
				assertArchiveFile(t, added, "added")
			}
			for _, dir := range []string{target, parent} {
				if matches, err := filepath.Glob(filepath.Join(dir, ".xfolder-*")); err != nil || len(matches) != 0 {
					t.Fatalf("temporary files left: %v %v", matches, err)
				}
			}
		})
	}
}

func TestArchiveOverwritePreservesSourceAndLinks(t *testing.T) {
	for _, name := range []string{"sample.zip", "linked/file", "folder"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			source := archiveFixture(t, dir, map[string]string{name: "archive data"})
			outside := t.TempDir()
			if name == "linked/file" {
				if runtime.GOOS == "windows" {
					t.Skip("symlinks require developer mode")
				}
				if err := os.Symlink(outside, filepath.Join(dir, "linked")); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Mkdir(filepath.Join(dir, "folder"), 0700); err != nil {
				t.Fatal(err)
			}
			dest := ArchiveDestination{Confirm: func(ArchiveConflict) (bool, error) { t.Fatal("unsafe prompt"); return true, nil }}
			if _, err := ExtractArchiveTo(t.Context(), source, dest, nil, ""); err == nil {
				t.Fatal("expected conflict")
			}
			if _, err := ListZIP(source); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(outside, "file")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("followed destination symlink")
			}
			if info, err := os.Stat(filepath.Join(dir, "folder")); err != nil || !info.IsDir() {
				t.Fatal("replaced folder")
			}
		})
	}
}
