package fileops

import (
	"archive/tar"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func ListArchive(ctx context.Context, source LocalItem) ([]ArchiveItem, error) {
	return ListProtectedArchive(ctx, source, "")
}

func ListProtectedArchive(ctx context.Context, source LocalItem, password string) ([]ArchiveItem, error) {
	if password != "" || sevenZipFormat(source.Path) {
		return listSevenZip(ctx, source, password)
	}
	if strings.HasSuffix(strings.ToLower(source.Path), ".zip") {
		return ListZIP(source)
	}
	items := make([]ArchiveItem, 0)
	err := walkArchive(ctx, source, func(item ArchiveItem, _ io.Reader) error {
		items = append(items, item)
		return nil
	})
	return items, err
}

func ExtractArchive(ctx context.Context, source LocalItem, output string, selection []string) (Result, error) {
	extracted, err := ExtractProtectedArchive(ctx, source, output, selection, "")
	return extracted.Result, err
}

func ExtractProtectedArchive(ctx context.Context, source LocalItem, output string, selection []string, password string) (ArchiveExtraction, error) {
	return extractProtectedArchive(ctx, source, filepath.Dir(source.Path), &output, selection, password)
}

func ExtractArchiveHere(ctx context.Context, source LocalItem, password string) (Result, error) {
	extracted, err := extractProtectedArchive(ctx, source, filepath.Dir(source.Path), nil, nil, password)
	return extracted.Result, err
}

func ExtractArchiveToDirectory(ctx context.Context, source LocalItem, directory string, password string) (Result, error) {
	if !filepath.IsAbs(directory) {
		return Result{}, errors.New("archive destination must be an absolute directory")
	}
	extracted, err := extractProtectedArchive(ctx, source, directory, nil, nil, password)
	return extracted.Result, err
}

func extractProtectedArchive(ctx context.Context, source LocalItem, directory string, output *string, selection []string, password string) (ArchiveExtraction, error) {
	if password != "" || sevenZipFormat(source.Path) {
		return extractSevenZip(ctx, source, directory, output, selection, password)
	}
	if strings.HasSuffix(strings.ToLower(source.Path), ".zip") {
		result, err := extractZIP(ctx, source, directory, output, selection)
		return ArchiveExtraction{Result: result}, err
	}
	result, err := unpackArchive(ctx, directory, output, func(root *os.Root) error {
		selected := make(map[string]bool, len(selection))
		found := make(map[string]bool, len(selection))
		for _, name := range selection {
			selected[name] = true
		}
		if err := walkArchive(ctx, source, func(item ArchiveItem, input io.Reader) error {
			if selected[item.Name] {
				found[item.Name] = true
			}
			if len(selected) == 0 || containsArchiveItem(item.Name, selected) {
				return extractArchiveItem(ctx, root, item, input)
			}
			return nil
		}); err != nil {
			return err
		}
		if len(found) != len(selected) {
			return errors.New("archive selection changed")
		}
		return nil
	})
	return ArchiveExtraction{Result: result}, err
}

func walkArchive(ctx context.Context, source LocalItem, handle func(ArchiveItem, io.Reader) error) error {
	file, err := os.Open(source.Path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !unchanged(source.Info, info) {
		return ErrSourceChanged
	}
	name := filepath.Base(source.Path)
	lower := strings.ToLower(name)
	var stream io.Reader = cancellableReader{ctx: ctx, input: file}
	isTar := false
	var wait func() error
	switch {
	case strings.HasSuffix(lower, ".tar"):
		isTar = true
	case strings.HasSuffix(lower, ".gz"), strings.HasSuffix(lower, ".tgz"):
		isTar = strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz")
		reader, err := gzip.NewReader(stream)
		if err != nil {
			return err
		}
		defer reader.Close()
		stream = reader
	case strings.HasSuffix(lower, ".lz4"), strings.HasSuffix(lower, ".xz"), strings.HasSuffix(lower, ".lzma"),
		strings.HasSuffix(lower, ".zst"), strings.HasSuffix(lower, ".lz"), strings.HasSuffix(lower, ".z"):
		extension := filepath.Ext(lower)
		isTar = strings.HasSuffix(lower, ".tar"+extension)
		task, err := archiveDecoder(ctx, extension)
		if err != nil {
			return err
		}
		task.Stdin = file
		output, err := task.StdoutPipe()
		if err != nil {
			return err
		}
		if err := task.Start(); err != nil {
			return err
		}
		wait = task.Wait
		defer func() {
			if wait != nil {
				_ = task.Process.Kill()
				_ = task.Wait()
			}
		}()
		stream = output
	case strings.HasSuffix(lower, ".bz2"), strings.HasSuffix(lower, ".tbz2"), strings.HasSuffix(lower, ".tbz"):
		isTar = strings.HasSuffix(lower, ".tar.bz2") || strings.HasSuffix(lower, ".tbz2") || strings.HasSuffix(lower, ".tbz")
		stream = bzip2.NewReader(stream)
	default:
		return fmt.Errorf("unsupported archive format: %s", filepath.Ext(name))
	}
	if isTar {
		if err := walkTar(ctx, tar.NewReader(stream), handle); err != nil {
			return err
		}
	} else {
		name = strings.TrimSuffix(name, filepath.Ext(name))
		if err := validateArchiveName(name); err != nil {
			return err
		}
		if err := handle(ArchiveItem{Name: name}, stream); err != nil {
			return err
		}
	}
	if _, err := io.Copy(io.Discard, stream); err != nil {
		return err
	}
	if wait != nil {
		err := wait()
		wait = nil
		if err != nil {
			return fmt.Errorf("could not decode %s archive: %w", filepath.Ext(lower), err)
		}
	}
	current, err := os.Lstat(source.Path)
	if err != nil {
		return err
	}
	if !unchanged(info, current) {
		return ErrSourceChanged
	}
	return nil
}

func archiveDecoder(ctx context.Context, extension string) (*exec.Cmd, error) {
	commands := map[string]string{".lz4": "lz4", ".zst": "zstd", ".z": "gzip"}
	if command := commands[extension]; command != "" {
		for _, candidate := range []string{command, "/opt/homebrew/bin/" + command, "/usr/local/bin/" + command} {
			if program, err := exec.LookPath(candidate); err == nil && filepath.IsAbs(program) {
				return exec.CommandContext(ctx, program, "-dc"), nil
			}
		}
		return nil, fmt.Errorf("%s is required to read this archive format", command)
	}
	program, err := sevenZip()
	if err != nil {
		return nil, err
	}
	format := strings.TrimPrefix(extension, ".")
	if extension == ".lz" {
		format = "lzip"
	}
	return exec.CommandContext(ctx, program, "x", "-so", "-si", "-bd", "-bso0", "-bse2", "-t"+format), nil
}

func walkTar(ctx context.Context, reader *tar.Reader, handle func(ArchiveItem, io.Reader) error) error {
	seen := make(map[string]bool)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entry, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(strings.TrimPrefix(entry.Name, "./"), "/")
		if entry.Typeflag == tar.TypeDir && (name == "." || name == "" && entry.Name == "./") {
			continue
		}
		if err := validateArchiveName(name); err != nil {
			return err
		}
		mode := entry.FileInfo().Mode()
		if entry.Typeflag != tar.TypeReg && entry.Typeflag != tar.TypeRegA && entry.Typeflag != tar.TypeDir {
			return fmt.Errorf("unsupported archive item %q", entry.Name)
		}
		if seen[name] || mode&fs.ModeSymlink != 0 {
			return fmt.Errorf("unsupported or duplicate archive item %q", entry.Name)
		}
		seen[name] = true
		if err := handle(ArchiveItem{Name: name, Directory: mode.IsDir(), Size: uint64(entry.Size)}, reader); err != nil {
			return err
		}
	}
}
