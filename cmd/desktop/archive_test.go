package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"xfolder/internal/browser"
)

func TestExtractArchiveRecoveryUsesCompleteSingleArchive(t *testing.T) {
	directory := t.TempDir()
	source := filepath.Join(directory, "sample.zip")
	file, err := os.Create(source)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	writer := zip.NewWriter(file)
	for _, name := range []string{"one.txt", "two.txt"} {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	workspace, err := browser.Launch([]string{"--state", filepath.Join(directory, "state.json")}, [2]string{directory, directory})
	if err != nil {
		t.Fatal(err)
	}
	app := &Browser{workspace: workspace}
	extract := func(output string, selection []string) ArchiveResult {
		t.Helper()
		view, err := workspace.Navigate(0, browser.Refresh, "")
		if err != nil {
			t.Fatal(err)
		}
		row := slices.IndexFunc(view.Entries, func(entry browser.Entry) bool { return entry.Name == "sample.zip" })
		archive, err := app.ExtractArchive(0, view.Revision, row, output, selection, "", "", true)
		if err != nil {
			t.Fatal(err)
		}
		return archive
	}
	if report := extract("selected", []string{"one.txt"}); report.Recovered != 0 {
		t.Fatal("selected extraction moved the archive")
	}
	sibling := filepath.Join(directory, "SAMPLE.Z01")
	if err := os.WriteFile(sibling, []byte("volume marker"), 0600); err != nil {
		t.Fatal(err)
	}
	if report := extract("parts", nil); report.Recovered != 0 || report.RecoveryNotice == "" {
		t.Fatalf("did not preserve possible split archive: %+v", report)
	}
	if err := os.Remove(sibling); err != nil {
		t.Fatal(err)
	}
	if report := extract("all", nil); report.Recovered != 1 || report.RecoveryError != "" {
		t.Fatalf("successful full extraction did not retain input: %+v", report)
	}
	items, err := workspace.Recoveries()
	if err != nil || len(items) != 1 || items[0].Original != source {
		t.Fatalf("unexpected recoveries: %+v, %v", items, err)
	}
	if _, err := os.Stat(source); !os.IsNotExist(err) {
		t.Fatalf("source remained in place: %v", err)
	}
}

func TestArchiveKeepsChangedSourceAfterPublishing(t *testing.T) {
	directory := t.TempDir()
	source := filepath.Join(directory, "notes.txt")
	if err := os.WriteFile(source, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	workspace, err := browser.Launch([]string{"--state", filepath.Join(directory, "state.json")}, [2]string{directory, directory})
	if err != nil {
		t.Fatal(err)
	}
	app := &Browser{workspace: workspace}
	view, err := workspace.Navigate(0, browser.Refresh, "")
	if err != nil {
		t.Fatal(err)
	}
	row := slices.IndexFunc(view.Entries, func(entry browser.Entry) bool { return entry.Name == "notes.txt" })
	if row < 0 {
		t.Fatal("test file missing from pane")
	}
	const changed = "the source was edited after the pane was read"
	if err := os.WriteFile(source, []byte(changed), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := app.CreateArchive(0, view.Revision, []int{row}, "notes.zip", ArchiveCreateOptions{RecoverCreatedSources: true}, "")
	if err != nil || result.Recovered != 0 || result.RecoveryError == "" {
		t.Fatalf("archive and recovery result: %+v, %v", result, err)
	}
	if _, err := os.Stat(result.Destination); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(source); err != nil || string(data) != changed {
		t.Fatalf("changed original = %q, %v", data, err)
	}
}
