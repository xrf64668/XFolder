package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"xfolder/internal/browser"
)

func TestSkippedArchiveEntriesKeepOriginal(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	writer := tar.NewWriter(&data)
	for _, h := range []tar.Header{{Name: "file", Typeflag: tar.TypeReg}, {Name: "pipe", Typeflag: tar.TypeFifo}} {
		if err := writer.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(root, "files.tar")
	if err := os.WriteFile(src, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	workspace, err := browser.NewWorkspace([2]string{root, root})
	if err != nil {
		t.Fatal(err)
	}
	app := Browser{workspace: workspace}
	view, err := workspace.Navigate(0, browser.Refresh, "")
	if err != nil {
		t.Fatal(err)
	}
	result, err := app.ExtractArchive(0, view.Revision, 0, "files", nil, "", "", true)
	if err != nil || result.Skipped != 1 || result.RecoveryNotice == "" || result.Recovered != 0 {
		t.Fatalf("extraction result %+v, %v", result, err)
	}
	for _, file := range []string{src, filepath.Join(root, "files", "file")} {
		if _, err := os.Stat(file); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExtractArchivesToFoldersContinuesAfterFailures(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folders := []string{"first", "conflict", "missing", "broken", "last"}
	for _, folder := range folders {
		path := filepath.Join(root, folder+".zip")
		if folder == "broken" {
			if err := os.WriteFile(path, []byte("invalid archive"), 0600); err != nil {
				t.Fatal(err)
			}
		} else {
			writeBatchFixtureZIP(t, path, folder)
		}
	}
	conflict := filepath.Join(root, "conflict")
	if err := os.WriteFile(conflict, []byte("existing data"), 0600); err != nil {
		t.Fatal(err)
	}

	workspace, err := browser.NewWorkspace([2]string{root, root})
	if err != nil {
		t.Fatal(err)
	}
	app := Browser{workspace: workspace}
	view, err := workspace.Navigate(0, browser.Refresh, "")
	if err != nil {
		t.Fatal(err)
	}
	rows := make(map[string]int, len(view.Entries))
	for row, entry := range view.Entries {
		rows[entry.Name] = row
	}
	var targets []ArchiveFolderTarget
	for _, folder := range folders {
		row, ok := rows[folder+".zip"]
		if !ok {
			t.Fatalf("fixture %s.zip is missing from the snapshot", folder)
		}
		targets = append(targets, ArchiveFolderTarget{Row: row, Folder: folder})
	}
	if err := os.Remove(filepath.Join(root, "missing.zip")); err != nil {
		t.Fatal(err)
	}

	result, err := app.ExtractArchivesToFolders(0, view.Revision, targets)
	if err != nil || result.Completed != 2 || len(result.Failures) != 3 {
		t.Fatalf("result = %+v, error = %v", result, err)
	}
	for index, failure := range result.Failures {
		if expected := targets[index+1].Row; failure.Row != expected || failure.Error == "" {
			t.Errorf("failure = %+v, expected an error for row %d", failure, expected)
		}
	}
	if !strings.Contains(result.Failures[0].Error, "已有同名项目") {
		t.Errorf("expected destination conflict, got %s", result.Failures[0].Error)
	}
	for _, folder := range []string{"first", "last"} {
		payload, err := os.ReadFile(filepath.Join(root, folder, "report.txt"))
		if err != nil || string(payload) != folder {
			t.Errorf("extracted %s = %q, %v", folder, payload, err)
		}
		if _, err := os.Stat(filepath.Join(root, folder+".zip")); err != nil {
			t.Errorf("original archive %s.zip: %v", folder, err)
		}
	}
	if data, err := os.ReadFile(conflict); err != nil || string(data) != "existing data" {
		t.Errorf("existing file = %q, %v", data, err)
	}
	for _, folder := range []string{"missing", "broken"} {
		if _, err := os.Stat(filepath.Join(root, folder)); !os.IsNotExist(err) {
			t.Errorf("failed archive left a destination %s: %v", folder, err)
		}
	}
}

func writeBatchFixtureZIP(t *testing.T, path, contents string) {
	t.Helper()
	var data bytes.Buffer
	writer := zip.NewWriter(&data)
	entry, err := writer.Create("report.txt")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := entry.Write([]byte(contents)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
}
