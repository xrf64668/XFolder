package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"xfolder/internal/fileops"
)

type desktopLocation struct {
	Name        string `json:"name"`
	Path        string `json:"path"`
	Total       uint64 `json:"total"`
	Free        uint64 `json:"free"`
	Volume      bool   `json:"volume"`
	Unmountable bool   `json:"unmountable"`
	Network     bool   `json:"network"`
}

type desktopInfo struct {
	Platform  string            `json:"platform"`
	Mica      bool              `json:"mica"`
	Home      string            `json:"home"`
	HomeName  string            `json:"homeName"`
	Trash     bool              `json:"trash"`
	Locations []desktopLocation `json:"locations"`
}

func (b *Browser) DesktopInfo() desktopInfo {
	info := desktopInfo{Platform: runtime.GOOS, Mica: micaAvailable(), Trash: fileops.SystemTrashAvailable, Locations: []desktopLocation{}}
	if home, err := os.UserHomeDir(); err == nil {
		info.Home = home
		info.HomeName = "主目录"
		if path := filepath.Clean(home); filepath.IsAbs(path) && filepath.Dir(path) != path {
			info.HomeName = filepath.Base(path)
		}
		personal := append([]desktopLocation{{Name: info.HomeName, Path: home}}, personalLocations(home)...)
		for _, item := range personal {
			if stat, err := os.Stat(item.Path); err == nil && stat.IsDir() {
				info.Locations = append(info.Locations, item)
			}
		}
	}
	info.Locations = append(info.Locations, systemVolumes()...)
	return info
}

func (b *Browser) UnmountVolume(path string) error {
	for _, location := range systemVolumes() {
		if location.Path == path && location.Unmountable {
			return unmountVolume(path)
		}
	}
	return errors.New("the selected volume is unavailable or cannot be unmounted")
}
