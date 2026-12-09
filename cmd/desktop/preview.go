package main

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"

	"xfolder/internal/browser"
	"xfolder/internal/fileops"
)

const inlineMediaLimit = 4 << 20
const hexPreviewPage = 4 << 10

type desktopFilePreview struct {
	Kind      string `json:"kind"`
	Content   string `json:"content"`
	Truncated bool   `json:"truncated"`
	Offset    string `json:"offset,omitempty"`
	End       string `json:"end,omitempty"`
	Previous  string `json:"previous,omitempty"`
	Next      string `json:"next,omitempty"`
}

// An empty offset selects the best available preview. An explicit offset requests a hex page.
func (b *Browser) PreviewFile(pane int, revision uint64, row int, offset string) (desktopFilePreview, error) {
	path, info, err := b.workspace.SelectedPath(pane, revision, row)
	if err != nil {
		return desktopFilePreview{}, err
	}
	if !info.Mode().IsRegular() {
		return desktopFilePreview{}, nil
	}
	return previewFileAt(path, info, offset)
}

func previewFileAt(path string, info os.FileInfo, offset string) (desktopFilePreview, error) {
	file, err := openRegular(path, info)
	if err != nil {
		return desktopFilePreview{}, err
	}
	defer file.Close()
	if offset != "" {
		at, err := strconv.ParseInt(strings.TrimSpace(offset), 0, 64)
		if err != nil || at < 0 || (at != 0 && at >= info.Size()) {
			return desktopFilePreview{}, errors.New("偏移超出文件范围，请输入十六进制偏移，例如 0x1000。")
		}
		return hexPreviewAt(file, info.Size(), at)
	}
	sample, err := io.ReadAll(io.LimitReader(file, textPreviewLimit+1))
	if err != nil {
		return desktopFilePreview{}, err
	}
	mime := http.DetectContentType(sample)
	if kind := inlineMediaKind(mime); kind != "" && info.Size() <= inlineMediaLimit {
		data, err := io.ReadAll(io.NewSectionReader(file, 0, inlineMediaLimit+1))
		if err != nil {
			return desktopFilePreview{}, err
		}
		if len(data) <= inlineMediaLimit {
			return desktopFilePreview{Kind: kind, Content: mediaDataURL(mime, data)}, nil
		}
	}
	// Recognized non-text formats such as PDFs sometimes contain only ASCII.
	if strings.HasPrefix(mime, "text/") || mime == "application/octet-stream" {
		if preview := inlineTextPreview(sample, mime); preview.Supported && !strings.ContainsFunc(preview.Text, isBinaryControl) {
			return desktopFilePreview{Kind: "text", Content: preview.Text, Truncated: preview.Truncated}, nil
		}
	}
	if image := nativePreviewThumbnail(path); image != "" {
		current, err := os.Lstat(path)
		if err != nil {
			return desktopFilePreview{}, err
		}
		if !os.SameFile(current, info) || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
			return desktopFilePreview{}, fileops.ErrSourceChanged
		}
		return desktopFilePreview{Kind: "native", Content: image}, nil
	}
	return hexPreviewAt(file, info.Size(), 0)
}

func isBinaryControl(r rune) bool {
	return unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' && r != '\f'
}

func inlineTextPreview(data []byte, mime string) textPreview {
	var order binary.ByteOrder
	switch mime {
	case "text/plain; charset=utf-16be":
		order = binary.BigEndian
	case "text/plain; charset=utf-16le":
		order = binary.LittleEndian
	default:
		return makeTextPreview(data)
	}
	truncated := len(data) > textPreviewLimit
	data = data[2:min(len(data), textPreviewLimit)]
	if len(data)%2 != 0 {
		return textPreview{}
	}
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = order.Uint16(data[i*2:])
	}
	if truncated && len(units) > 0 && units[len(units)-1] >= 0xd800 && units[len(units)-1] <= 0xdbff {
		units = units[:len(units)-1]
	}
	return textPreview{Text: string(utf16.Decode(units)), Truncated: truncated, Supported: true}
}

func inlineMediaKind(mime string) string {
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", "image/x-icon":
		return "image"
	case "audio/mpeg", "audio/aiff", "audio/wave", "application/ogg":
		return "audio"
	case "video/mp4", "video/webm":
		return "video"
	default:
		return ""
	}
}

func mediaDataURL(mime string, data []byte) string {
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}

func hexPreviewAt(file *os.File, size, offset int64) (desktopFilePreview, error) {
	data, err := io.ReadAll(io.NewSectionReader(file, offset, min(int64(hexPreviewPage), size-offset)))
	if err != nil {
		return desktopFilePreview{}, err
	}
	result := desktopFilePreview{Kind: "hex", Offset: fmt.Sprintf("0x%X", offset)}
	var text strings.Builder
	for i := 0; i < len(data); i += 16 {
		line := data[i:min(i+16, len(data))]
		fmt.Fprintf(&text, "%08X  ", offset+int64(i))
		var ascii [16]byte
		for col := range 16 {
			if col == 8 {
				text.WriteByte(' ')
			}
			if col >= len(line) {
				text.WriteString("   ")
				continue
			}
			value := line[col]
			fmt.Fprintf(&text, "%02X ", value)
			if value >= 0x20 && value <= 0x7e {
				ascii[col] = value
			} else {
				ascii[col] = '.'
			}
		}
		fmt.Fprintf(&text, " |%s|\n", ascii[:len(line)])
	}
	result.Content = text.String()
	if offset > 0 {
		result.Previous = fmt.Sprintf("0x%X", max(0, offset-hexPreviewPage))
	}
	if len(data) > 0 {
		result.End = fmt.Sprintf("0x%X", offset+int64(len(data))-1)
		if next := offset + int64(len(data)); next < size {
			result.Next = fmt.Sprintf("0x%X", next)
		}
	}
	return result, nil
}

func previewImageAt(path string, info os.FileInfo) (string, error) {
	const limit = inlineMediaLimit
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
	return mediaDataURL(kind, data), nil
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
