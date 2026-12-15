package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMacUpdateKeepsDockDirectory(t *testing.T) {
	for _, fail := range []bool{false, true} {
		name := "success"
		if fail {
			name = "rollback"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			bundle := filepath.Join(root, "XFolder.app")
			candidate := filepath.Join(root, ".xfolder-update-test", "XFolder.app")
			for path, version := range map[string]string{bundle: "old", candidate: "new"} {
				if err := os.MkdirAll(filepath.Join(path, "Contents", version), 0700); err != nil {
					t.Fatal(err)
				}
			}
			original, err := os.Stat(bundle)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			launchError := errors.New("launch failed")
			preserve, err := swapMacContents(bundle, candidate, func() error {
				calls++
				now, err := os.Stat(bundle)
				if err != nil || !os.SameFile(original, now) {
					t.Fatal("replaced the directory bookmarked by the Dock")
				}
				want := "new"
				if calls == 2 {
					want = "old"
				}
				if _, err := os.Stat(filepath.Join(bundle, "Contents", want)); err != nil {
					t.Fatal(err)
				}
				if fail && calls == 1 {
					return launchError
				}
				return nil
			})
			if preserve || (fail && (!errors.Is(err, launchError) || calls != 2)) || (!fail && (err != nil || calls != 1)) {
				t.Fatalf("preserve=%v calls=%d err=%v", preserve, calls, err)
			}
		})
	}
}

func TestMacUpdateRejectsLinkedContents(t *testing.T) {
	root := t.TempDir()
	current := filepath.Join(root, "installed")
	next := filepath.Join(root, "candidate")
	if err := os.MkdirAll(filepath.Join(current, "Contents"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(next, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, filepath.Join(next, "Contents")); err != nil {
		t.Fatal(err)
	}
	if _, err := swapMacContents(current, next, func() error {
		t.Fatal("unexpected launch")
		return nil
	}); err == nil {
		t.Fatal("accepted symlink")
	}
}
