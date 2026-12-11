//go:build !darwin

package main

import "errors"

func prepareDesktopStartup(_ string, width, height int) (int, int) { return width, height }

func jumpSystemFilePanel(string) error { return errors.New("file panel navigation requires macOS") }

func configureDesktopLayer(bool, string, bool, bool) {}
func configureTouchBar(bool, bool)                   {}
func finderFavorites() []finderLocation              { return nil }
func finderTags() []string                           { return nil }
func setDesktopWorkspaces([]string)                  {}

func setDesktopMenu([]desktopMenuItem) {}

func toggleDesktopApps() {}
