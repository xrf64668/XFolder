package fileops

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

var ErrArchivePassword = errors.New("archive password is required or incorrect")

type ArchiveItem struct {
	Name       string `json:"name"`
	Directory  bool   `json:"directory"`
	Size       uint64 `json:"size"`
	Truncated  bool   `json:"truncated,omitempty"`
	Kind       string `json:"kind,omitempty"`
	LinkTarget string `json:"linkTarget,omitempty"`
}

type ArchiveExtraction struct {
	Result
	Split bool
}

type LocalItem struct {
	Path string
	Info fs.FileInfo
}

type ZIPOptions struct {
	Password        string `json:"password"`
	VolumeMiB       int    `json:"volumeMiB"`
	IgnoreHidden    bool   `json:"ignoreHidden"`
	IgnoreTemporary bool   `json:"ignoreTemporary"`
	OmitRoot        bool   `json:"omitRoot"`
}

func inspectZIP(pathname string, expected fs.FileInfo) (*os.File, []*zip.File, []ArchiveItem, error) {
	file, err := os.Open(pathname)
	if err != nil {
		return nil, nil, nil, err
	}
	ok := false
	defer func() {
		if !ok {
			file.Close()
		}
	}()
	info, err := file.Stat()
	if err != nil {
		return nil, nil, nil, err
	}
	if !info.Mode().IsRegular() || !unchanged(expected, info) {
		return nil, nil, nil, ErrSourceChanged
	}
	reader, err := zip.NewReader(file, info.Size())
	if err != nil {
		return nil, nil, nil, err
	}
	items := make([]ArchiveItem, 0, len(reader.File))
	seen := make(map[string]bool, len(reader.File))
	for _, entry := range reader.File {
		name := strings.TrimSuffix(entry.Name, "/")
		if err := validateArchiveName(name); err != nil {
			return nil, nil, nil, err
		}
		mode := entry.Mode()
		if seen[name] || (!mode.IsRegular() && !mode.IsDir()) {
			return nil, nil, nil, fmt.Errorf("unsupported or duplicate archive item %q", name)
		}
		seen[name] = true
		items = append(items, ArchiveItem{Name: name, Directory: mode.IsDir(), Size: entry.UncompressedSize64})
	}
	ok = true
	return file, reader.File, items, nil
}

func validateArchiveName(name string) error {
	if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:") {
		return fmt.Errorf("invalid archive item %q", name)
	}
	for _, segment := range strings.Split(name, "/") {
		if err := validateName(segment); err != nil {
			return err
		}
	}
	return nil
}

func ListZIP(source LocalItem) ([]ArchiveItem, error) {
	file, _, items, err := inspectZIP(source.Path, source.Info)
	if err != nil {
		return nil, err
	}
	return items, file.Close()
}

func ExtractZIP(ctx context.Context, source LocalItem, output string, selection []string) (Result, error) {
	return extractZIP(ctx, source, filepath.Dir(source.Path), &output, selection)
}

func extractZIP(ctx context.Context, source LocalItem, directory string, output *string, selection []string) (Result, error) {
	file, entries, items, err := inspectZIP(source.Path, source.Info)
	if err != nil {
		return Result{}, err
	}
	defer file.Close()
	selected := make(map[string]bool, len(selection))
	found := make(map[string]bool, len(selection))
	for _, name := range selection {
		selected[name] = true
	}
	for _, item := range items {
		if selected[item.Name] {
			found[item.Name] = true
		}
	}
	if len(found) != len(selected) {
		return Result{}, errors.New("archive selection changed")
	}
	return unpackArchive(ctx, directory, output, func(root *os.Root) error {
		for index, item := range items {
			if err := ctx.Err(); err != nil {
				return err
			}
			if len(selected) > 0 && !containsArchiveItem(item.Name, selected) {
				continue
			}
			if item.Directory {
				if err := extractArchiveItem(ctx, root, item, nil); err != nil {
					return err
				}
				continue
			}
			if entries[index].Flags&1 != 0 {
				return ErrArchivePassword
			}
			input, err := entries[index].Open()
			if err != nil {
				return err
			}
			if err := errors.Join(extractArchiveItem(ctx, root, item, input), input.Close()); err != nil {
				return err
			}
		}
		return nil
	})
}

func unpackArchive(ctx context.Context, directory string, output *string, extract func(*os.Root) error) (result Result, operationErr error) {
	destination := directory
	if output != nil {
		if err := validateName(*output); err != nil {
			return result, err
		}
		destination = filepath.Join(directory, *output)
		if err := requireVacant(destination); err != nil {
			return result, err
		}
	}
	stage, err := os.MkdirTemp(directory, ".xfolder-extract-")
	if err != nil {
		return result, err
	}
	info, err := os.Lstat(stage)
	if err != nil {
		return Result{StagePath: stage}, err
	}
	published := false
	defer func() {
		if !published {
			if err := removeStage(stage, info); err != nil {
				result.StagePath = stage
				operationErr = errors.Join(operationErr, fmt.Errorf("could not clean temporary extraction at %s: %w", stage, err))
			}
		}
	}()
	root, err := os.OpenRoot(stage)
	if err != nil {
		return result, err
	}
	if err := errors.Join(extract(root), root.Close()); err != nil {
		return result, err
	}
	current, err := os.Lstat(stage)
	if err != nil {
		return result, err
	}
	if !current.IsDir() || !os.SameFile(info, current) {
		return result, errors.New("temporary directory was replaced")
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if output == nil {
		if err := publishArchiveContents(ctx, stage, directory); err != nil {
			return result, err
		}
		return Result{Destination: directory}, nil
	}
	if err := renameExclusive(stage, destination); err != nil {
		return result, err
	}
	published = true
	return Result{Destination: destination}, nil
}

func publishArchiveContents(ctx context.Context, stage, directory string) (operationErr error) {
	entries, err := os.ReadDir(stage)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := requireVacant(filepath.Join(directory, entry.Name())); err != nil {
			return err
		}
	}

	published := make([]fs.FileInfo, 0, len(entries))
	defer func() {
		if operationErr == nil {
			return
		}
		for i := len(published) - 1; i >= 0; i-- {
			item := published[i]
			path := filepath.Join(directory, item.Name())
			info, err := os.Lstat(path)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err == nil && !unchanged(item, info) {
				err = ErrSourceChanged
			}
			if err == nil {
				err = renameExclusive(path, filepath.Join(stage, item.Name()))
			}
			if err != nil {
				operationErr = errors.Join(operationErr, fmt.Errorf("could not roll back extracted item %s: %w", path, err))
			}
		}
	}()
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		name := entry.Name()
		if err := renameExclusive(filepath.Join(stage, name), filepath.Join(directory, name)); err != nil {
			return err
		}
		published = append(published, info)
	}
	return nil
}

func containsArchiveItem(name string, selected map[string]bool) bool {
	for name != "." {
		if selected[name] {
			return true
		}
		name = path.Dir(name)
	}
	return false
}

func extractArchiveItem(ctx context.Context, root *os.Root, item ArchiveItem, input io.Reader) error {
	name, err := filepath.Localize(item.Name)
	if err != nil {
		return err
	}
	if item.Directory {
		return root.MkdirAll(name, 0700)
	}
	if err := root.MkdirAll(filepath.Dir(name), 0700); err != nil {
		return err
	}
	output, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(output, cancellableReader{ctx: ctx, input: input})
	if err == nil {
		err = output.Sync()
	}
	return errors.Join(err, output.Close())
}

func CreateZIP(ctx context.Context, directory, name string, sources []LocalItem, options ZIPOptions) (Result, error) {
	if err := validateName(name); err != nil {
		return Result{}, err
	}
	if len(sources) == 0 {
		return Result{}, errors.New("select items to archive")
	}
	if options.OmitRoot && (len(sources) != 1 || !sources[0].Info.IsDir()) {
		return Result{}, errors.New("omitting the root requires one selected folder")
	}
	destination := filepath.Join(directory, name)
	if err := requireVacant(destination); err != nil {
		return Result{}, err
	}
	return publishFile(ctx, destination, func(file *os.File) error {
		writer := zip.NewWriter(file)
		var err error
		for _, source := range sources {
			err = zipLocalItem(ctx, writer, source, options)
			if err != nil {
				break
			}
		}
		return errors.Join(err, writer.Close())
	})
}

func zipLocalItem(ctx context.Context, writer *zip.Writer, source LocalItem, options ZIPOptions) error {
	base := filepath.Dir(source.Path)
	if options.OmitRoot {
		base = source.Path
	}
	return filepath.WalkDir(source.Path, func(current string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if current == source.Path && !unchanged(source.Info, info) {
			return ErrSourceChanged
		}
		if current == source.Path && options.OmitRoot {
			return nil
		}
		if current != source.Path && (options.IgnoreHidden && strings.HasPrefix(entry.Name(), ".") ||
			options.IgnoreTemporary && (entry.Name() == ".DS_Store" || entry.Name() == "__MACOSX" || entry.Name() == ".git" || entry.Name() == ".svn")) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported archive source %q", current)
		}
		relative, err := filepath.Rel(base, current)
		if err != nil {
			return err
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(relative)
		if strings.ContainsAny(header.Name, "\\:") {
			return fmt.Errorf("unsupported archive name %q", header.Name)
		}
		if info.IsDir() {
			header.Name += "/"
			_, err = writer.CreateHeader(header)
			return err
		}
		header.Method = zip.Deflate
		part, err := writer.CreateHeader(header)
		if err != nil {
			return err
		}
		input, err := os.Open(current)
		if err != nil {
			return err
		}
		defer input.Close()
		opened, err := input.Stat()
		if err != nil {
			return err
		}
		if !unchanged(info, opened) {
			return ErrSourceChanged
		}
		written, err := io.Copy(part, cancellableReader{ctx: ctx, input: input})
		if err != nil {
			return err
		}
		final, err := os.Lstat(current)
		if err != nil {
			return err
		}
		if written != info.Size() || !unchanged(info, final) {
			return ErrSourceChanged
		}
		return nil
	})
}
