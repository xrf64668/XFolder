//go:build !darwin

package main

import "errors"

func shareItemPaths([]string) error { return errors.New("the system share menu is available on macOS") }
