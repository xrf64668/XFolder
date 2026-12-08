package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type finderLocation struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type finderSidebar struct {
	Favorites []finderLocation `json:"favorites"`
	Searches  []finderLocation `json:"searches"`
	Tags      []finderLocation `json:"tags"`
}

func (b *Browser) FinderSidebar(favorites, searches, tags bool) (finderSidebar, error) {
	var result finderSidebar
	if runtime.GOOS != "darwin" || !favorites && !searches && !tags {
		return result, nil
	}
	if tags {
		for _, name := range finderTags() {
			result.Tags = append(result.Tags, finderLocation{Name: name})
		}
	}
	seen := make(map[string]bool)
	var items []finderLocation
	if favorites || searches {
		items = finderFavorites()
	}
	for _, item := range items {
		if seen[item.Path] || !filepath.IsAbs(item.Path) {
			continue
		}
		seen[item.Path] = true
		if searches && isFinderSearch(item.Path) {
			result.Searches = append(result.Searches, item)
		} else if favorites {
			if info, err := os.Stat(item.Path); err == nil && info.IsDir() {
				result.Favorites = append(result.Favorites, item)
			}
		}
	}
	if searches {
		home, err := os.UserHomeDir()
		if err != nil {
			return result, err
		}
		directory := filepath.Join(home, "Library", "Saved Searches")
		entries, err := os.ReadDir(directory)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return result, err
		}
		for _, entry := range entries {
			if len(result.Searches) >= 100 {
				break
			}
			path := filepath.Join(directory, entry.Name())
			if !seen[path] && !strings.HasPrefix(entry.Name(), ".") && isFinderSearch(path) {
				result.Searches = append(result.Searches, finderLocation{Name: strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())), Path: path})
			}
		}
	}
	return result, nil
}

func (b *Browser) OpenFinderTag(tag string) error {
	if tag == "" || len(tag) > 960 || strings.ContainsAny(tag, "\x00\n\r") {
		return errors.New("invalid Finder tag")
	}
	return b.openSpotlightWindow(tag)
}

func (b *Browser) OpenFinderSearch(name string) error {
	if runtime.GOOS != "darwin" || !isFinderSearch(name) {
		return errors.New("choose an available Finder smart folder")
	}
	return exec.Command("/usr/bin/open", "-b", "com.apple.finder", name).Run()
}

func isFinderSearch(name string) bool {
	if !filepath.IsAbs(name) || !strings.EqualFold(filepath.Ext(name), ".savedSearch") {
		return false
	}
	info, err := os.Stat(name)
	return err == nil && info.Mode().IsRegular()
}
