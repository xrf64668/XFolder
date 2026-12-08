package browser

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"xfolder/internal/remote"
)

func (w *Workspace) ServerCopyDirectory(expected remote.Profile) (string, error) {
	state, err := w.store.read()
	if err != nil {
		return "", err
	}
	if !slices.Contains(state.ServerProfiles, expected) {
		return "", errors.New("the destination server profile changed; reopen the connection panel")
	}
	directory := filepath.Dir(w.store.path)
	if err := os.MkdirAll(directory, 0700); err != nil {
		return "", err
	}
	return directory, nil
}

func (w *Workspace) ServerProfiles(action, previous string, profile remote.Profile) ([]remote.Profile, error) {
	return w.UpdateServerProfiles(action, previous, profile, nil)
}

func (w *Workspace) UpdateServerProfiles(action, previous string, profile remote.Profile, expected *remote.Profile) ([]remote.Profile, error) {
	if action == "list" {
		state, err := w.store.read()
		return append([]remote.Profile{}, state.ServerProfiles...), err
	}
	profile.Name = strings.TrimSpace(profile.Name)
	state, err := w.store.update(func(state *diskState) error {
		index := slices.IndexFunc(state.ServerProfiles, func(item remote.Profile) bool { return item.Name == previous })
		if expected != nil && (index < 0 || state.ServerProfiles[index] != *expected) {
			return errors.New("the saved server profile changed; reload it before editing")
		}
		switch action {
		case "save":
			if err := profile.Validate(); err != nil {
				return err
			}
			if profile.Protocol != "webdav" && profile.Auth == "key" && !filepath.IsAbs(profile.KeyFile) {
				return errors.New("private key file must use an absolute path")
			}
			for i, current := range state.ServerProfiles {
				if current.Name == profile.Name && i != index {
					return errors.New("a server with this name already exists")
				}
			}
			if index < 0 {
				if previous != "" {
					return errors.New("server profile was removed")
				}
				state.ServerProfiles = append(state.ServerProfiles, profile)
			} else {
				state.ServerProfiles[index] = profile
			}
			if profile.AutoStartup {
				for i := range state.ServerProfiles {
					if state.ServerProfiles[i].Name != profile.Name {
						state.ServerProfiles[i].AutoStartup = false
					}
				}
			}
		case "remove":
			if index >= 0 {
				state.ServerProfiles = slices.Delete(state.ServerProfiles, index, index+1)
			}
		default:
			return errors.New("unknown server profile action")
		}
		return nil
	})
	return append([]remote.Profile{}, state.ServerProfiles...), err
}
