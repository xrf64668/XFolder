//go:build !darwin

package main

import "errors"

func quickLook(string) error { return errors.New("Quick Look is available on macOS") }

func nativePreviewThumbnail(string, int) string { return "" }

func nativePreviewPDFPage(string, int) (string, int) { return "", 0 }

func nativeExtractPreviewText(string, string, float64) extractedPreviewText {
	return extractedPreviewText{}
}
