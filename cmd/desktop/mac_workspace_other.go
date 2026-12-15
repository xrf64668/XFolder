//go:build !darwin

package main

import (
	"context"
	"errors"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"xfolder/internal/browser"
)

func prepareDesktopStartup(_ string, size browser.WindowSize) (int, int) {
	if size.Width == 0 {
		return 1160, 720
	}
	return size.Width, size.Height
}

func closingWindowSize(ctx context.Context) browser.WindowSize {
	if !wailsruntime.WindowIsNormal(ctx) {
		return browser.WindowSize{}
	}
	width, height := wailsruntime.WindowGetSize(ctx)
	return browser.WindowSize{Width: width, Height: height}
}

func jumpSystemFilePanel(string) error { return errors.New("file panel navigation requires macOS") }

func configureDesktopLayer(bool, string, bool, bool) {}
func configureTouchBar(bool, bool)                   {}
func finderFavorites() []finderLocation              { return nil }
func finderTags() []string                           { return nil }
func setDesktopWorkspaces([]string)                  {}

func setDesktopMenu([]desktopMenuItem) {}

func toggleDesktopApps() {}
