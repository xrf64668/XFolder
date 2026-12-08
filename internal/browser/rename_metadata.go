package browser

import (
	"context"
	"encoding/json"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"xfolder/internal/fileops"
)

func renameMetadata(directory, file, pattern string, info os.FileInfo) map[string]string {
	values := make(map[string]string)
	if info.IsDir() {
		return values
	}
	path := filepath.Join(directory, file)
	if strings.Contains(pattern, "$width") || strings.Contains(pattern, "$height") {
		if config := ImageDimensions(path, info); config.Width != 0 && config.Height != 0 {
			values["$width"], values["$height"] = strconv.Itoa(config.Width), strconv.Itoa(config.Height)
		}
	}
	variables := renameVariable.FindAllString(pattern, -1)
	if slices.ContainsFunc(audioNameFields, func(field string) bool { return slices.Contains(variables, "$"+field) }) {
		for key, value := range readAudioLabels(path) {
			values["$"+key] = value
		}
	}
	return values
}

var audioNameFields = []string{"artist", "title", "album", "album_artist", "track", "disc", "genre", "composer", "date"}

func ImageDimensions(path string, info os.FileInfo) image.Config {
	input, err := os.Open(path)
	if err != nil {
		return image.Config{}
	}
	defer input.Close()
	stat, err := input.Stat()
	if err != nil || !stat.Mode().IsRegular() || !os.SameFile(info, stat) {
		return image.Config{}
	}
	config, _, err := image.DecodeConfig(io.LimitReader(input, 2<<20))
	if err != nil {
		return image.Config{}
	}
	return config
}

func readAudioLabels(path string) map[string]string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3", ".m4a", ".aac", ".aiff", ".flac", ".wav", ".ogg", ".opus", ".alac":
	default:
		return nil
	}
	var result struct {
		Format struct{ Tags map[string]string }
	}
	if err := ReadFFprobe(path, "format_tags="+strings.Join(audioNameFields, ","), &result); err != nil {
		return nil
	}
	normalized := make(map[string]string)
	for key, value := range result.Format.Tags {
		normalized[strings.ToLower(key)] = strings.NewReplacer("/", "-", "\\", "-", "\x00", "").Replace(value)
	}
	return normalized
}

func ReadFFprobe(path, entries string, result any) error {
	var program string
	for _, name := range []string{"ffprobe", "/opt/homebrew/bin/ffprobe", "/usr/local/bin/ffprobe"} {
		if resolved, err := exec.LookPath(name); err == nil && filepath.IsAbs(resolved) {
			program = resolved
			break
		}
	}
	if program == "" {
		return os.ErrNotExist
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, program, "-v", "error", "-protocol_whitelist", "file", "-show_entries", entries, "-of", "json", path)
	pipe, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	if err := command.Start(); err != nil {
		return err
	}
	const maxTags = 128 << 10
	data, readErr := io.ReadAll(io.LimitReader(pipe, maxTags+1))
	if readErr != nil || len(data) > maxTags {
		_ = command.Process.Kill()
		_ = command.Wait()
		return io.ErrShortBuffer
	}
	if err := command.Wait(); err != nil {
		return err
	}
	return json.Unmarshal(data, result)
}

func suffixRenameCollisions(directory string, items []fileops.RenameItem, pattern string) {
	if pattern == "" {
		pattern = " $n"
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return
	}
	occupied := make(map[string]bool, len(entries))
	selected := make(map[string]bool, len(items))
	for _, item := range items {
		if item.From != item.To {
			selected[item.From] = true
		}
	}
	for _, entry := range entries {
		if !selected[entry.Name()] {
			occupied[strings.ToLower(entry.Name())] = true
		}
	}
	for index, item := range items {
		if item.From == item.To {
			continue
		}
		extension := ""
		if item.Info != nil && !item.Info.IsDir() {
			extension = filepath.Ext(item.To)
			if extension == item.To {
				extension = ""
			}
		}
		stem := strings.TrimSuffix(item.To, extension)
		for suffix := 2; occupied[strings.ToLower(items[index].To)]; suffix++ {
			items[index].To = stem + strings.ReplaceAll(pattern, "$n", strconv.Itoa(suffix)) + extension
		}
		occupied[strings.ToLower(items[index].To)] = true
	}
}
