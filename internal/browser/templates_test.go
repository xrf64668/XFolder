package browser

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"xfolder/internal/fileops"
)

func TestFileTemplateCreationDoesNotOverwriteAndKeepsEncoding(t *testing.T) {
	root := t.TempDir()
	source := newFolder(t, root, "source")
	target := newFolder(t, root, "target")
	w, err := openWorkspace(filepath.Join(root, "state.json"), [2]string{source, target}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	text := FileTemplate{Name: "Temp", Filename: "Note $date(yyyy-MM-dd).txt", Text: "你好", Encoding: "utf16le"}
	if got := filenameAt(text.Filename, time.Date(2026, time.November, 30, 1, 2, 3, 0, time.UTC)); got != "Note 2026-11-30.txt" {
		t.Fatalf("expanded filename = %q", got)
	}
	if err := w.SaveFileTemplate("", text); err != nil {
		t.Fatal(err)
	}
	snapshot := navigateTest(t, w, 0, View, "")
	op := Operation{Action: fileops.Create, Pane: 0, SourceRevision: snapshot.Revision, Template: text.Name, Name: "hello.txt"}
	result := w.Operate(context.Background(), op)
	if result.Error != "" || result.Completed != 1 {
		t.Fatalf("create text template: %+v", result)
	}
	out := filepath.Join(source, "hello.txt")
	expected := []byte{0xff, 0xfe, 0x60, 0x4f, 0x7d, 0x59}
	if got, err := os.ReadFile(out); err != nil || !bytes.Equal(got, expected) {
		t.Fatalf("text template bytes = %x, error %v", got, err)
	}
	op.SourceRevision = result.Panes[0].Revision
	if conflict := w.Operate(context.Background(), op); conflict.Code != "conflict" || conflict.Completed != 0 {
		t.Fatalf("overwrite was not rejected: %+v", conflict)
	}
	binaryFile := filepath.Join(root, "binary")
	if err := os.WriteFile(binaryFile, []byte{0, 1, 2, 3}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := w.SaveFileTemplate("", FileTemplate{Name: "Binary", Filename: "new.bin", Source: binaryFile}); err != nil {
		t.Fatal(err)
	}
	op.Template, op.Name = "Binary", ""
	op.SourceRevision = navigateTest(t, w, 0, View, "").Revision
	result = w.Operate(context.Background(), op)
	if result.Error != "" {
		t.Fatal(result.Error)
	}
	if got, err := os.ReadFile(filepath.Join(source, "new.bin")); err != nil || !bytes.Equal(got, []byte{0, 1, 2, 3}) {
		t.Fatalf("binary template bytes = %x, error %v", got, err)
	}
	if err := os.Remove(binaryFile); err != nil {
		t.Fatal(err)
	}
	op.SourceRevision, op.Name = result.Panes[0].Revision, "missing.bin"
	if missing := w.Operate(context.Background(), op); missing.Error == "" {
		t.Fatal("missing template produced output")
	}
}
