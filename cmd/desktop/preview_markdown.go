package main

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/zkrebbekx/go-mermaid"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const markdownPreviewLimit = 1 << 20
const mermaidPreviewLimit = 8 << 10

var markdownPreview = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(parser.WithAutoHeadingID()),
)

func isMarkdownPreview(path, mime string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".md", ".markdown", ".mdown", ".mkd", ".mkdn", ".mkdown", ".mdwn":
		return strings.HasPrefix(mime, "text/")
	default:
		return false
	}
}

func standaloneMermaidPreview(sample []byte, mime string) desktopFilePreview {
	preview := boundedInlineText(sample, mime, mermaidPreviewLimit)
	if !preview.Supported || preview.Truncated || strings.ContainsFunc(preview.Text, isBinaryControl) {
		return desktopFilePreview{}
	}
	svg := mermaidPreviewSVG(preview.Text, inlineMediaLimit)
	if len(svg) == 0 {
		return desktopFilePreview{}
	}
	return desktopFilePreview{Kind: "image", Content: mediaDataURL(svgPreviewMIME, svg)}
}

func mermaidPreviewSVG(source string, limit int) []byte {
	if len(source) > mermaidPreviewLimit {
		return nil
	}
	svg, err := mermaid.Render(source)
	if err != nil || len(svg) > limit {
		return nil
	}
	return svg
}

func readMarkdownPreview(file io.ReaderAt, mime string) (desktopFilePreview, error) {
	raw, err := io.ReadAll(io.NewSectionReader(file, 0, markdownPreviewLimit+1))
	if err != nil {
		return desktopFilePreview{}, err
	}
	preview := boundedInlineText(raw, mime, markdownPreviewLimit)
	if !preview.Supported || strings.ContainsFunc(preview.Text, isBinaryControl) {
		return desktopFilePreview{}, nil
	}
	var output bytes.Buffer
	output.WriteString(markdownPreviewHead)
	if err := markdownPreview.Convert([]byte(preview.Text), &output); err != nil {
		return desktopFilePreview{}, err
	}
	document, err := html.ParseWithOptions(&output, html.ParseOptionEnableScripting(false))
	if err != nil {
		return desktopFilePreview{}, err
	}
	renderMarkdownDiagrams(document)
	return renderHTMLPreview(document, preview.Truncated)
}

func renderMarkdownDiagrams(document *html.Node) {
	// Collect the code blocks before replacing their parent nodes.
	var blocks []*html.Node
	for node := range document.Descendants() {
		if node.DataAtom != atom.Code || node.Parent.DataAtom != atom.Pre || node.FirstChild == nil {
			continue
		}
		for _, attr := range node.Attr {
			if attr.Key == "class" && attr.Val == "language-mermaid" {
				blocks = append(blocks, node)
				break
			}
		}
		if len(blocks) == 8 {
			break
		}
	}
	remaining := inlineMediaLimit
	for _, code := range blocks {
		source := code.FirstChild.Data
		svg := mermaidPreviewSVG(source, remaining)
		if len(svg) == 0 {
			continue
		}
		remaining -= len(svg)
		figure := &html.Node{Type: html.ElementNode, DataAtom: atom.Figure, Data: "figure",
			Attr: []html.Attribute{{Key: "class", Val: "diagram"}}}
		figure.AppendChild(&html.Node{Type: html.ElementNode, DataAtom: atom.Img, Data: "img",
			Attr: []html.Attribute{{Key: "alt", Val: "Mermaid 图表"}, {Key: "src", Val: mediaDataURL(svgPreviewMIME, svg)}}})
		pre := code.Parent
		pre.Parent.InsertBefore(figure, pre)
		pre.Parent.RemoveChild(pre)
	}
}

const markdownPreviewHead = `<!doctype html><html lang="zh-CN"><head><style>
:root { color-scheme: light dark; }
body { max-width: 72ch; margin: 0 auto; padding: 1rem; overflow-wrap: anywhere; background: Canvas; color: CanvasText; font: .875rem/1.65 system-ui, sans-serif; }
h1, h2, h3, h4, h5, h6 { margin: 1.4em 0 .5em; line-height: 1.28; }
body > :first-child { margin-top: 0; }
h1 { font-size: 1.55em; }
h2 { font-size: 1.25em; padding-bottom: .25em; border-bottom: 1px solid color-mix(in srgb, CanvasText 20%, Canvas); }
p, blockquote, ul, ol, pre, table, figure { margin: 0 0 .9em; }
ul, ol { padding-inline-start: 1.6em; }
blockquote { padding-inline-start: .75em; border-inline-start: 3px solid color-mix(in srgb, CanvasText 26%, Canvas); }
code { font: .9em ui-monospace, monospace; background: color-mix(in srgb, CanvasText 7%, Canvas); border-radius: .24em; padding: .12em .28em; }
pre { overflow: auto; padding: .65em; background: color-mix(in srgb, CanvasText 6%, Canvas); border-radius: .35em; }
pre code { padding: 0; background: transparent; }
table { display: block; overflow: auto; border-collapse: collapse; }
th, td { border: 1px solid color-mix(in srgb, CanvasText 22%, Canvas); padding: .3em .55em; }
th { background: color-mix(in srgb, CanvasText 7%, Canvas); }
img { max-width: 100%; height: auto; }
.diagram { overflow: auto; }
.diagram img { display: block; max-width: none; }
</style></head><body>`
