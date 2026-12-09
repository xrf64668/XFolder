//go:build !darwin

package main

import "errors"

func quickLook(string) error { return errors.New("Quick Look is available on macOS") }

func nativePreviewThumbnail(string) string { return "" }
