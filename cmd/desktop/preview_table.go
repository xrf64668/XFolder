package main

import (
	"encoding/csv"
	"errors"
	"html"
	"io"
	"strings"
)

func delimitedTablePreview(sample []byte, mime, extension string) desktopFilePreview {
	const maxRows, maxColumns = 250, 100
	preview := inlineTextPreview(sample, mime)
	if !preview.Supported || strings.ContainsFunc(preview.Text, isBinaryControl) {
		return desktopFilePreview{}
	}
	reader := csv.NewReader(strings.NewReader(preview.Text))
	reader.FieldsPerRecord = -1
	reader.ReuseRecord = true
	if extension == ".tsv" {
		reader.Comma = '\t'
	}
	var output strings.Builder
	output.WriteString(markdownPreviewHead)
	output.WriteString("<table aria-label=\"表格预览\"><tbody>")
	truncated := preview.Truncated
	rows := 0
	for {
		record, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if preview.Truncated && reader.InputOffset() == int64(len(preview.Text)) &&
			(err != nil || !strings.HasSuffix(preview.Text, "\n")) {
			break
		}
		if err != nil {
			return desktopFilePreview{}
		}
		if rows == maxRows {
			truncated = true
			break
		}
		if len(record) > maxColumns {
			record = record[:maxColumns]
			truncated = true
		}
		output.WriteString("<tr>")
		for _, cell := range record {
			output.WriteString("<td>")
			output.WriteString(html.EscapeString(cell))
			output.WriteString("</td>")
		}
		output.WriteString("</tr>")
		rows++
	}
	if rows == 0 {
		return desktopFilePreview{}
	}
	output.WriteString("</tbody></table></body></html>")
	return desktopFilePreview{Kind: "html", Content: output.String(), Truncated: truncated}
}
