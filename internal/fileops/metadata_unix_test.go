//go:build darwin || linux

package fileops

import (
	"context"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

func TestCopyPreservesUserAttribute(t *testing.T) {
	source, target := t.TempDir(), t.TempDir()
	writeFile(t, source, "note.txt", "text")
	name := "user.xfolder-test"
	path := filepath.Join(source, "note.txt")
	if err := unix.Setxattr(path, name, []byte("saved detail"), 0); err != nil {
		t.Skipf("test filesystem does not allow user attributes: %v", err)
	}
	result, err := Run(context.Background(), Request{Action: Copy, SourceDir: source, TargetDir: target, Name: "note.txt"})
	if err != nil {
		t.Fatal(err)
	}
	var data [64]byte
	count, err := unix.Getxattr(result.Destination, name, data[:])
	if err != nil || string(data[:max(0, count)]) != "saved detail" {
		t.Fatalf("copied attribute: %q %v", data, err)
	}
}
