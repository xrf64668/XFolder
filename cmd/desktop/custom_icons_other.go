//go:build !darwin

package main

import "errors"

func setNativeItemIcon(string, string) error {
	return errors.New("system item icons are available on macOS")
}

func nativeItemIcon(string) string { return "" }
