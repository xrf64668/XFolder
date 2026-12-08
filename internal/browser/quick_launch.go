package browser

import (
	"errors"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type QuickLaunch struct {
	Name    string   `json:"name"`
	Icon    string   `json:"icon"`
	Type    string   `json:"type"`
	Program string   `json:"program"`
	Args    []string `json:"args"`
}

func (w *Workspace) QuickLaunches(action, previous string, item QuickLaunch) ([]QuickLaunch, error) {
	if action == "list" {
		state, err := w.store.read()
		return append([]QuickLaunch{}, state.QuickLaunches...), err
	}
	item.Name = strings.TrimSpace(item.Name)
	state, err := w.store.update(func(state *diskState) error {
		index := slices.IndexFunc(state.QuickLaunches, func(current QuickLaunch) bool { return current.Name == previous })
		switch action {
		case "save":
			if item.Name == "" || len(item.Name) > 256 || len(item.Icon) > 32 {
				return errors.New("enter a shortcut name and a short optional icon")
			}
			switch item.Type {
			case "app", "exec":
				if !filepath.IsAbs(item.Program) {
					return errors.New("select an absolute application or executable path")
				}
			case "shortcut":
				if strings.TrimSpace(item.Program) == "" {
					return errors.New("enter a macOS Shortcut name")
				}
			case "service":
				item.Program = strings.TrimSpace(item.Program)
				if item.Program == "" || len(item.Program) > 512 || strings.ContainsFunc(item.Program, unicode.IsControl) {
					return errors.New("enter the exact macOS Services menu name")
				}
				if len(item.Args) != 0 {
					return errors.New("macOS Services receive the selected files directly")
				}
			default:
				return errors.New("unknown quick launch type")
			}
			for i, current := range state.QuickLaunches {
				if current.Name == item.Name && i != index {
					return errors.New("a quick launch with this name already exists")
				}
			}
			if index < 0 {
				if previous != "" {
					return errors.New("quick launch was removed")
				}
				state.QuickLaunches = append(state.QuickLaunches, item)
			} else {
				state.QuickLaunches[index] = item
			}
		case "remove":
			if index < 0 {
				return errors.New("quick launch was removed")
			}
			state.QuickLaunches = slices.Delete(state.QuickLaunches, index, index+1)
		default:
			return errors.New("unknown quick launch action")
		}
		return nil
	})
	return append([]QuickLaunch{}, state.QuickLaunches...), err
}

var quickLaunchVariable = regexp.MustCompile(`\$(path|selected)\b`)

type LaunchRequest struct {
	Item QuickLaunch
	Dir  string
	Args []string
}

func (w *Workspace) PrepareLaunch(name string, pane int, revision uint64, rows []int) (LaunchRequest, error) {
	state, err := w.store.read()
	if err != nil {
		return LaunchRequest{}, err
	}
	index := slices.IndexFunc(state.QuickLaunches, func(item QuickLaunch) bool { return item.Name == name })
	if index < 0 {
		return LaunchRequest{}, errors.New("quick launch was not found")
	}
	item := state.QuickLaunches[index]
	dir, err := w.PanePath(pane, revision)
	if err != nil {
		return LaunchRequest{}, err
	}
	var selected []string
	for _, row := range rows {
		path, _, err := w.SelectedPath(pane, revision, row)
		if err != nil {
			return LaunchRequest{}, err
		}
		selected = append(selected, path)
	}
	request := LaunchRequest{Item: item, Dir: dir}
	if item.Type == "service" {
		if len(selected) == 0 {
			return LaunchRequest{}, errors.New("select files or folders for the macOS service")
		}
		request.Args = selected
		return request, nil
	}
	for _, value := range item.Args {
		switch value {
		case "$paths":
			request.Args = append(request.Args, selected...)
		case "$stash_items", "$shelf":
			items, err := w.ShelfItems()
			if err != nil {
				return LaunchRequest{}, err
			}
			for _, entry := range items {
				if entry.Unavailable {
					return LaunchRequest{}, errors.New("a shelved file changed or is unavailable")
				}
				request.Args = append(request.Args, entry.Path)
			}
		default:
			path := ""
			matches := quickLaunchVariable.FindAllString(value, -1)
			if slices.Contains(matches, "$selected") {
				if len(selected) != 1 {
					return LaunchRequest{}, errors.New("this launch requires one selected file")
				}
				path = selected[0]
			}
			request.Args = append(request.Args, quickLaunchVariable.ReplaceAllStringFunc(value, func(variable string) string {
				if variable == "$path" {
					return dir
				}
				return path
			}))
		}
	}
	return request, nil
}
