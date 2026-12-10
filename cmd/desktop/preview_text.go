package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"encoding/xml"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const extractedTextLimit = 1 << 20
const mindMapContentLimit = 8 << 20
const mindMapArchiveLimit = 256 << 20

type extractedPreviewText struct {
	Text      string `json:"text"`
	Source    string `json:"source"`
	Truncated bool   `json:"truncated"`
}

func (b *Browser) ExtractPreviewText(pane int, revision uint64, row int, position float64, parts []string) (extractedPreviewText, error) {
	path, info, err := b.previewItemPath(pane, revision, row, parts)
	if err != nil || !info.Mode().IsRegular() {
		return extractedPreviewText{}, err
	}
	return extractFilePreviewText(path, info, position)
}

func extractFilePreviewText(path string, info os.FileInfo, position float64) (extractedPreviewText, error) {
	file, err := openRegular(path, info)
	if err != nil {
		return extractedPreviewText{}, err
	}
	defer file.Close()

	if strings.EqualFold(filepath.Ext(path), ".xmind") {
		if text := readMindMapText(file, info.Size()); text != "" {
			return limitExtractedText(text, "XMind 节点与备注", false), verifyPreviewSource(path, info)
		}
	}

	var header [512]byte
	n, err := file.ReadAt(header[:], 0)
	if err != nil && err != io.EOF {
		return extractedPreviewText{}, err
	}
	mime := http.DetectContentType(header[:n])
	if strings.HasPrefix(mime, "text/") || mime == "application/octet-stream" {
		data, err := io.ReadAll(io.NewSectionReader(file, 0, extractedTextLimit+1))
		if err != nil {
			return extractedPreviewText{}, err
		}
		if preview := boundedInlineText(data, mime, extractedTextLimit); preview.Supported && !strings.ContainsFunc(preview.Text, isBinaryControl) {
			return extractedPreviewText{Text: preview.Text, Source: "文件原文", Truncated: preview.Truncated}, verifyPreviewSource(path, info)
		}
	}
	if math.IsNaN(position) || position > 1<<31 || position < 0 {
		position = -1
	}
	result := nativeExtractPreviewText(path, mime, position)
	return result, verifyPreviewSource(path, info)
}

func limitExtractedText(text, source string, truncated bool) extractedPreviewText {
	if len(text) > extractedTextLimit {
		end := extractedTextLimit
		for !utf8.RuneStart(text[end]) {
			end--
		}
		text, truncated = text[:end], true
	}
	return extractedPreviewText{Text: text, Source: source, Truncated: truncated}
}

type mindMapTopic struct {
	Title    string                    `json:"title"`
	Labels   []string                  `json:"labels"`
	Children map[string][]mindMapTopic `json:"children"`
	Notes    struct {
		Plain struct {
			Content string `json:"content"`
		} `json:"plain"`
	} `json:"notes"`
}

func readMindMapText(file io.ReaderAt, size int64) string {
	if size > mindMapArchiveLimit {
		return ""
	}
	archive, err := zip.NewReader(file, size)
	if err != nil {
		return ""
	}
	var text strings.Builder
	write := func(value, indent string) {
		value = strings.TrimSpace(value)
		if value != "" && text.Len() <= extractedTextLimit {
			text.WriteString(indent)
			text.WriteString(value)
			text.WriteByte('\n')
		}
	}
	if data := previewZipEntry(archive, "content.json", mindMapContentLimit); len(data) != 0 {
		var sheets []struct {
			Title string       `json:"title"`
			Root  mindMapTopic `json:"rootTopic"`
		}
		if json.Unmarshal(data, &sheets) == nil {
			var visit func(mindMapTopic, int)
			visit = func(topic mindMapTopic, depth int) {
				if text.Len() > extractedTextLimit {
					return
				}
				indent := strings.Repeat("  ", min(depth, 32))
				write(topic.Title, indent)
				for _, label := range topic.Labels {
					write(label, indent+"  ")
				}
				write(topic.Notes.Plain.Content, indent+"  ")
				for _, kind := range []string{"attached", "detached", "summary", "callout"} {
					for _, child := range topic.Children[kind] {
						visit(child, depth+1)
					}
				}
			}
			for _, sheet := range sheets {
				if sheet.Title != sheet.Root.Title {
					write(sheet.Title, "")
				}
				visit(sheet.Root, 0)
			}
		}
	}
	if text.Len() == 0 {
		data := previewZipEntry(archive, "content.xml", mindMapContentLimit)
		decoder := xml.NewDecoder(bytes.NewReader(data))
		for text.Len() <= extractedTextLimit {
			token, err := decoder.Token()
			if err != nil {
				break
			}
			start, ok := token.(xml.StartElement)
			if !ok {
				continue
			}
			switch start.Name.Local {
			case "title", "plain", "label":
				var value string
				if decoder.DecodeElement(&value, &start) == nil {
					write(value, "")
				}
			}
		}
	}
	return strings.TrimSpace(text.String())
}

func mindMapThumbnail(file io.ReaderAt, size int64) string {
	if size > mindMapArchiveLimit {
		return ""
	}
	archive, err := zip.NewReader(file, size)
	if err != nil {
		return ""
	}
	for _, name := range []string{"Thumbnails/thumbnail.png", "thumbnail.png", "preview.png"} {
		data := previewZipEntry(archive, name, inlineMediaLimit)
		if mime := http.DetectContentType(data); mime == "image/png" || mime == "image/jpeg" {
			return mediaDataURL(mime, data)
		}
	}
	return ""
}

func previewZipEntry(archive *zip.Reader, name string, limit int64) []byte {
	for _, item := range archive.File {
		if !strings.EqualFold(item.Name, name) || item.UncompressedSize64 > uint64(limit) {
			continue
		}
		reader, err := item.Open()
		if err != nil {
			return nil
		}
		data, err := io.ReadAll(io.LimitReader(reader, limit+1))
		reader.Close()
		if err == nil && int64(len(data)) <= limit {
			return data
		}
		return nil
	}
	return nil
}
