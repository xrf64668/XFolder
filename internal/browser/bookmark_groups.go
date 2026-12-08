package browser

import (
	"errors"
	"slices"
	"strings"
)

type BookmarkDetails struct {
	Name  string `json:"name"`
	Group string `json:"group"`
	Color string `json:"color"`
}

type BookmarkGroup struct {
	Name      string `json:"name"`
	Collapsed bool   `json:"collapsed"`
}

func (w *Workspace) EditBookmark(path string, details BookmarkDetails, before string) (LibraryView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	details.Name = strings.TrimSpace(details.Name)
	details.Group = strings.TrimSpace(details.Group)
	if len(details.Name) > 256 || len(details.Group) > 256 {
		return LibraryView{}, errors.New("bookmark name and group must be at most 256 bytes")
	}
	switch details.Color {
	case "", "folder", "code", "document", "media", "archive", "file":
	default:
		return LibraryView{}, errors.New("unknown bookmark color")
	}
	state, err := w.store.update(func(state *diskState) error {
		if !slices.Contains(state.Bookmarks, path) {
			return errors.New("bookmark was removed")
		}
		if state.BookmarkDetails == nil {
			state.BookmarkDetails = make(map[string]BookmarkDetails)
		}
		state.BookmarkDetails[path] = details
		if details.Group != "" && !slices.ContainsFunc(state.BookmarkGroups, func(group BookmarkGroup) bool { return group.Name == details.Group }) {
			state.BookmarkGroups = append(state.BookmarkGroups, BookmarkGroup{Name: details.Group})
		}
		if before != "" && before != path {
			other := slices.Index(state.Bookmarks, before)
			if other < 0 {
				return errors.New("destination bookmark was removed")
			}
			original := slices.Index(state.Bookmarks, path)
			state.Bookmarks = slices.Delete(state.Bookmarks, original, original+1)
			if original < other {
				other--
			}
			state.Bookmarks = slices.Insert(state.Bookmarks, other, path)
		}
		return nil
	})
	return w.libraryView(state), err
}

func (w *Workspace) EditBookmarkGroup(action, name, value string, collapsed bool) (LibraryView, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	name, value = strings.TrimSpace(name), strings.TrimSpace(value)
	state, err := w.store.update(func(state *diskState) error {
		index := slices.IndexFunc(state.BookmarkGroups, func(group BookmarkGroup) bool { return group.Name == name })
		if index < 0 {
			return errors.New("bookmark group was removed")
		}
		switch action {
		case "collapse":
			state.BookmarkGroups[index].Collapsed = collapsed
		case "rename":
			if value == "" || len(value) > 256 {
				return errors.New("provide a group name of at most 256 bytes")
			}
			if value != name && slices.ContainsFunc(state.BookmarkGroups, func(group BookmarkGroup) bool { return group.Name == value }) {
				return errors.New("a group with this name already exists")
			}
			state.BookmarkGroups[index].Name = value
		case "remove":
			state.BookmarkGroups = slices.Delete(state.BookmarkGroups, index, index+1)
			value = ""
		default:
			return errors.New("unknown bookmark group action")
		}
		if action != "collapse" {
			for path, details := range state.BookmarkDetails {
				if details.Group == name {
					details.Group = value
					state.BookmarkDetails[path] = details
				}
			}
		}
		return nil
	})
	return w.libraryView(state), err
}
