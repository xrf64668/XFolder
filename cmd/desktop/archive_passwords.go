package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"xfolder/internal/fileops"
)

const archivePasswordService = "local.xfolder.app.archive-passwords"

func readArchivePassword(name string) (string, error) {
	return readCredential(archivePasswordService, name)
}

func addArchivePassword(name, password string) error {
	return addCredential(archivePasswordService, name, password)
}

func deleteArchivePassword(name string) error {
	return deleteCredential(archivePasswordService, name)
}

var (
	errArchivePasswordStoreUnavailable = errors.New("no system credential store is available")
	errArchivePasswordExists           = errors.New("an archive password with this name already exists")
	errArchivePasswordMissing          = errors.New("the saved archive password was not found")
)

func (b *Browser) withArchivePassword(ctx context.Context, password, preset string, attempt func(string) (bool, error)) error {
	resolved, err := resolveArchivePassword(password, preset)
	if err != nil {
		return err
	}
	retry, err := attempt(resolved)
	if !retry || password != "" || preset != "" || !errors.Is(err, fileops.ErrArchivePassword) {
		return err
	}
	prefs, readErr := b.workspace.ArchivePreferences()
	if readErr != nil {
		return readErr
	}
	if !prefs.TrySavedPasswords {
		return err
	}
	catalog, readErr := readArchivePasswordCatalog(true)
	if readErr != nil {
		return readErr
	}
	for _, name := range catalog.Names {
		if err := ctx.Err(); err != nil {
			return err
		}
		next, readErr := readArchivePassword(name)
		if errors.Is(readErr, errArchivePasswordMissing) {
			continue
		}
		if readErr != nil {
			return readErr
		}
		retry, err = attempt(next)
		if !retry || !errors.Is(err, fileops.ErrArchivePassword) {
			return err
		}
	}
	if len(catalog.Names) == 0 {
		return err
	}
	return errors.New("none of the saved archive passwords worked")
}

type archivePasswordCatalog struct {
	Available bool     `json:"available"`
	Locked    bool     `json:"locked"`
	Names     []string `json:"names"`
}

func (b *Browser) ArchivePasswordCatalog() (archivePasswordCatalog, error) {
	return readArchivePasswordCatalog(false)
}

func (b *Browser) UnlockArchivePasswordCatalog() (archivePasswordCatalog, error) {
	return readArchivePasswordCatalog(true)
}

func readArchivePasswordCatalog(unlock bool) (archivePasswordCatalog, error) {
	names, locked, err := archivePasswordNames(unlock)
	if errors.Is(err, errArchivePasswordStoreUnavailable) {
		return archivePasswordCatalog{}, nil
	}
	slices.Sort(names)
	return archivePasswordCatalog{Available: true, Locked: locked, Names: names}, err
}

func (b *Browser) SaveArchivePassword(name, password string) error {
	name, err := normalizeArchivePasswordName(name)
	if err != nil {
		return err
	}
	if password == "" {
		return errors.New("enter the archive password before saving it")
	}
	if err := fileops.ValidateArchivePassword(password); err != nil {
		return err
	}
	return addArchivePassword(name, password)
}

func (b *Browser) RemoveArchivePassword(name string) error {
	name, err := normalizeArchivePasswordName(name)
	if err != nil {
		return err
	}
	return deleteArchivePassword(name)
}

func normalizeArchivePasswordName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 128 || !utf8.ValidString(name) || strings.ContainsAny(name, "\x00\r\n") {
		return "", errors.New("enter a password name of 1–128 UTF-8 bytes")
	}
	return name, nil
}

func resolveArchivePassword(password, preset string) (string, error) {
	if preset == "" {
		return password, nil
	}
	if password != "" {
		return "", errors.New("choose a saved password or enter a manual password")
	}
	name, err := normalizeArchivePasswordName(preset)
	if err != nil {
		return "", err
	}
	return readArchivePassword(name)
}
