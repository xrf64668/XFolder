package fileops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type RenameItem struct {
	From string      `json:"from"`
	To   string      `json:"to"`
	Info fs.FileInfo `json:"-"`
}

func ValidateRenames(dir string, items []RenameItem) error {
	sources := make(map[string]RenameItem, len(items))
	targets := make(map[string]bool, len(items))
	for _, item := range items {
		if err := errors.Join(validateName(item.From), validateName(item.To)); err != nil {
			return err
		}
		if _, exists := sources[item.From]; exists || targets[item.To] {
			return fmt.Errorf("duplicate rename source or destination %q: %w", item.To, fs.ErrExist)
		}
		current, err := os.Lstat(filepath.Join(dir, item.From))
		if err != nil {
			return err
		}
		if item.Info == nil || !os.SameFile(item.Info, current) {
			return fmt.Errorf("%s: %w", item.From, ErrSourceChanged)
		}
		sources[item.From], targets[item.To] = item, true
	}
	for _, item := range items {
		if item.From == item.To {
			continue
		}
		current, err := os.Lstat(filepath.Join(dir, item.To))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if other, ok := sources[item.To]; ok && other.From != other.To && os.SameFile(other.Info, current) {
			continue
		}
		if strings.EqualFold(item.From, item.To) && os.SameFile(item.Info, current) {
			continue
		}
		return fmt.Errorf("%s: %w", item.To, fs.ErrExist)
	}
	return nil
}

func BatchRename(ctx context.Context, dir string, items []RenameItem) (changed int, recovery string, err error) {
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return 0, "", err
	}
	if err := ValidateRenames(dir, items); err != nil {
		return 0, "", err
	}
	pending := make([]RenameItem, 0, len(items))
	for _, item := range items {
		if item.From != item.To {
			pending = append(pending, item)
		}
	}
	if err := ctx.Err(); err != nil || len(pending) == 0 {
		return 0, "", err
	}
	stage, err := os.MkdirTemp(dir, ".xfolder-rename-*")
	if err != nil {
		return 0, "", err
	}
	manifest := filepath.Join(stage, "manifest.json")
	defer func() {
		if recovery == "" {
			_ = os.Remove(manifest)
			if cleanup := os.Remove(stage); cleanup != nil {
				recovery = stage
				err = errors.Join(err, cleanup)
			}
		}
	}()
	record, err := json.MarshalIndent(pending, "", "  ")
	if err == nil {
		err = os.WriteFile(manifest, record, 0o600)
	}
	if err != nil {
		return 0, "", err
	}

	staged, published := 0, 0
	slot := func(index int) string { return filepath.Join(stage, strconv.Itoa(index)) }
	move := func(from, to string, info fs.FileInfo) error {
		current, err := os.Lstat(from)
		if err != nil {
			return err
		}
		if !os.SameFile(info, current) {
			return ErrSourceChanged
		}
		return renameExclusive(from, to)
	}
	defer func() {
		if err == nil {
			return
		}
		var rollback error
		for index := published - 1; index >= 0; index-- {
			item := pending[index]
			rollback = errors.Join(rollback, move(filepath.Join(dir, item.To), slot(index), item.Info))
		}
		for index := staged - 1; index >= 0; index-- {
			item := pending[index]
			if _, statErr := os.Lstat(slot(index)); errors.Is(statErr, fs.ErrNotExist) && index < published {
				continue
			}
			rollback = errors.Join(rollback, move(slot(index), filepath.Join(dir, item.From), item.Info))
		}
		if rollback != nil {
			recovery = stage
			err = errors.Join(err, fmt.Errorf("rename recovery at %s: %w", stage, rollback))
		}
	}()
	for index, item := range pending {
		if err := ctx.Err(); err != nil {
			return 0, "", err
		}
		if err := move(filepath.Join(dir, item.From), slot(index), item.Info); err != nil {
			return 0, "", err
		}
		staged++
	}
	for index, item := range pending {
		if err := ctx.Err(); err != nil {
			return 0, "", err
		}
		if err := move(slot(index), filepath.Join(dir, item.To), item.Info); err != nil {
			return 0, "", err
		}
		published++
	}
	return published, "", nil
}
