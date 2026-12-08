package fileops

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestZIPCreateListExtractAndProtectDestination(t *testing.T) {
	base := t.TempDir()
	tree := filepath.Join(base, "project")
	if err := os.Mkdir(tree, 0700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, tree, "keep.txt", "data")
	writeFile(t, tree, ".DS_Store", "ignored")
	makeItem := func(path string) LocalItem {
		t.Helper()
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		return LocalItem{Path: path, Info: info}
	}
	ctx := context.Background()
	result, err := CreateZIP(ctx, base, "test.zip", []LocalItem{makeItem(tree)}, ZIPOptions{IgnoreTemporary: true, OmitRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	source := makeItem(result.Destination)
	items, err := ListZIP(source)
	if err != nil || len(items) != 1 || items[0].Name != "keep.txt" {
		t.Fatalf("wrong list: %+v, %v", items, err)
	}
	result, err = ExtractZIP(ctx, source, "output", []string{"keep.txt"})
	if err != nil {
		t.Fatal(err)
	}
	assertFile(t, filepath.Join(result.Destination, "keep.txt"), "data")
	if _, err := ExtractZIP(ctx, source, "output", nil); !os.IsExist(err) {
		t.Fatalf("conflict = %v", err)
	}
	assertFile(t, filepath.Join(result.Destination, "keep.txt"), "data")
	if _, err := ExtractZIP(ctx, source, "missing-selection", []string{"missing"}); err == nil {
		t.Fatal("accepted invalid selection")
	}
	assertMissing(t, filepath.Join(base, "missing-selection"))
}

func TestTarGzipSelectedExtraction(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.tar.gz")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(file)
	writer := tar.NewWriter(gz)
	for _, name := range []string{"./nested/notes.txt", "./skip.txt"} {
		if err := writer.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(name)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(writer.Close(), gz.Close(), file.Close()); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	source := LocalItem{Path: path, Info: info}
	items, err := ListArchive(ctx, source)
	if err != nil || len(items) != 2 || items[0].Name != "nested/notes.txt" {
		t.Fatalf("list: %+v, %v", items, err)
	}
	result, err := ExtractArchive(ctx, source, "selected", []string{"nested/notes.txt"})
	if err != nil {
		t.Fatal(err)
	}
	assertFile(t, filepath.Join(result.Destination, "nested", "notes.txt"), "./nested/notes.txt")
	assertMissing(t, filepath.Join(result.Destination, "skip.txt"))
	if _, err := ExtractArchive(ctx, source, "absent", []string{"missing"}); err == nil {
		t.Fatal("expected missing selection error")
	}
	assertMissing(t, filepath.Join(dir, "absent"))
	assertNoStage(t, dir)
}

func TestArchiveFormatMatrix(t *testing.T) {
	const contents = "XFolder archive format verification\n"
	var tarBytes bytes.Buffer
	tw := tar.NewWriter(&tarBytes)
	if err := tw.WriteHeader(&tar.Header{Name: "sample.txt", Mode: 0600, Size: int64(len(contents))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(contents)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	for _, format := range []struct {
		suffix string
		tar    bool
		seven  bool
		encode []string
	}{
		{"tar", true, false, nil},
		{"tar.bz2", true, false, []string{"bzip2", "-c"}},
		{"gz", false, false, []string{"gzip", "-c"}},
		{"bz2", false, false, []string{"bzip2", "-c"}},
		{"lz4", false, false, []string{"lz4", "-q", "-c"}},
		{"tar.lz4", true, false, []string{"lz4", "-q", "-c"}},
		{"xz", false, true, []string{"xz", "-c"}},
		{"tar.xz", true, true, []string{"xz", "-c"}},
		{"lzma", false, true, []string{"xz", "--format=lzma", "-c"}},
		{"tar.lzma", true, true, []string{"xz", "--format=lzma", "-c"}},
		{"zst", false, false, []string{"zstd", "-q", "-c"}},
		{"tar.zst", true, false, []string{"zstd", "-q", "-c"}},
	} {
		t.Run(format.suffix, func(t *testing.T) {
			if format.seven {
				if _, err := sevenZip(); err != nil {
					t.Skip(err)
				}
			}
			data := []byte(contents)
			if format.tar {
				data = tarBytes.Bytes()
			}
			if len(format.encode) != 0 {
				program, err := exec.LookPath(format.encode[0])
				if err != nil {
					t.Skip(err)
				}
				cmd := exec.Command(program, format.encode[1:]...)
				cmd.Stdin = bytes.NewReader(data)
				data, err = cmd.Output()
				if err != nil {
					t.Fatal(err)
				}
			}
			dir := t.TempDir()
			fixture := func(name string, payload []byte) LocalItem {
				t.Helper()
				path := filepath.Join(dir, name+"."+format.suffix)
				if err := os.WriteFile(path, payload, 0600); err != nil {
					t.Fatal(err)
				}
				info, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				return LocalItem{Path: path, Info: info}
			}
			ctx := context.Background()
			source := fixture("sample.txt", data)
			items, err := ListArchive(ctx, source)
			if err != nil || len(items) != 1 || items[0].Directory {
				t.Fatalf("unexpected members: %+v, %v", items, err)
			}
			result, err := ExtractArchive(ctx, source, "output", []string{items[0].Name})
			if err != nil {
				t.Fatal(err)
			}
			assertFile(t, filepath.Join(result.Destination, filepath.FromSlash(items[0].Name)), contents)
			if _, err := ExtractArchive(ctx, source, "output", nil); !os.IsExist(err) {
				t.Fatalf("conflict: %v", err)
			}
			assertFile(t, filepath.Join(result.Destination, filepath.FromSlash(items[0].Name)), contents)
			// A header alone must not publish an output directory.
			bad := fixture("bad", data[:min(7, len(data))])
			if _, err := ExtractArchive(ctx, bad, "bad-output", nil); err == nil {
				t.Fatal("invalid archive was extracted")
			}
			assertMissing(t, filepath.Join(dir, "bad-output"))
			assertNoStage(t, dir)
			assertFile(t, source.Path, string(data))
		})
	}
}

func TestSevenZipToolWhenAvailable(t *testing.T) {
	if _, err := sevenZip(); err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	name := "file [one].txt"
	path := filepath.Join(dir, name)
	writeFile(t, dir, name, "archive study")
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	created, err := CreateSevenZip(ctx, dir, "test.7z", []LocalItem{{Path: path, Info: info}}, ZIPOptions{})
	if err != nil {
		t.Fatal(err)
	}
	info, err = os.Lstat(created.Destination)
	if err != nil {
		t.Fatal(err)
	}
	source := LocalItem{Path: created.Destination, Info: info}
	items, err := ListArchive(ctx, source)
	if err != nil || len(items) != 1 || items[0].Name != name {
		t.Fatalf("7z listing: %+v %v", items, err)
	}
	extracted, err := ExtractArchive(ctx, source, "unpacked", []string{name})
	if err != nil {
		t.Fatal(err)
	}
	assertFile(t, filepath.Join(extracted.Destination, name), "archive study")
	if _, err := ExtractArchive(ctx, source, "unpacked", nil); err == nil {
		t.Fatal("7z extraction replaced existing directory")
	}
	assertFile(t, path, "archive study")
}

func TestSevenZipCustomDestinationAndIgnoredItems(t *testing.T) {
	if _, err := sevenZip(); err != nil {
		t.Skip(err)
	}
	base := t.TempDir()
	tree := filepath.Join(base, "source")
	output := filepath.Join(base, "archives")
	for _, dir := range []string{output, filepath.Join(tree, ".git"), filepath.Join(tree, ".svn"), filepath.Join(tree, "__MACOSX")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, tree, ".DS_Store", "ignore")
	writeFile(t, tree, ".hidden", "include")
	writeFile(t, tree, "document.txt", "keep this")
	writeFile(t, filepath.Join(tree, ".git"), "config", "ignore")
	writeFile(t, filepath.Join(tree, ".svn"), "entries", "ignore")
	writeFile(t, filepath.Join(tree, "__MACOSX"), "metadata", "ignore")
	info, err := os.Stat(tree)
	if err != nil {
		t.Fatal(err)
	}
	source := []LocalItem{{Path: tree, Info: info}}
	for _, omitRoot := range []bool{false, true} {
		name := fmt.Sprintf("saved-%v.7z", omitRoot)
		ctx := context.Background()
		created, err := CreateSevenZip(ctx, output, name, source, ZIPOptions{IgnoreTemporary: true, OmitRoot: omitRoot})
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(created.Destination)
		if err != nil {
			t.Fatal(err)
		}
		extracted, err := ExtractArchive(ctx, LocalItem{Path: created.Destination, Info: info}, name+"-contents", nil)
		if err != nil {
			t.Fatal(err)
		}
		result := extracted.Destination
		if !omitRoot {
			result = filepath.Join(result, "source")
		}
		assertFile(t, filepath.Join(result, "document.txt"), "keep this")
		assertFile(t, filepath.Join(result, ".hidden"), "include")
		for _, ignored := range []string{".DS_Store", ".git", ".svn", "__MACOSX"} {
			assertMissing(t, filepath.Join(result, ignored))
		}
		if _, err := CreateSevenZip(ctx, output, name, source, ZIPOptions{}); !os.IsExist(err) {
			t.Fatalf("collision at configured destination: %v", err)
		}
	}
	assertFile(t, filepath.Join(tree, "document.txt"), "keep this")
	assertNoStage(t, output)
}

func TestSevenZipLiteralSourceNames(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not allow wildcard characters in file names")
	}
	if _, err := sevenZip(); err != nil {
		t.Skip(err)
	}
	base := t.TempDir()
	name := "literal*.txt"
	path := filepath.Join(base, name)
	writeFile(t, base, name, "selected")
	writeFile(t, base, "literal-other.txt", "unselected")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	inputs := []LocalItem{{Path: path, Info: info}}
	if _, err := CreateSevenZip(ctx, base, "filtered.7z", inputs, ZIPOptions{IgnoreTemporary: true}); err == nil {
		t.Fatal("filters must not expand a literal wildcard in the selection")
	}
	assertMissing(t, filepath.Join(base, "filtered.7z"))
	result, err := CreateSevenZip(ctx, base, "literal.7z", inputs, ZIPOptions{})
	if err != nil {
		t.Fatal(err)
	}
	info, err = os.Stat(result.Destination)
	if err != nil {
		t.Fatal(err)
	}
	items, err := ListArchive(ctx, LocalItem{Path: result.Destination, Info: info})
	if err != nil || len(items) != 1 || items[0].Name != name {
		t.Fatalf("archived items = %+v, %v", items, err)
	}
	assertFile(t, path, "selected")
	assertFile(t, filepath.Join(base, "literal-other.txt"), "unselected")
	assertNoStage(t, base)
}

func TestEncryptedSplitArchiveProtection(t *testing.T) {
	if _, err := sevenZip(); err != nil {
		t.Skip(err)
	}
	for _, format := range []string{"7z", "zip"} {
		t.Run(format, func(t *testing.T) { testEncryptedSplitArchive(t, format) })
	}
}

func TestArchivePasswordRequired(t *testing.T) {
	if _, err := sevenZip(); err != nil {
		t.Skip(err)
	}
	for _, format := range []string{"zip", "7z"} {
		t.Run(format, func(t *testing.T) {
			base := t.TempDir()
			contentPath := filepath.Join(base, "example.txt")
			writeFile(t, base, "example.txt", "secret fixture content")
			info, err := os.Stat(contentPath)
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			created, err := CreateSevenZip(ctx, base, "input."+format, []LocalItem{{Path: contentPath, Info: info}}, ZIPOptions{Password: "fixture-password"})
			if err != nil {
				t.Fatal(err)
			}
			info, err = os.Stat(created.Destination)
			if err != nil {
				t.Fatal(err)
			}
			source := LocalItem{Path: created.Destination, Info: info}
			if _, err := ListProtectedArchive(ctx, source, ""); format == "7z" && !errors.Is(err, ErrArchivePassword) || format == "zip" && err != nil {
				t.Fatalf("unexpected catalog result: %v", err)
			}
			for _, password := range []string{"", "wrong"} {
				if _, err := ExtractProtectedArchive(ctx, source, "output", nil, password); !errors.Is(err, ErrArchivePassword) {
					t.Fatalf("missing password error classification: %v", err)
				}
				assertMissing(t, filepath.Join(base, "output"))
				if stages, err := filepath.Glob(filepath.Join(base, ".xfolder-extract-*")); err != nil || len(stages) != 0 {
					t.Fatalf("unexpected extraction stages: %v, %v", stages, err)
				}
			}
			if _, err := ExtractProtectedArchive(ctx, source, "output", nil, "fixture-password"); err != nil {
				t.Fatal(err)
			}
			if _, err := ExtractArchive(ctx, source, "output", nil); !os.IsExist(err) {
				t.Fatalf("same-name output should fail before trying saved passwords: %v", err)
			}
			assertFile(t, filepath.Join(base, "output", "example.txt"), "secret fixture content")
			assertFile(t, contentPath, "secret fixture content")
		})
	}
}

func testEncryptedSplitArchive(t *testing.T, format string) {
	t.Helper()
	dir := t.TempDir()
	source := filepath.Join(dir, "source.data")
	data := make([]byte, 2<<20)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, data, 0o600); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(source)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	password := "archive-fixture"
	name := "sample." + format
	result, err := CreateSevenZip(ctx, dir, name, []LocalItem{{Path: source, Info: info}}, ZIPOptions{Password: password, VolumeMiB: 1})
	if err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(result.Destination, name+".001")
	second := filepath.Join(result.Destination, name+".002")
	if _, err := os.Stat(second); err != nil {
		t.Fatal(err)
	}
	info, err = os.Lstat(first)
	if err != nil {
		t.Fatal(err)
	}
	archive := LocalItem{Path: first, Info: info}
	if _, err := ExtractProtectedArchive(ctx, archive, "bad-secret", nil, "wrong"); err == nil {
		t.Fatal("wrong password was accepted")
	}
	assertMissing(t, filepath.Join(result.Destination, "bad-secret"))
	extracted, err := ExtractProtectedArchive(ctx, archive, "output", nil, password)
	if err != nil {
		t.Fatal(err)
	}
	if !extracted.Split {
		t.Fatal("split archive was not reported as split")
	}
	actual, err := os.ReadFile(filepath.Join(extracted.Destination, "source.data"))
	if err != nil || !bytes.Equal(actual, data) {
		t.Fatalf("wrong archive bytes: %d %v", len(actual), err)
	}
	if err := os.Rename(second, second+".hidden"); err != nil {
		t.Fatal(err)
	}
	if _, err := ExtractProtectedArchive(ctx, archive, "missing-volume", nil, password); err == nil {
		t.Fatal("accepted an archive with a missing volume")
	}
	assertMissing(t, filepath.Join(result.Destination, "missing-volume"))
	assertFile(t, source, string(data))
	assertNoStage(t, result.Destination)
}

func BenchmarkSevenZipLargeCatalog(b *testing.B) {
	if _, err := sevenZip(); err != nil {
		b.Skip(err)
	}
	path := filepath.Join(b.TempDir(), "catalog.zip")
	file, err := os.Create(path)
	if err != nil {
		b.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for index := range 12000 {
		if _, err := writer.Create(fmt.Sprintf("folder/item-%06d.txt", index)); err != nil {
			b.Fatal(err)
		}
	}
	if err := errors.Join(writer.Close(), file.Close()); err != nil {
		b.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		items, err := listSevenZip(context.Background(), LocalItem{Path: path, Info: info}, "")
		if err != nil || len(items) != 12000 {
			b.Fatalf("catalog: %d, %v", len(items), err)
		}
	}
}
