package main

import (
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestClipboardTextPaths(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "two words #.txt")
	fileURL := filepath.ToSlash(file)
	if runtime.GOOS == "windows" {
		fileURL = "/" + fileURL
	}
	uri := (&url.URL{Scheme: "file", Host: "localhost", Path: fileURL}).String()
	plain := filepath.Join(root, "literal filename ")
	if got := clipboardTextPaths(uri + "\r\n" + plain + "\r\n"); !slices.Equal(got, []string{file, plain}) {
		t.Fatalf("clipboard paths = %#v", got)
	}
	for _, invalid := range []string{"file://other-host/somewhere", "https://example.test/report.txt", "relative.txt", strings.Replace(uri, "localhost", "other-host", 1), uri + "?query=1", plain + "\nrelative.txt"} {
		if got := clipboardTextPaths(invalid); len(got) != 0 {
			t.Errorf("accepted %q: %#v", invalid, got)
		}
	}
}
