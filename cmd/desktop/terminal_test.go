//go:build darwin || linux

package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xfolder/internal/browser"
)

func terminalFixture(t *testing.T) (*Browser, browser.Snapshot) {
	t.Helper()
	t.Setenv("SHELL", "/bin/sh")
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "中文 $HOME ' ;"), 0700); err != nil {
		t.Fatal(err)
	}
	w, err := browser.NewWorkspace([2]string{dir, dir})
	if err != nil {
		t.Fatal(err)
	}
	b := &Browser{workspace: w}
	t.Cleanup(b.terminals.shutdown)
	snapshot, err := w.Navigate(0, browser.View, "")
	if err != nil {
		t.Fatal(err)
	}
	return b, snapshot
}

func readUntil(t *testing.T, b *Browser, id int, want string) {
	t.Helper()
	limit := time.After(8 * time.Second)
	var output strings.Builder
	for {
		received := make(chan string, 1)
		go func() { received <- b.ReadTerminal(id) }()
		select {
		case <-limit:
			t.Fatalf("timeout waiting for %q in %q", want, output.String())
		case data := <-received:
			if data == "" {
				if want == "" {
					return
				}
				t.Fatalf("early exit waiting for %q in %q", want, output.String())
			}
			chunk, err := base64.StdEncoding.DecodeString(data)
			if err != nil {
				t.Fatal(err)
			}
			output.Write(chunk)
			if want != "" && strings.Contains(output.String(), want) {
				return
			}
		}
	}
}

func TestTerminalInteractive(t *testing.T) {
	b, view := terminalFixture(t)
	if _, err := b.StartTerminal(0, view.Revision+1, -1, "", 80, 24); err == nil {
		t.Fatal("accepted stale pane")
	}
	info, err := b.StartTerminal(0, view.Revision, 0, "", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if info.Path != filepath.Join(view.Path, view.Entries[0].Name) {
		t.Fatal(info.Path)
	}
	write := func(data string) {
		if err := b.WriteTerminal(info.ID, data); err != nil {
			t.Fatal(err)
		}
	}
	write("test -t 0 && pwd && stty size\r")
	readUntil(t, b, info.ID, filepath.Base(info.Path)+"\r\n24 80")
	if err := b.ResizeTerminal(info.ID, 113, 31); err != nil {
		t.Fatal(err)
	}
	write("PS1=ready; stty size\r")
	readUntil(t, b, info.ID, "31 113")
	write("cat\r")
	write("checkinput\r")
	readUntil(t, b, info.ID, "checkinput\r\ncheckinput")
	write("\x03")
	readUntil(t, b, info.ID, "ready")
	write("printf 'ok-%s\\n' 你好; exit\r")
	readUntil(t, b, info.ID, "ok-你好")
	readUntil(t, b, info.ID, "")
	b.CloseTerminal(info.ID)
}

func TestTerminalShutdown(t *testing.T) {
	b, view := terminalFixture(t)
	for i := 0; i < 2; i++ {
		info, err := b.StartTerminal(0, view.Revision, -1, "", 100, 22)
		if err != nil || info.Path != view.Path {
			t.Fatalf("%+v %v", info, err)
		}
		if err := b.WriteTerminal(info.ID, "yes data\r"); err != nil {
			t.Fatal(err)
		}
		readUntil(t, b, info.ID, "data\r\ndata")
		if i == 0 {
			b.CloseTerminal(info.ID)
			b.CloseTerminal(info.ID)
		} else {
			b.terminals.shutdown()
		}
		if b.ReadTerminal(info.ID) != "" || b.WriteTerminal(info.ID, "bad") == nil {
			t.Fatal("session still available")
		}
	}
}
