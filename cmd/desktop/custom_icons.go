package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"xfolder/internal/fileops"
)

const maxIconSource = 16 << 20
const maxIconBytes = 128 << 10

func (b *Browser) SetItemIcon(pane int, revision uint64, row int, source string) error {
	path, info, err := b.workspace.SelectedPath(pane, revision, row)
	if err != nil {
		return err
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return errors.New("select a regular file or directory")
	}
	if source != "" {
		if !filepath.IsAbs(source) {
			return errors.New("choose an absolute image path")
		}
		in, err := os.Stat(source)
		if err != nil {
			return err
		}
		if !in.Mode().IsRegular() || in.Size() > maxIconSource {
			return errors.New("choose a regular image below 16 MiB")
		}
	}
	if runtime.GOOS == "darwin" {
		return setNativeItemIcon(path, source)
	}
	name := itemIconName(path, info)
	if name == "" {
		return errors.New("this filesystem does not expose a stable identity for the selected item")
	}
	directory, err := b.workspace.ItemIconDirectory(source != "")
	if source == "" && errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer root.Close()
	return saveItemIcon(root, name, source)
}

func (b *Browser) ItemIcons(pane int, revision uint64, rows []int) (map[int]string, error) {
	if len(rows) > 100 {
		return nil, errors.New("request no more than 100 item icons")
	}
	result := make(map[int]string)
	var root *os.Root
	if runtime.GOOS != "darwin" {
		directory, err := b.workspace.ItemIconDirectory(false)
		if errors.Is(err, os.ErrNotExist) {
			return result, nil
		}
		if err != nil {
			return nil, err
		}
		root, err = os.OpenRoot(directory)
		if err != nil {
			return nil, err
		}
		defer root.Close()
	}
	for _, row := range rows {
		path, info, err := b.workspace.SelectedPath(pane, revision, row)
		if err != nil {
			continue
		}
		if info.IsDir() || info.Mode().IsRegular() {
			var icon string
			if root != nil {
				icon = storedItemIcon(root, itemIconName(path, info))
			} else {
				icon = nativeItemIcon(path)
			}
			if icon != "" {
				result[row] = icon
			}
		}
	}
	return result, nil
}

func itemIconName(path string, info os.FileInfo) string {
	identity := fileops.StableFileIdentity(path, info)
	if identity == "" {
		return ""
	}
	hash := sha256.Sum256([]byte(identity))
	return hex.EncodeToString(hash[:]) + ".png"
}

func saveItemIcon(root *os.Root, name, source string) error {
	if source == "" {
		if err := root.Remove(name); !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > maxIconSource {
		return errors.New("choose a regular image below 16 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(input, maxIconSource+1))
	if err != nil {
		return err
	}
	if len(data) > maxIconSource {
		return errors.New("choose a regular image below 16 MiB")
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > 4096 || config.Height > 4096 {
		return errors.New("choose a PNG, JPEG or GIF up to 4096 pixels on each side")
	}
	picture, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return err
	}
	bounds := picture.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width != config.Width || height != config.Height {
		return errors.New("image dimensions do not match its header")
	}
	if longest := max(width, height); longest > 128 {
		width, height = max(1, width*128/longest), max(1, height*128/longest)
	}
	icon := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			icon.Set(x, y, picture.At(bounds.Min.X+x*bounds.Dx()/width, bounds.Min.Y+y*bounds.Dy()/height))
		}
	}
	var id [16]byte
	rand.Read(id[:])
	stagedName := ".icon-" + hex.EncodeToString(id[:])
	output, err := root.OpenFile(stagedName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(stagedName)
	if err := errors.Join(png.Encode(output, icon), output.Close()); err != nil {
		return err
	}
	return root.Rename(stagedName, name)
}

func storedItemIcon(root *os.Root, name string) string {
	if name == "" {
		return ""
	}
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxIconBytes {
		return ""
	}
	input, err := root.Open(name)
	if err != nil {
		return ""
	}
	defer input.Close()
	data, err := io.ReadAll(io.LimitReader(input, maxIconBytes+1))
	if err != nil || len(data) > maxIconBytes {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
}
