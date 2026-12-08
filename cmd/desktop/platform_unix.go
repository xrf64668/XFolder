//go:build darwin || linux

package main

import (
	"os/exec"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/unix"
)

func availableBytes(path string) (uint64, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, err
	}
	return uint64(stat.Bavail) * uint64(stat.Bsize), nil
}

func micaAvailable() bool { return false }

func personalLocations(home string) []desktopLocation {
	return []desktopLocation{
		{Name: "主目录", Path: home},
		{Name: "桌面", Path: filepath.Join(home, "Desktop")},
		{Name: "文稿", Path: filepath.Join(home, "Documents")},
		{Name: "下载", Path: filepath.Join(home, "Downloads")},
	}
}

func openFile(path string) error {
	command := "xdg-open"
	if runtime.GOOS == "darwin" {
		command = "/usr/bin/open"
	}
	return exec.Command(command, path).Run()
}

func mountMappedShare(path string) error { return openFile(path) }
