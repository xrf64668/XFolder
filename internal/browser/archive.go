package browser

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

type ArchivePreferences struct {
	Format                 string `json:"format"`
	Directory              string `json:"directory"`
	StripExtension         bool   `json:"stripExtension"`
	PasswordName           string `json:"passwordName"`
	VolumeMiB              int    `json:"volumeMiB"`
	IgnoreHidden           bool   `json:"ignoreHidden"`
	IgnoreTemporary        bool   `json:"ignoreTemporary"`
	OmitRoot               bool   `json:"omitRoot"`
	CreateDirectly         bool   `json:"createDirectly"`
	TrySavedPasswords      bool   `json:"trySavedPasswords,omitempty"`
	RecoverCreatedSources  bool   `json:"recoverCreatedSources,omitempty"`
	RecoverExtractedSource bool   `json:"recoverExtractedSource,omitempty"`
}

func (w *Workspace) ArchivePreferences() (ArchivePreferences, error) {
	state, err := w.store.read()
	if state.Archive == nil {
		return ArchivePreferences{Format: "zip", IgnoreTemporary: true}, err
	}
	return *state.Archive, err
}

func (w *Workspace) SaveArchivePreferences(prefs ArchivePreferences) error {
	if prefs.Format != "zip" && prefs.Format != "7z" {
		return errors.New("archive format must be ZIP or 7Z")
	}
	if prefs.VolumeMiB < 0 || prefs.VolumeMiB > 4096 {
		return errors.New("archive volume size must be between 0 and 4096 MiB")
	}
	prefs.Directory = strings.TrimSpace(prefs.Directory)
	if prefs.Directory != "" {
		if !filepath.IsAbs(prefs.Directory) {
			return errors.New("archive destination must be an absolute directory")
		}
		info, err := os.Stat(prefs.Directory)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errors.New("archive destination must be a directory")
		}
	}
	_, err := w.store.update(func(state *diskState) error {
		state.Archive = &prefs
		return nil
	})
	return err
}
