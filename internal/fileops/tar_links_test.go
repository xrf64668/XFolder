package fileops

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func writeLinkArchive(t *testing.T, headers ...tar.Header) LocalItem {
	t.Helper()
	name := filepath.Join(t.TempDir(), "fixture.tar.gz")
	file, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(file)
	tw := tar.NewWriter(gz)
	for _, h := range headers {
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(make([]byte, h.Size)); err != nil {
			t.Fatal(err)
		}
	}
	for _, close := range []func() error{tw.Close, gz.Close, file.Close} {
		if err := close(); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	return LocalItem{Path: name, Info: info}
}

func TestTarFilesystemArchive(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic link creation requires Windows developer mode")
	}
	source := writeLinkArchive(t,
		tar.Header{Name: "./", Typeflag: tar.TypeDir},
		tar.Header{Name: "./app/Default.json", Typeflag: tar.TypeSymlink, Linkname: "ConfigSelector.json"},
		tar.Header{Name: "app/ConfigSelector.json", Typeflag: tar.TypeReg, Size: 12},
		tar.Header{Name: "links/first", Typeflag: tar.TypeSymlink, Linkname: "second"},
		tar.Header{Name: "links/second", Typeflag: tar.TypeSymlink, Linkname: "/app/Default.json"},
		tar.Header{Name: "hard", Typeflag: tar.TypeLink, Linkname: "./app/ConfigSelector.json"},
		tar.Header{Name: "dev/device", Typeflag: tar.TypeChar},
		tar.Header{Name: "dev/disk", Typeflag: tar.TypeBlock},
		tar.Header{Name: "dev/fifo", Typeflag: tar.TypeFifo},
		tar.Header{Name: "links/missing", Typeflag: tar.TypeSymlink, Linkname: "absent"},
		tar.Header{Name: "outside", Typeflag: tar.TypeSymlink, Linkname: "../original"},
		tar.Header{Name: "last", Typeflag: tar.TypeReg, Size: 5},
	)
	preview, err := PreviewArchive(t.Context(), source, 1)
	if err != nil || len(preview) != 1 || !preview[0].Truncated || preview[0].Kind != "symlink" {
		t.Fatalf("preview %+v, %v", preview, err)
	}
	all, err := ListArchive(t.Context(), source)
	if err != nil || len(all) != 11 || all[5].Kind != "special" {
		t.Fatalf("list %+v, %v", all, err)
	}
	dir := t.TempDir()
	result, err := ExtractArchiveToDirectory(t.Context(), source, dir, "")
	if err != nil || result.Skipped != 5 {
		t.Fatalf("extracted %+v, %v", result, err)
	}
	original, err := os.Stat(filepath.Join(dir, "app/ConfigSelector.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"app/Default.json", "links/first", "links/second", "hard"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || !os.SameFile(original, info) {
			t.Fatalf("incorrect link %s: %v", name, err)
		}
	}
	if info, err := os.Stat(filepath.Join(dir, "last")); err != nil || info.Size() != 5 {
		t.Fatal("file after special entries was not extracted")
	}
	for _, name := range []string{"outside", "links/missing", "dev/fifo", "dev/device", "dev/disk"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected extracted item %s", name)
		}
	}
	result, err = ExtractArchive(t.Context(), source, "subset", []string{"app/Default.json"})
	if err != nil || result.Skipped != 1 {
		t.Fatalf("link without selected target: %+v, %v", result, err)
	}
}

func TestTarInvalidPathsStillAbort(t *testing.T) {
	for _, name := range []string{"../outside", "/outside", "ok"} {
		source := writeLinkArchive(t, tar.Header{Name: "ok", Typeflag: tar.TypeReg}, tar.Header{Name: name, Typeflag: tar.TypeReg})
		dir := t.TempDir()
		if _, err := ExtractArchiveToDirectory(t.Context(), source, dir, ""); err == nil {
			t.Errorf("accepted %q", name)
		}
		if items, err := os.ReadDir(dir); err != nil || len(items) > 0 {
			t.Errorf("staging cleanup failed: %v, %v", items, err)
		}
	}
}
