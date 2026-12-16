package main

import (
	"errors"
	"os"
	"os/exec"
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
			preserve, err := publishMacUpdate(bundle, candidate, func() error {
				calls++
				if _, err := os.Lstat(candidate); !os.IsNotExist(err) {
					t.Fatal("rollback copy is still discoverable as a second .app")
				}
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

func TestMacUpdateHelperOutsideBundle(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("XFOLDER_TEST_UPDATE_CHILD") == "1" {
		if filepath.Base(executable) != "xfolder-update" {
			t.Fatalf("unexpected helper executable %q", executable)
		}
		return
	}
	root := t.TempDir()
	stage := filepath.Join(root, ".xfolder-update-test")
	bundle := filepath.Join(root, "XFolder.app")
	installed := filepath.Join(bundle, macUpdateExecutable)
	for _, dir := range []string{stage, filepath.Dir(installed)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(executable, installed); err != nil {
		t.Fatal(err)
	}
	helper := macUpdateHelperPath(bundle, stage)
	if filepath.Dir(helper) != stage {
		t.Fatalf("expected helper in staging, got %s", helper)
	}
	original, err := os.Stat(installed)
	if err != nil {
		t.Fatal(err)
	}
	linked, err := os.Lstat(helper)
	if err != nil || !os.SameFile(original, linked) {
		t.Fatal("updater is not the installed executable")
	}
	cmd := exec.Command(helper, "-test.run=^TestMacUpdateHelperOutsideBundle$")
	cmd.Env = append(os.Environ(), "XFOLDER_TEST_UPDATE_CHILD=1")
	if log, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("helper failed: %s: %v", log, err)
	}
	// Never execute an existing file at the helper path when linking fails.
	if got := macUpdateHelperPath(bundle, stage); got != installed {
		t.Fatalf("unexpected fallback %s", got)
	}
}
