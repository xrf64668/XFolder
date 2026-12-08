package main

import (
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (b *Browser) UpdateFinderActivity(enabled bool, pane int, revision uint64) error {
	if runtime.GOOS != "darwin" || b.secondary {
		return nil
	}
	var folder string
	if enabled {
		var err error
		folder, err = b.workspace.PanePath(pane, revision)
		if err != nil {
			return err
		}
	}
	return b.updateFinderActivity(enabled, folder)
}

func (b *Browser) updateFinderActivity(enabled bool, folder string) error {
	if runtime.GOOS != "darwin" || b.secondary {
		return nil
	}
	b.settingsMu.Lock()
	defer b.settingsMu.Unlock()
	holder := filepath.Join(b.workspace.StateDirectory(), "Finder Activity")
	if enabled {
		if err := os.MkdirAll(holder, 0700); err != nil {
			return err
		}
	}
	info, err := os.Lstat(holder)
	if !enabled && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("the Finder activity directory is not a regular directory")
	}
	root, err := os.OpenRoot(holder)
	if err != nil {
		return err
	}
	defer root.Close()
	const name = "当前文件夹"
	if info, err := root.Lstat(name); err == nil {
		if info.Mode()&os.ModeSymlink == 0 {
			return errors.New("the Finder activity link position is occupied")
		}
		if !enabled {
			return root.Remove(name)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !enabled {
		return nil
	}
	if !filepath.IsAbs(folder) || folder == holder || filepath.Dir(folder) == holder {
		return nil
	}
	if prior, err := root.Readlink(name); err == nil && prior == folder {
		return nil
	}
	staged := ".current-" + rand.Text()
	if err := root.Symlink(folder, staged); err != nil {
		return err
	}
	defer root.Remove(staged)
	return root.Rename(staged, name)
}

func (b *Browser) RevealFinderActivity() error {
	if err := b.updateFinderActivity(true, b.workspace.ActiveDirectory()); err != nil {
		return err
	}
	if runtime.GOOS != "darwin" {
		return errors.New("the activity folder requires Finder")
	}
	return openFile(filepath.Join(b.workspace.StateDirectory(), "Finder Activity"))
}

func (b *Browser) JumpMacFilePanel() error {
	if runtime.GOOS != "darwin" {
		return errors.New("file panel navigation requires macOS")
	}
	if !b.panelJumpMu.TryLock() {
		return nil
	}
	defer b.panelJumpMu.Unlock()
	folder := b.workspace.ActiveDirectory()
	if !filepath.IsAbs(folder) || strings.IndexFunc(folder, unicode.IsControl) >= 0 {
		return errors.New("the active folder is unavailable")
	}
	return jumpSystemFilePanel(folder)
}

func (b *Browser) UpdateMacDesktop(enabled bool, folder string, icons, clickToShow bool) error {
	if runtime.GOOS != "darwin" || b.secondary {
		return nil
	}
	if !enabled {
		configureDesktopLayer(false, "", false, false)
		return nil
	}
	if folder == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		folder = filepath.Join(home, "Desktop")
	}
	info, err := os.Stat(folder)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(folder) || !info.IsDir() {
		return errors.New("the desktop layer requires an absolute directory")
	}
	configureDesktopLayer(true, folder, icons, clickToShow)
	return nil
}

func (b *Browser) UpdateTouchBar(enabled bool) { configureTouchBar(enabled, false) }
func (b *Browser) CustomizeTouchBar()          { configureTouchBar(true, true) }

func desktopDirectoryActivated(path string) {
	app := activeDesktop.Load()
	if app != nil {
		wailsruntime.EventsEmit(app.ctx, "xfolder:desktop-directory", path)
	}
}

func (b *Browser) UpdateMacDesktopWorkspaces(names []string) {
	if runtime.GOOS == "darwin" && !b.secondary {
		setDesktopWorkspaces(names)
	}
}

func desktopWorkspaceActivated(name string) {
	app := activeDesktop.Load()
	if app != nil {
		wailsruntime.EventsEmit(app.ctx, "xfolder:desktop-workspace", name)
	}
}

type desktopMenuItem struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

func (b *Browser) UpdateMacDesktopMenu(items []desktopMenuItem) {
	if runtime.GOOS == "darwin" && !b.secondary && len(items) <= 64 {
		setDesktopMenu(items)
	}
}

func desktopMenuActivated(id, folder string) {
	if app := activeDesktop.Load(); app != nil {
		wailsruntime.EventsEmit(app.ctx, "xfolder:desktop-command", id, folder)
	}
}

func (b *Browser) ToggleMacDesktop() {
	if !b.secondary {
		toggleDesktopApps()
	}
}
