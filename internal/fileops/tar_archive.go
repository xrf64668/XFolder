package fileops

import (
	"archive/tar"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
)

func ListArchive(ctx context.Context, source LocalItem) ([]ArchiveItem, error) {
	return ListProtectedArchive(ctx, source, "")
}

// PreviewArchive stops after one extra member so the UI can indicate truncation
// without decompressing a multi-gigabyte tar stream just to display its prefix.
func PreviewArchive(ctx context.Context, source LocalItem, limit int) ([]ArchiveItem, error) {
	limit = max(1, limit)
	lower := strings.ToLower(source.Path)
	if sevenZipFormat(source.Path) || strings.HasSuffix(lower, ".zip") {
		return ListArchive(ctx, source)
	}
	stop := errors.New("preview complete")
	items := make([]ArchiveItem, 0)
	err := walkArchive(ctx, source, func(item ArchiveItem, _ io.Reader) error {
		items = append(items, item)
		if len(items) > limit {
			return stop
		}
		return nil
	})
	if errors.Is(err, stop) || (errors.Is(err, context.DeadlineExceeded) && len(items) > 0) {
		if len(items) > limit {
			items = items[:limit]
		}
		items[len(items)-1].Truncated = true
		return items, nil
	}
	return items, err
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
	return ExtractArchiveTo(ctx, source, ArchiveDestination{Folder: &output}, selection, password)
}

func ExtractArchiveHere(ctx context.Context, source LocalItem, password string) (Result, error) {
	extracted, err := ExtractArchiveTo(ctx, source, ArchiveDestination{}, nil, password)
	return extracted.Result, err
}

func ExtractArchiveToDirectory(ctx context.Context, source LocalItem, directory string, password string) (Result, error) {
	if !filepath.IsAbs(directory) {
		return Result{}, errors.New("archive destination must be an absolute directory")
	}
	extracted, err := ExtractArchiveTo(ctx, source, ArchiveDestination{Directory: directory}, nil, password)
	return extracted.Result, err
}

func ExtractArchiveTo(ctx context.Context, source LocalItem, dest ArchiveDestination, selection []string, password string) (ArchiveExtraction, error) {
	if dest.Directory == "" {
		dest.Directory = filepath.Dir(source.Path)
	} else if !filepath.IsAbs(dest.Directory) {
		return ArchiveExtraction{}, errors.New("archive destination must be an absolute directory")
	}
	if password != "" || sevenZipFormat(source.Path) {
		return extractSevenZip(ctx, source, dest, selection, password)
	}
	if strings.HasSuffix(strings.ToLower(source.Path), ".zip") {
		result, err := extractZIP(ctx, source, dest, selection)
		return ArchiveExtraction{Result: result}, err
	}
	skipped := 0
	result, err := unpackArchive(ctx, source, dest, func(root *os.Root) error {
		var links []ArchiveItem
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
				switch item.Kind {
				case "symlink", "hardlink":
					// All destination parents must be real directories before
					// creating any links, including for link-only subtrees.
					if err := root.MkdirAll(filepath.Dir(filepath.FromSlash(item.Name)), 0700); err != nil {
						return err
					}
					links = append(links, item)
				case "special":
					skipped++
				default:
					return extractArchiveItem(ctx, root, item, input)
				}
			}
			return nil
		}); err != nil {
			return err
		}
		if len(found) != len(selected) {
			return errors.New("archive selection changed")
		}
		// Resolve forward references after regular files have been written.
		// Bound retries for cycles and long chains in untrusted archives.
		for pass := 0; len(links) > 0 && pass < 8; pass++ {
			pending := links[:0]
			for _, link := range links {
				if err := ctx.Err(); err != nil {
					return err
				}
				err := extractTarLink(root, link)
				switch {
				case err == nil:
				case errors.Is(err, os.ErrNotExist):
					pending = append(pending, link)
				case errors.Is(err, os.ErrInvalid), errors.Is(err, os.ErrPermission), errors.Is(err, errors.ErrUnsupported):
					skipped++
				default:
					return fmt.Errorf("无法还原链接 %q: %w", link.Name, err)
				}
			}
			resolved := len(pending) < len(links)
			links = pending
			if !resolved {
				break
			}
		}
		skipped += len(links)
		return nil
	})
	result.Skipped = skipped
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
		if seen[name] {
			return fmt.Errorf("duplicate archive item %q", name)
		}
		seen[name] = true
		item := ArchiveItem{Name: name, Directory: entry.Typeflag == tar.TypeDir, Size: uint64(entry.Size)}
		switch entry.Typeflag {
		case tar.TypeReg, tar.TypeRegA, tar.TypeDir:
		case tar.TypeSymlink:
			item.Kind, item.LinkTarget = "symlink", entry.Linkname
		case tar.TypeLink:
			item.Kind, item.LinkTarget = "hardlink", entry.Linkname
		case tar.TypeBlock, tar.TypeChar, tar.TypeFifo:
			item.Kind = "special"
		default:
			return fmt.Errorf("unsupported archive item %q", entry.Name)
		}
		if err := handle(item, reader); err != nil {
			return err
		}
	}
}

// Only link to existing extracted entries. Absolute paths in a filesystem
// archive refer to its own root, never the host's filesystem.
func extractTarLink(root *os.Root, item ArchiveItem) error {
	target := item.LinkTarget
	if target == "" || strings.ContainsAny(target, "\\:") {
		return os.ErrInvalid
	}
	if path.IsAbs(target) {
		target = strings.TrimPrefix(path.Clean(target), "/")
	} else if item.Kind == "symlink" {
		target = path.Join(path.Dir(item.Name), target)
	} else {
		target = path.Clean(target)
	}
	if err := validateArchiveName(target); err != nil {
		return os.ErrInvalid
	}
	dst, err := filepath.Localize(item.Name)
	if err != nil {
		return err
	}
	src, err := filepath.Localize(target)
	if err != nil {
		return err
	}
	info, err := root.Lstat(src)
	if err != nil {
		return err
	}
	if item.Kind == "hardlink" {
		if !info.Mode().IsRegular() {
			return os.ErrInvalid
		}
		return root.Link(src, dst)
	}
	relative, err := filepath.Rel(filepath.Dir(dst), src)
	if err != nil {
		return err
	}
	return root.Symlink(relative, dst)
}
