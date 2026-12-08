package main

import (
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"xfolder/internal/browser"
	"xfolder/internal/fileops"
)

type colorMetadataRequest struct {
	Dates    bool     `json:"dates"`
	Pixels   bool     `json:"pixels"`
	Duration bool     `json:"duration"`
	Patterns []string `json:"patterns"`
}

type colorMetadata struct {
	Created  float64  `json:"created"`
	Added    float64  `json:"added"`
	Width    int      `json:"width"`
	Height   int      `json:"height"`
	Duration float64  `json:"duration"`
	Matches  []string `json:"matches"`
}

func (b *Browser) FileColorDetails(pane int, revision uint64, row int, request colorMetadataRequest) (colorMetadata, error) {
	var result colorMetadata
	if len(request.Patterns) > 64 {
		return result, errors.New("too many name expressions")
	}
	path, info, err := b.workspace.SelectedPath(pane, revision, row)
	if err != nil {
		return result, err
	}
	for _, pattern := range request.Patterns {
		if len(pattern) > 256 {
			return result, errors.New("name expression is too long")
		}
		rule, err := regexp.Compile("(?i)" + pattern)
		if err != nil {
			return result, err
		}
		if rule.MatchString(filepath.Base(path)) {
			result.Matches = append(result.Matches, pattern)
		}
	}
	if request.Dates {
		if created := fileops.FileCreationTime(path, info); !created.IsZero() {
			result.Created = float64(created.Unix()) + float64(created.Nanosecond())/1e9
		}
		result.Added = nativeAddedDate(path, info)
	}
	if info.Mode().IsRegular() && (request.Pixels || request.Duration) {
		readColorMedia(path, info, request, &result)
	}
	current, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, current) || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		return colorMetadata{}, fileops.ErrSourceChanged
	}
	return result, nil
}

func readColorMedia(path string, info fs.FileInfo, request colorMetadataRequest, result *colorMetadata) {
	if request.Pixels {
		config := browser.ImageDimensions(path, info)
		result.Width, result.Height = config.Width, config.Height
	}
	if !request.Duration && result.Width > 0 && result.Height > 0 {
		return
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".aac", ".aiff", ".alac", ".avi", ".bmp", ".flac", ".heic", ".m4a", ".m4v", ".mkv", ".mov", ".mp3", ".mp4", ".ogg", ".opus", ".tif", ".tiff", ".wav", ".webm", ".webp":
	default:
		return
	}
	var data struct {
		Streams []struct{ Width, Height int }
		Format  struct{ Duration string }
	}
	if err := browser.ReadFFprobe(path, "stream=width,height:format=duration", &data); err != nil {
		return
	}
	if request.Duration {
		if duration, err := strconv.ParseFloat(data.Format.Duration, 64); err == nil && duration > 0 && !math.IsInf(duration, 0) {
			result.Duration = duration
		}
	}
	if request.Pixels && result.Width == 0 {
		for _, stream := range data.Streams {
			if stream.Width > 0 && stream.Height > 0 {
				result.Width, result.Height = stream.Width, stream.Height
				break
			}
		}
	}
}
