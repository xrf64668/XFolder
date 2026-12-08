package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"xfolder/internal/browser"
)

func (b *Browser) OpenSystemTrash() error {
	switch runtime.GOOS {
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		return exec.Command("/usr/bin/open", filepath.Join(home, ".Trash")).Run()
	case "linux":
		return exec.Command("gio", "open", "trash:///").Run()
	case "windows":
		return startProcess("", "explorer.exe", "shell:RecycleBinFolder")
	}
	return errors.New("the system Trash cannot be opened on this platform")
}

func (b *Browser) OpenBookmarkTool(path, action, application string) error {
	if err := b.workspace.BookmarkDirectory(path); err != nil {
		return err
	}
	switch action {
	case "terminal":
		if application != "" && !filepath.IsAbs(application) {
			return errors.New("custom application path must be absolute")
		}
		return startTerminal(path, application)
	case "reveal":
		return revealLocal(path)
	}
	return errors.New("unknown bookmark action")
}

func (b *Browser) OpenTool(pane int, revision uint64, row int, action, application string) error {
	if application != "" && !filepath.IsAbs(application) {
		return errors.New("custom application path must be absolute")
	}
	switch action {
	case "terminal":
		dir, err := b.workspace.DirectoryForItem(pane, revision, row)
		if err != nil {
			return err
		}
		return startTerminal(dir, application)
	case "editor", "reveal":
		path, info, err := b.workspace.SelectedPath(pane, revision, row)
		if err != nil {
			return err
		}
		if action == "reveal" {
			return revealLocal(path)
		}
		if !info.Mode().IsRegular() {
			return errors.New("select a regular file to edit")
		}
		return startEditor(path, application)
	default:
		return errors.New("unknown application action")
	}
}

func startProcess(dir, application string, args ...string) error {
	command := exec.Command(application, args...)
	command.Dir = dir
	if err := command.Start(); err != nil {
		return err
	}
	go func() { _ = command.Wait() }()
	return nil
}

func (b *Browser) QuickLaunches(action, previous string, item browser.QuickLaunch) ([]browser.QuickLaunch, error) {
	return b.workspace.QuickLaunches(action, previous, item)
}

func (b *Browser) RunQuickLaunch(name string, pane int, revision uint64, rows []int) error {
	request, err := b.workspace.PrepareLaunch(name, pane, revision, rows)
	if err != nil {
		return err
	}
	switch request.Item.Type {
	case "service":
		return performFileService(request.Item.Program, request.Args)
	case "app":
		if runtime.GOOS == "darwin" && strings.EqualFold(filepath.Ext(request.Item.Program), ".app") {
			args := []string{"-a", request.Item.Program}
			if len(request.Args) > 0 {
				args = append(append(args, "--args"), request.Args...)
			}
			return exec.Command("/usr/bin/open", args...).Run()
		}
		return startProcess(request.Dir, request.Item.Program, request.Args...)
	case "exec":
		return startProcess(request.Dir, request.Item.Program, request.Args...)
	case "shortcut":
		if runtime.GOOS != "darwin" {
			return errors.New("Shortcuts is available on macOS")
		}
		args := []string{"run", request.Item.Program}
		for _, input := range request.Args {
			if !filepath.IsAbs(input) {
				return errors.New("Shortcuts input arguments must be absolute paths")
			}
			args = append(args, "-i", input)
		}
		return startProcess(request.Dir, "/usr/bin/shortcuts", args...)
	default:
		return errors.New("unknown quick launch type")
	}
}
