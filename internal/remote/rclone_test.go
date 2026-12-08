package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"xfolder/internal/fileops"
)

func TestRcloneLocalFixtureWhenAvailable(t *testing.T) {
	program := os.Getenv("XFOLDER_TEST_RCLONE")
	if program == "" {
		t.Skip("set XFOLDER_TEST_RCLONE to test the optional rclone executable")
	}
	store, target := t.TempDir(), t.TempDir()
	config := filepath.Join(target, "rclone.conf")
	if err := os.WriteFile(config, []byte("[test-remote]\ntype = alias\nremote = "+store+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store, "sample.txt"), []byte("provider bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	session, err := ConnectFiles(context.Background(), Profile{Name: "test", Protocol: "rclone", Host: "test-remote", Program: program, KeyFile: config}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	items, err := session.List(context.Background(), "/")
	if err != nil || len(items.Items) != 1 || items.Items[0].Name != "sample.txt" || !items.Writable || !items.UniqueUpload || items.Shareable {
		t.Fatalf("list: %+v %v", items, err)
	}
	if prefix, err := session.ReadPrefix(context.Background(), "/sample.txt", 8); err != nil || string(prefix) != "provider" {
		t.Fatalf("preview prefix: %q %v", prefix, err)
	}
	if _, err := session.ReadPrefix(context.Background(), "/", 8); err == nil {
		t.Fatal("opened a directory as a text file")
	}
	output, err := session.Download(context.Background(), "/sample.txt", target)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := session.Download(context.Background(), "/sample.txt", target); !errors.Is(err, os.ErrExist) {
		t.Fatalf("same-name conflict: %v", err)
	}
	if data, err := os.ReadFile(output.Destination); err != nil || string(data) != "provider bytes" {
		t.Fatalf("downloaded bytes: %q %v", data, err)
	}
	info, err := os.Stat(output.Destination)
	if err != nil {
		t.Fatal(err)
	}
	published, err := UploadFile(context.Background(), session, fileops.LocalItem{Path: output.Destination, Info: info}, "/sample.txt")
	if err != nil || published == "/sample.txt" {
		t.Fatalf("unique upload: %q, %v", published, err)
	}
	if data, err := os.ReadFile(filepath.Join(store, filepath.Base(published))); err != nil || string(data) != "provider bytes" {
		t.Fatalf("uploaded bytes: %q, %v", data, err)
	}
}

func TestRcloneListRetriesUnavailableShareCapabilityAndCachesSuccess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell")
	}
	root := t.TempDir()
	command := filepath.Join(root, "rclone")
	script := `#!/bin/sh
case "$7:$8" in
  lsjson:--max-depth) printf '[]\n' ;;
  backend:features) cat "$2" ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(command, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(root, "features.json")
	session := &rcloneSession{program: command, config: config, alias: "drive"}
	for i, step := range []struct {
		response  string
		shareable bool
	}{
		{"", false},
		{`{"Features":{"PublicLink":true}}`, true},
		{"", true},
	} {
		if step.response != "" {
			if err := os.WriteFile(config, []byte(step.response), 0600); err != nil {
				t.Fatal(err)
			}
		} else if err := os.Remove(config); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		list, err := session.List(context.Background(), "/")
		if err != nil || list.Shareable != step.shareable || !list.Writable {
			t.Fatalf("step %d: list = %+v, %v", i, list, err)
		}
	}
}

func TestRcloneUploadNeverAddressesTheOriginalName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell")
	}
	root := t.TempDir()
	command := filepath.Join(root, "rclone")
	script := `#!/bin/sh
root=$(dirname "$2")
case "$7" in
  rcat) cat > "$root/${11#drive:}" ;;
  lsjson) count=$(wc -c < "$root/${11#drive:}") || exit 1
          printf '{"Name":"fixture","Size":%d,"IsDir":false}\n' "$count" ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(command, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	local, original := filepath.Join(root, "local"), filepath.Join(root, "report.txt")
	for name, data := range map[string]string{local: "new bytes", original: "untouched"} {
		if err := os.WriteFile(name, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(local)
	if err != nil {
		t.Fatal(err)
	}
	session := &rcloneSession{program: command, config: filepath.Join(root, "rclone.conf"), alias: "drive"}
	name, err := UploadFile(context.Background(), session, fileops.LocalItem{Path: local, Info: info}, "/report.txt")
	if err != nil || !strings.HasPrefix(name, "/report-") || !strings.HasSuffix(name, ".txt") {
		t.Fatalf("published %q, %v", name, err)
	}
	for filename, expected := range map[string]string{original: "untouched", filepath.Join(root, filepath.Base(name)): "new bytes"} {
		if got, err := os.ReadFile(filename); err != nil || string(got) != expected {
			t.Fatalf("read %s: %q, %v", filename, got, err)
		}
	}
}

func TestPublicLinkUsesLastHTTPSOutputLine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture uses a POSIX shell")
	}
	root := t.TempDir()
	command := filepath.Join(root, "rclone")
	script := `#!/bin/sh
case "$8:$9" in
  --:drive:report.txt) printf 'provider message\nhttps://files.example/report?token=fixture\n' ;;
  --:drive:wrong.txt) printf 'http://files.example/report\n' ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(command, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	session := &rcloneSession{program: command, config: filepath.Join(root, "rclone.conf"), alias: "drive"}
	if link, err := PublicLink(context.Background(), session, "/report.txt"); err != nil || link != "https://files.example/report?token=fixture" {
		t.Fatalf("valid link = %q, %v", link, err)
	}
	for _, name := range []string{"/wrong.txt", "/missing.txt"} {
		if link, err := PublicLink(context.Background(), session, name); err == nil || link != "" {
			t.Fatalf("invalid link for %s = %q, %v", name, link, err)
		}
	}
}
