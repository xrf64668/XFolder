package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoredItemIconSurvivesRenameAndRejectsInvalidReplacement(t *testing.T) {
	folder := t.TempDir()
	item := filepath.Join(folder, "item")
	if err := os.WriteFile(item, nil, 0600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(item)
	if err != nil {
		t.Fatal(err)
	}
	name := itemIconName(item, info)
	if name == "" {
		t.Skip("filesystem does not expose stable item identities")
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewNRGBA(image.Rect(0, 0, 400, 200))); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(folder, "source.png")
	if err := os.WriteFile(source, encoded.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := saveItemIcon(root, name, source); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(folder, "renamed")
	if err := os.Rename(item, moved); err != nil {
		t.Fatal(err)
	}
	info, err = os.Lstat(moved)
	if err != nil {
		t.Fatal(err)
	}
	if got := itemIconName(moved, info); got != name {
		t.Fatalf("rename changed the item identity to %q", got)
	}
	first := storedItemIcon(root, name)
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(first, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width != 128 || config.Height != 64 {
		t.Fatalf("icon dimensions: %+v, %v", config, err)
	}
	if err := saveItemIcon(root, name, moved); err == nil {
		t.Fatal("invalid icon replaced an existing custom icon")
	}
	if got := storedItemIcon(root, name); got != first {
		t.Fatal("invalid replacement changed the stored icon")
	}
	if err := saveItemIcon(root, name, ""); err != nil || storedItemIcon(root, name) != "" {
		t.Fatalf("reset: %v", err)
	}
}
