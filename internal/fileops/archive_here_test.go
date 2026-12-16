package fileops

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestExtractArchiveHere(t *testing.T) {
	for _, test := range []struct {
		name      string
		chosen    bool
		collision bool
	}{
		{name: "writes beside archive"},
		{name: "preserves conflicting directory", collision: true},
		{name: "writes in chosen directory", chosen: true},
		{name: "preserves conflict in chosen directory", chosen: true, collision: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			sourceDir := t.TempDir()
			directory := sourceDir
			if test.chosen {
				directory = t.TempDir()
			}
			files := map[string]string{"readme.txt": "hello", "reports/notes.txt": "notes"}
			var data bytes.Buffer
			writer := zip.NewWriter(&data)
			for path, text := range files {
				entry, err := writer.Create(path)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := entry.Write([]byte(text)); err != nil {
					t.Fatal(err)
				}
			}
			if err := writer.Close(); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(sourceDir, "example.zip")
			if err := os.WriteFile(path, data.Bytes(), 0600); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if test.collision {
				folder := filepath.Join(directory, "reports")
				if err := os.Mkdir(folder, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(folder, "original.txt"), []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			}

			source := LocalItem{Path: path, Info: info}
			var result Result
			if test.chosen {
				result, err = ExtractArchiveToDirectory(t.Context(), source, directory, "")
			} else {
				result, err = ExtractArchiveHere(t.Context(), source, "")
			}
			if test.collision {
				if !errors.Is(err, os.ErrExist) {
					t.Fatalf("expected destination conflict, got %v", err)
				}
				for entry := range files {
					if _, err := os.Stat(filepath.Join(directory, entry)); !errors.Is(err, os.ErrNotExist) {
						t.Errorf("conflict left an extracted entry %s: %v", entry, err)
					}
				}
				files = map[string]string{"reports/original.txt": "keep"}
			} else if err != nil || result.Destination != directory {
				t.Fatalf("result = %+v, error = %v", result, err)
			}
			for entry, want := range files {
				got, err := os.ReadFile(filepath.Join(directory, entry))
				if err != nil || string(got) != want {
					t.Errorf("%s = %q, %v", entry, got, err)
				}
			}
			original, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(original, data.Bytes()) {
				t.Errorf("the original archive changed: %v", err)
			}
			if test.chosen {
				entries, err := os.ReadDir(sourceDir)
				if err != nil || len(entries) != 1 {
					t.Errorf("source directory should contain just the archive: %v, %v", entries, err)
				}
			}
			stages, err := filepath.Glob(filepath.Join(directory, ".xfolder-extract-*"))
			if err != nil || len(stages) != 0 {
				t.Errorf("temporary extraction directories left behind: %v, %v", stages, err)
			}
		})
	}
}

type cancelAfterPublication struct {
	context.Context
	firstOutput string
}

func (ctx cancelAfterPublication) Err() error {
	if _, err := os.Stat(ctx.firstOutput); err == nil {
		return context.Canceled
	}
	return ctx.Context.Err()
}

func TestPublishArchiveContentsRollsBackOnCancellation(t *testing.T) {
	stage := t.TempDir()
	destination := t.TempDir()
	names := []string{"first.txt", "second.txt"}
	for _, name := range names {
		if err := os.WriteFile(filepath.Join(stage, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx := cancelAfterPublication{t.Context(), filepath.Join(destination, names[0])}
	if err := publishArchiveContents(ctx, stage, LocalItem{}, ArchiveDestination{Directory: destination}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation after the first publication, got %v", err)
	}
	for _, name := range names {
		if _, err := os.Stat(filepath.Join(stage, name)); err != nil {
			t.Errorf("failed to restore %s to the temporary directory: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(destination, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("cancellation left %s at the destination: %v", name, err)
		}
	}
}
