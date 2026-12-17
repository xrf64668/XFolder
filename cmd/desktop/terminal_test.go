//go:build darwin || linux || windows

package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"xfolder/internal/browser"
)

func terminalFixture(t *testing.T) (*Browser, browser.Snapshot) {
	t.Helper()
	if runtime.GOOS == "linux" {
		t.Setenv("SHELL", "/bin/bash")
	} else if runtime.GOOS == "darwin" {
		t.Setenv("SHELL", "/bin/sh")
	}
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

// ConPTY emits VT sequences for cursor placement and PowerShell syntax colors.
var terminalEscape = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07]*\x07)`)

func readUntil(t *testing.T, b *Browser, id int, want string) {
	t.Helper()
	limit := time.After(15 * time.Second)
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
			if output.Len() > 256*1024 {
				t.Fatalf("too much output waiting for %q", want)
			}
			if want != "" && strings.Contains(terminalEscape.ReplaceAllString(output.String(), ""), want) {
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
	t.Logf("native %s/%s, shell %s, cwd %q", runtime.GOOS, runtime.GOARCH, info.Shell, info.Path)
	windows := runtime.GOOS == "windows"
	expect := func(want string) {
		t.Helper()
		readUntil(t, b, info.ID, want)
		t.Logf("observed %q", want)
	}
	if windows {
		// PowerShell expands short Windows paths. Verify the working
		// directory by reading a relative file, not by comparing spellings.
		if err := os.WriteFile(filepath.Join(info.Path, "probe.txt"), []byte("cwd-confirmed"), 0600); err != nil {
			t.Fatal(err)
		}
		write("Get-Content -LiteralPath .\\probe.txt\r")
		expect("cwd-confirmed")
		write("Write-Output ('redirected=' + [Console]::IsInputRedirected)\r")
		expect("redirected=False")
		write("Write-Output ('size=' + [Console]::WindowWidth + 'x' + [Console]::WindowHeight)\r")
		expect("size=80x24")
	} else {
		write("test -t 0 && pwd && stty size\r")
		expect(filepath.Base(info.Path) + "\r\n24 80")
	}
	if err := b.ResizeTerminal(info.ID, 113, 31); err != nil {
		t.Fatal(err)
	}
	if windows {
		write("Write-Output ('size=' + [Console]::WindowWidth + 'x' + [Console]::WindowHeight)\r")
		expect("size=113x31")
		write("$value = Read-Host ('answer' + 'Here')\r")
		expect("answerHere:")
		write("checkinput\r")
		write("Write-Output ('read=' + $value)\r")
		expect("read=checkinput")
		write("Write-Output ('sleep' + 'ing'); Start-Sleep -Seconds 60\r")
		expect("sleeping")
		write("\x03")
		expect("PS ")
		write("Write-Output ('ok-' + '你好')\r")
		expect("ok-你好")
		write("exit\r")
	} else {
		write("PS1=ready; stty size\r")
		expect("31 113")
		write("printf 'cat-%s\\n' ready; cat\r")
		expect("cat-ready")
		write("checkinput\r")
		expect("checkinput\r\ncheckinput")
		write("\x03")
		expect("ready")
		write("printf 'ok-%s\\n' 你好; exit\r")
		expect("ok-你好")
	}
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
		command := "yes data\r"
		if runtime.GOOS == "windows" {
			command = "while ($true) { Write-Output 'data' }\r"
		}
		if err := b.WriteTerminal(info.ID, command); err != nil {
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

func TestTerminalCloseOneSession(t *testing.T) {
	b, view := terminalFixture(t)
	start := func() int {
		t.Helper()
		info, err := b.StartTerminal(0, view.Revision, -1, "", 100, 22)
		if err != nil {
			t.Fatal(err)
		}
		return info.ID
	}
	first, second := start(), start()
	b.CloseTerminal(first)
	if b.ReadTerminal(first) != "" || b.WriteTerminal(first, "closed") == nil {
		t.Fatal("closed terminal still available")
	}
	// Split the marker so the command echo cannot satisfy the check.
	command := "printf 'still-%s\\n' running\r"
	if runtime.GOOS == "windows" {
		command = "Write-Output ('still-' + 'running')\r"
	}
	if err := b.WriteTerminal(second, command); err != nil {
		t.Fatal(err)
	}
	readUntil(t, b, second, "still-running")
	b.CloseTerminal(second)
}
