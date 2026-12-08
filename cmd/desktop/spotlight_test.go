package main

import (
	"path/filepath"
	"testing"
)

func TestSpotlightMatchesOnlyScopedDescendants(t *testing.T) {
	base := t.TempDir()
	first, second := filepath.Join(base, "work"), filepath.Join(base, "notes")
	for _, example := range []struct {
		path string
		want bool
	}{
		{path: first},
		{path: filepath.Join(first, "inside.txt"), want: true},
		{path: filepath.Join(second, "nested", "inside.txt"), want: true},
		{path: filepath.Join(base, "work-archive", "outside.txt")},
		{path: filepath.Join(base, "outside.txt")},
	} {
		if got := spotlightInScope(example.path, []string{first, second}); got != example.want {
			t.Errorf("scope match for %q = %v, want %v", example.path, got, example.want)
		}
	}
}
