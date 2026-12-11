package main

import (
	"bytes"
	"compress/gzip"
	"encoding/xml"
	"io"
	"net/http"
)

const svgPreviewMIME = "image/svg+xml"
const svgNamespace = "http://www.w3.org/2000/svg"

func readSVGPreview(file io.ReaderAt, compressed bool) (desktopFilePreview, error) {
	reader := io.NewSectionReader(file, 0, inlineMediaLimit+1)
	var source io.Reader = reader
	if compressed {
		archive, err := gzip.NewReader(reader)
		if err != nil {
			return desktopFilePreview{}, nil
		}
		defer archive.Close()
		source = archive
	}
	data, err := io.ReadAll(io.LimitReader(source, inlineMediaLimit+1))
	if err != nil {
		if compressed {
			return desktopFilePreview{}, nil
		}
		return desktopFilePreview{}, err
	}
	if len(data) > inlineMediaLimit || !isSVGDocument(data) {
		return desktopFilePreview{}, nil
	}
	// Display through an image element so SVG cannot run scripts or load external resources.
	return desktopFilePreview{Kind: "image", Content: mediaDataURL(svgPreviewMIME, data)}, nil
}

func isSVGDocument(data []byte) bool {
	source := bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	mime := http.DetectContentType(data)
	utf16 := mime == "text/plain; charset=utf-16le" || mime == "text/plain; charset=utf-16be"
	if utf16 {
		preview := boundedInlineText(data, mime, inlineMediaLimit)
		if !preview.Supported {
			return false
		}
		source = []byte(preview.Text)
	}
	decoder := xml.NewDecoder(bytes.NewReader(source))
	if utf16 {
		decoder.CharsetReader = func(_ string, reader io.Reader) (io.Reader, error) { return reader, nil }
	}
	depth := 0
	root := false
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			return root && depth == 0
		}
		if err != nil {
			return false
		}
		switch value := token.(type) {
		case xml.StartElement:
			if depth == 0 {
				if root || value.Name.Local != "svg" || value.Name.Space != svgNamespace {
					return false
				}
				root = true
			}
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(value)) != 0 {
				return false
			}
		}
	}
}
