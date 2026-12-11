package main

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const htmlPreviewLimit = 16 << 20

func isHTMLPreview(path, mime string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".htm", ".xhtml":
		return strings.HasPrefix(mime, "text/")
	default:
		return false
	}
}

func readHTMLPreview(file io.ReaderAt) (desktopFilePreview, error) {
	raw, err := io.ReadAll(io.NewSectionReader(file, 0, htmlPreviewLimit+1))
	if err != nil {
		return desktopFilePreview{}, err
	}
	truncated := len(raw) > htmlPreviewLimit
	reader, err := charset.NewReader(bytes.NewReader(raw[:min(len(raw), htmlPreviewLimit)]), "")
	if err != nil {
		return desktopFilePreview{}, err
	}
	document, err := html.ParseWithOptions(reader, html.ParseOptionEnableScripting(false))
	if err != nil {
		return desktopFilePreview{}, err
	}
	return renderHTMLPreview(document, truncated)
}

func renderHTMLPreview(document *html.Node, truncated bool) (desktopFilePreview, error) {
	filterHTMLPreview(document)
	for element := range document.Descendants() {
		if element.Type != html.ElementNode || element.Data != "head" || element.Namespace != "" {
			continue
		}
		policy := &html.Node{
			Type: html.ElementNode, Data: "meta",
			Attr: []html.Attribute{
				{Key: "http-equiv", Val: "Content-Security-Policy"},
				{Key: "content", Val: "default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:; media-src data:; base-uri 'none'; form-action 'none'"},
			},
		}
		element.InsertBefore(policy, element.FirstChild)
		var content strings.Builder
		if err := html.Render(&content, document); err != nil {
			return desktopFilePreview{}, err
		}
		return desktopFilePreview{Kind: "html", Content: content.String(), Truncated: truncated}, nil
	}
	return desktopFilePreview{}, errors.New("无法读取 HTML 文档")
}

func filterHTMLPreview(parent *html.Node) {
	for node := parent.FirstChild; node != nil; {
		next := node.NextSibling
		if node.Type == html.ElementNode {
			switch strings.ToLower(node.Data) {
			case "base", "meta", "link", "script", "noscript", "iframe", "frame", "object", "embed", "applet",
				"animate", "animatecolor", "animatemotion", "animatetransform", "set", "discard":
				parent.RemoveChild(node)
				node = next
				continue
			}
			attrs := node.Attr[:0]
			for _, attr := range node.Attr {
				key := strings.ToLower(attr.Key)
				switch {
				case strings.HasPrefix(key, "on"), key == "autoplay", key == "attributionsrc", key == "ping":
					continue
				case key == "href" && (node.Data == "a" || node.Data == "area"):
					fragment := strings.TrimSpace(attr.Val)
					if !strings.HasPrefix(fragment, "#") {
						continue
					}
					attr.Val = "about:srcdoc" + fragment
				case (key == "target" || key == "download") && (node.Data == "a" || node.Data == "area"):
					continue
				}
				attrs = append(attrs, attr)
			}
			node.Attr = attrs
		}
		filterHTMLPreview(node)
		node = next
	}
}
