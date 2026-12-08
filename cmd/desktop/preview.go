package main

import (
	"encoding/base64"
	"io"
	"net/http"
	"os"

	"xfolder/internal/browser"
)

func (b *Browser) PreviewImage(pane int, revision uint64, row int) (string, error) {
	path, info, err := b.workspace.SelectedPath(pane, revision, row)
	if err != nil {
		return "", err
	}
	return previewImageAt(path, info)
}

func previewImageAt(path string, info os.FileInfo) (string, error) {
	const limit = 4 << 20
	if !info.Mode().IsRegular() || info.Size() > limit {
		return "", nil
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(opened, info) {
		return "", nil
	}
	var sample [512]byte
	n, err := io.ReadFull(file, sample[:])
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return "", err
	}
	kind := http.DetectContentType(sample[:n])
	switch kind {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
	default:
		return "", nil
	}
	rest, err := io.ReadAll(io.LimitReader(file, limit-int64(n)+1))
	if err != nil {
		return "", err
	}
	if n+len(rest) > limit {
		return "", nil
	}
	data := append(sample[:n:n], rest...)
	return "data:" + kind + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

func (b *Browser) OpenSelected(pane int, revision uint64, row int) error {
	path, _, err := b.workspace.SelectedPath(pane, revision, row)
	if err != nil {
		return err
	}
	return b.openRecentTrackedFile(path)
}

func (b *Browser) RecentItems() (browser.RecentItems, error) {
	return b.workspace.RecentItems()
}

func (b *Browser) OpenRecentFile(path string) error {
	if err := b.workspace.RecentFile(path); err != nil {
		return err
	}
	return b.openRecentTrackedFile(path)
}

func (b *Browser) openRecentTrackedFile(path string) error {
	if err := openFile(path); err != nil {
		return err
	}
	return b.workspace.RecordOpenedFile(path)
}

func (b *Browser) QuickLook(pane int, revision uint64, row int) error {
	path, _, err := b.workspace.SelectedPath(pane, revision, row)
	if err != nil {
		return err
	}
	return quickLook(path)
}
