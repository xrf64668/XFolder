package fileops

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

func sevenZip() (string, error) {
	candidates := []string{"7zz", "7z", "/opt/homebrew/bin/7zz", "/opt/homebrew/bin/7z", "/usr/local/bin/7z"}
	if filepath.Separator == '\\' {
		for _, variable := range []string{"ProgramW6432", "ProgramFiles", "ProgramFiles(x86)"} {
			if directory := os.Getenv(variable); filepath.IsAbs(directory) {
				candidates = append(candidates, filepath.Join(directory, "7-Zip", "7z.exe"))
			}
		}
	}
	for _, name := range candidates {
		if program, err := exec.LookPath(name); err == nil && filepath.IsAbs(program) {
			return program, nil
		}
	}
	return "", errors.New("7-Zip is required for this archive format")
}

func sevenZipFormat(name string) bool {
	if strings.HasSuffix(strings.ToLower(name), ".7z.001") || strings.HasSuffix(strings.ToLower(name), ".zip.001") {
		return true
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".7z", ".rar", ".ar", ".deb", ".rpm", ".cab", ".cpio", ".iso", ".xar", ".wim", ".lha", ".lzh":
		return true
	}
	return false
}

func checkArchiveSource(source LocalItem) error {
	info, err := os.Lstat(source.Path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !unchanged(source.Info, info) {
		return ErrSourceChanged
	}
	return nil
}

func readSevenZipCatalog(ctx context.Context, source LocalItem, password string) ([]ArchiveItem, bool, error) {
	if err := ValidateArchivePassword(password); err != nil {
		return nil, false, err
	}
	if err := checkArchiveSource(source); err != nil {
		return nil, false, err
	}
	program, err := sevenZip()
	if err != nil {
		return nil, false, err
	}
	cmd := exec.CommandContext(ctx, program, "l", "-slt", "-sccUTF-8", "--", source.Path)
	var diagnostics archiveDiagnostics
	cmd.Stderr = &diagnostics
	// 7-Zip treats EOF at the password prompt as cancellation.
	cmd.Stdin = strings.NewReader(password + "\n")
	output, err := cmd.StdoutPipe()
	if err != nil {
		return nil, false, err
	}
	if err := cmd.Start(); err != nil {
		return nil, false, err
	}
	const maxCatalogSize = 32 << 20
	stream := &io.LimitedReader{R: output, N: maxCatalogSize + 1}
	items, split, parseErr := parseSevenZipCatalog(stream)
	if parseErr != nil {
		// Drain the bounded output before waiting, so native password diagnostics remain available.
		_, _ = io.Copy(io.Discard, stream)
	}
	if stream.N == 0 {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, false, errors.New("archive catalog exceeds its size limit")
	}
	if err := cmd.Wait(); err != nil {
		return nil, false, fmt.Errorf("7-Zip could not read the archive: %w", diagnostics.failure(ctx, err))
	}
	if parseErr != nil {
		return nil, false, parseErr
	}
	if err := checkArchiveSource(source); err != nil {
		return nil, false, err
	}
	return items, split, nil
}

func listSevenZip(ctx context.Context, source LocalItem, password string) ([]ArchiveItem, error) {
	items, _, err := readSevenZipCatalog(ctx, source, password)
	return items, err
}

func splitCatalogHeader(line string) bool {
	key, value, _ := strings.Cut(strings.TrimSpace(line), " = ")
	switch key {
	case "Type":
		return strings.EqualFold(value, "split")
	case "Volumes":
		return value != "1"
	case "Characteristics":
		for _, flag := range strings.Fields(strings.ToLower(value)) {
			if flag == "volume" || flag == "multivolume" {
				return true
			}
		}
	}
	return false
}

type archiveDiagnostics struct {
	data []byte
}

func (d *archiveDiagnostics) Write(data []byte) (int, error) {
	const limit = 4096
	d.data = append(d.data, data[:min(len(data), limit-len(d.data))]...)
	return len(data), nil
}

func (d *archiveDiagnostics) failure(ctx context.Context, fallback error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for _, line := range strings.Split(string(d.data), "\n") {
		line = strings.TrimSpace(line)
		for _, message := range []string{
			"Can not open encrypted archive. Wrong password?",
			"Cannot open encrypted archive. Wrong password?",
			"Headers Error in encrypted archive. Wrong password?",
		} {
			if line == message || strings.HasPrefix(line, "ERROR: ") && strings.HasSuffix(line, ": "+message) {
				return ErrArchivePassword
			}
		}
		if message, ok := strings.CutPrefix(line, "ERROR: "); ok {
			kind, _, _ := strings.Cut(message, " : ")
			switch kind {
			case "Wrong password", "CRC Failed in encrypted file. Wrong password?", "Data Error in encrypted file. Wrong password?":
				return ErrArchivePassword
			}
		}
	}
	return fallback
}

func parseSevenZipCatalog(input io.Reader) ([]ArchiveItem, bool, error) {
	result := make([]ArchiveItem, 0)
	scanner := bufio.NewScanner(input)
	entry := make(map[string]string)
	seen := make(map[string]bool)
	found, split := false, false
	flush := func() error {
		if len(entry) == 0 {
			return nil
		}
		name := strings.TrimSuffix(strings.ReplaceAll(entry["Path"], `\`, "/"), "/")
		if err := validateArchiveName(name); err != nil {
			return err
		}
		if seen[name] || entry["Symbolic Link"] != "" || entry["Hard Link"] != "" {
			return fmt.Errorf("unsupported or duplicate archive item %q", name)
		}
		mode := strings.Fields(entry["Attributes"] + " " + entry["Mode"])
		for _, attr := range mode {
			if len(attr) == 10 && strings.ContainsRune("lcbps", rune(attr[0])) {
				return fmt.Errorf("unsupported archive item %q", name)
			}
		}
		directory := entry["Folder"] == "+" || strings.HasPrefix(entry["Attributes"], "D") || strings.HasPrefix(entry["Mode"], "d")
		size, err := strconv.ParseUint(entry["Size"], 10, 64)
		if err != nil {
			return fmt.Errorf("invalid archive item size for %q", name)
		}
		seen[name] = true
		result = append(result, ArchiveItem{Name: name, Directory: directory, Size: size})
		clear(entry)
		return nil
	}
	for scanner.Scan() {
		line := scanner.Text()
		if !found {
			found = line == "----------"
			split = split || splitCatalogHeader(line)
			continue
		}
		if line == "" {
			if err := flush(); err != nil {
				return nil, false, err
			}
			continue
		}
		key, value, ok := strings.Cut(line, " = ")
		if !ok || key == "" {
			return nil, false, errors.New("unsupported 7-Zip catalog structure")
		}
		if _, exists := entry[key]; exists {
			return nil, false, errors.New("duplicate 7-Zip catalog field")
		}
		entry[key] = value
	}
	if err := scanner.Err(); err != nil {
		return nil, false, err
	}
	if !found {
		return nil, false, errors.New("7-Zip did not return an archive catalog")
	}
	if err := flush(); err != nil {
		return nil, false, err
	}
	return result, split, nil
}

func extractSevenZip(ctx context.Context, source LocalItem, directory string, output *string, selection []string, password string) (ArchiveExtraction, error) {
	if output != nil {
		if err := validateName(*output); err != nil {
			return ArchiveExtraction{}, err
		}
		if err := requireVacant(filepath.Join(directory, *output)); err != nil {
			return ArchiveExtraction{}, err
		}
	}
	items, split, err := readSevenZipCatalog(ctx, source, password)
	if err != nil {
		return ArchiveExtraction{}, err
	}
	selected := make(map[string]bool, len(selection))
	for _, name := range selection {
		selected[name] = true
	}
	known := 0
	for _, item := range items {
		if selected[item.Name] {
			known++
		}
	}
	if known != len(selected) {
		return ArchiveExtraction{}, errors.New("archive selection changed")
	}
	program, err := sevenZip()
	if err != nil {
		return ArchiveExtraction{}, err
	}
	result, err := unpackArchive(ctx, directory, output, func(root *os.Root) error {
		for _, item := range items {
			if len(selected) != 0 && !containsArchiveItem(item.Name, selected) {
				continue
			}
			if item.Directory {
				if err := extractArchiveItem(ctx, root, item, nil); err != nil {
					return err
				}
				continue
			}
			if err := checkArchiveSource(source); err != nil {
				return err
			}
			cmd := exec.CommandContext(ctx, program, "x", "-so", "-bd", "-bso0", "-bse2", "-sccUTF-8", "-spd", "-ssc", "-i!"+item.Name, "--", source.Path)
			var diagnostics archiveDiagnostics
			cmd.Stderr = &diagnostics
			cmd.Stdin = strings.NewReader(password + "\n")
			stream, err := cmd.StdoutPipe()
			if err != nil {
				return err
			}
			if err := cmd.Start(); err != nil {
				return err
			}
			if err := extractArchiveItem(ctx, root, item, stream); err != nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
				return err
			}
			if err := cmd.Wait(); err != nil {
				return fmt.Errorf("7-Zip could not extract %s: %w", item.Name, diagnostics.failure(ctx, err))
			}
			info, err := root.Stat(filepath.FromSlash(item.Name))
			if err != nil || uint64(info.Size()) != item.Size {
				return fmt.Errorf("extracted size differs for %s", item.Name)
			}
		}
		return checkArchiveSource(source)
	})
	return ArchiveExtraction{Result: result, Split: split}, err
}

func CreateSevenZip(ctx context.Context, directory, name string, sources []LocalItem, options ZIPOptions) (result Result, operationErr error) {
	if err := ValidateArchivePassword(options.Password); err != nil {
		return result, err
	}
	if options.VolumeMiB < 0 || options.VolumeMiB > 4096 {
		return result, errors.New("volume size must be in the 1–4096 MiB range or zero")
	}
	if err := validateName(name); err != nil {
		return result, err
	}
	if len(sources) == 0 || options.OmitRoot && (len(sources) != 1 || !sources[0].Info.IsDir()) {
		return result, errors.New("select archive items or one folder when omitting its root")
	}
	destination := filepath.Join(directory, name)
	if options.VolumeMiB > 0 {
		destination += "-volumes"
	}
	if err := requireVacant(destination); err != nil {
		return result, err
	}
	program, err := sevenZip()
	if err != nil {
		return result, err
	}
	stage, err := os.MkdirTemp(directory, ".xfolder-archive-")
	if err != nil {
		return result, err
	}
	stageInfo, err := os.Lstat(stage)
	if err != nil {
		return Result{StagePath: stage}, err
	}
	publishedStage := false
	defer func() {
		if publishedStage {
			return
		}
		if err := removeStage(stage, stageInfo); err != nil {
			result.StagePath = stage
			operationErr = errors.Join(operationErr, err)
		}
	}()
	packagePath := filepath.Join(stage, name)
	work := filepath.Dir(sources[0].Path)
	kind := "7z"
	if strings.EqualFold(filepath.Ext(name), ".zip") {
		kind = "zip"
	}
	args := []string{"a", "-t" + kind, "-bd", "-sccUTF-8", "-snl", "-snh"}
	literalNames := !options.IgnoreHidden && !options.IgnoreTemporary
	if literalNames {
		args = append(args, "-spd")
	}
	if options.Password != "" {
		args = append(args, "-p")
		if kind == "7z" {
			args = append(args, "-mhe=on")
		} else {
			args = append(args, "-mem=AES256")
		}
	}
	if options.VolumeMiB > 0 {
		args = append(args, "-v"+strconv.Itoa(options.VolumeMiB)+"m")
	}
	if options.IgnoreTemporary {
		args = append(args, "-xr!.DS_Store", "-xr!__MACOSX", "-xr!.git", "-xr!.svn", "-xr!*.tmp", "-xr!*.swp", "-xr!*~")
	}
	if options.IgnoreHidden {
		args = append(args, "-xr!.*")
	}
	args = append(args, "--", packagePath)
	if options.OmitRoot {
		work = sources[0].Path
		entries, err := os.ReadDir(work)
		if err != nil {
			return result, err
		}
		for _, entry := range entries {
			if !literalNames && strings.ContainsAny(entry.Name(), "*?") {
				return result, fmt.Errorf("7-Zip cannot apply filters to a literal wildcard name: %q", entry.Name())
			}
			args = append(args, "."+string(filepath.Separator)+entry.Name())
		}
		if len(entries) == 0 {
			return result, errors.New("selected archive folder is empty")
		}
	} else {
		for _, source := range sources {
			if filepath.Dir(source.Path) != work {
				return result, errors.New("7-Zip sources must share a directory")
			}
			name := filepath.Base(source.Path)
			if !literalNames && strings.ContainsAny(name, "*?") {
				return result, fmt.Errorf("7-Zip cannot apply filters to a literal wildcard name: %q", name)
			}
			args = append(args, "."+string(filepath.Separator)+name)
		}
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = work
	if options.Password != "" {
		cmd.Stdin = strings.NewReader(options.Password + "\n" + options.Password + "\n")
	}
	if err := cmd.Run(); err != nil {
		return result, fmt.Errorf("7-Zip creation failed: %w", err)
	}
	for _, source := range sources {
		current, err := os.Lstat(source.Path)
		if err != nil || !unchanged(source.Info, current) {
			return result, ErrSourceChanged
		}
	}
	first := packagePath
	if options.VolumeMiB > 0 {
		first += ".001"
	}
	info, err := os.Lstat(first)
	if err != nil {
		return result, err
	}
	if _, err := listSevenZip(ctx, LocalItem{Path: first, Info: info}, options.Password); err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	published := packagePath
	if options.VolumeMiB > 0 {
		published = stage
	}
	if err := renameExclusive(published, destination); err != nil {
		return result, err
	}
	publishedStage = published == stage
	return Result{Destination: destination}, nil
}

func ValidateArchivePassword(password string) error {
	if len(password) > 1024 || strings.ContainsAny(password, "\r\n\x00") {
		return errors.New("archive password contains unsupported characters")
	}
	return nil
}
