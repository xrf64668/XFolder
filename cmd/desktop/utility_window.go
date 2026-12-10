package main

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

const utilityFocusEnv = "XFOLDER_UTILITY_WINDOW_FOCUS"

func startDesktopWindow(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func (b *Browser) startUtilityWindow(key string, cmd *exec.Cmd) (bool, error) {
	if runtime.GOOS != "darwin" {
		err := startDesktopWindow(cmd)
		return err == nil, err
	}

	b.utilityMu.Lock()
	defer b.utilityMu.Unlock()
	if existing := b.utilityWindows[key]; existing != nil {
		_ = existing.SetWriteDeadline(time.Now().Add(200 * time.Millisecond))
		_, err := existing.Write([]byte{1})
		if err == nil || os.IsTimeout(err) {
			return false, nil
		}
	}

	requests, show, err := os.Pipe()
	if err != nil {
		return false, err
	}
	defer requests.Close()
	cmd.ExtraFiles = append(cmd.ExtraFiles, requests)
	cmd.Env = append(cmd.Environ(), utilityFocusEnv+"=1")
	if err := cmd.Start(); err != nil {
		show.Close()
		return false, err
	}
	if b.utilityWindows == nil {
		b.utilityWindows = make(map[string]*os.File)
	}
	b.utilityWindows[key] = show
	go func() {
		_ = cmd.Wait()
		b.utilityMu.Lock()
		defer b.utilityMu.Unlock()
		if b.utilityWindows[key] == show {
			delete(b.utilityWindows, key)
		}
		show.Close()
	}()
	return true, nil
}

func inheritedUtilityFocus(spotlight bool) *os.File {
	if runtime.GOOS != "darwin" || os.Getenv(utilityFocusEnv) != "1" {
		return nil
	}
	// Spotlight uses descriptors 3 and 4 for its workspace connection.
	var file *os.File
	if spotlight {
		syscall.CloseOnExec(5)
		file = os.NewFile(5, "Spotlight window requests")
	} else {
		syscall.CloseOnExec(3)
		file = os.NewFile(3, "shelf window requests")
	}
	info, err := file.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		file.Close()
		return nil
	}
	return file
}

func listenUtilityFocus(ctx context.Context, requests *os.File) {
	var batch [32]byte
	for {
		if _, err := requests.Read(batch[:]); err != nil {
			return
		}
		wailsruntime.Show(ctx)
		wailsruntime.WindowUnminimise(ctx)
		wailsruntime.WindowShow(ctx)
	}
}
