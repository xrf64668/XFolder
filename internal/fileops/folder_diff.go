package fileops

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

type FolderFilter struct {
	Hidden  bool     `json:"hidden"`
	Include []string `json:"include"`
	Exclude []string `json:"exclude"`
}

type FolderDifference struct {
	Path        string   `json:"path"`
	Kind        string   `json:"kind"`
	Directory   bool     `json:"directory"`
	Actions     []string `json:"actions,omitempty"`
	left, right fs.FileInfo
}

// CompareFolders reads both directories and never modifies either one.
func CompareFolders(ctx context.Context, left, right string, filter FolderFilter) ([]FolderDifference, error) {
	leftInfo, err := os.Stat(left)
	if err != nil {
		return nil, err
	}
	rightInfo, err := os.Stat(right)
	if err != nil {
		return nil, err
	}
	if !leftInfo.IsDir() || !rightInfo.IsDir() || os.SameFile(leftInfo, rightInfo) {
		return nil, errors.New("choose two different directories")
	}
	for _, pattern := range append(append([]string(nil), filter.Include...), filter.Exclude...) {
		if _, err := path.Match(pattern, ""); err != nil {
			return nil, err
		}
	}
	a, err := collectFolder(ctx, left, filter)
	if err != nil {
		return nil, err
	}
	b, err := collectFolder(ctx, right, filter)
	if err != nil {
		return nil, err
	}
	diff := make([]FolderDifference, 0)
	for name, li := range a {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		ri, present := b[name]
		if !present {
			diff = append(diff, newDifference(name, "left-only", li, nil))
			continue
		}
		delete(b, name)
		switch {
		case li.Mode().Type() != ri.Mode().Type():
			diff = append(diff, newDifference(name, "type-conflict", li, ri))
		case li.IsDir():
		case li.Mode().IsRegular():
			switch {
			case li.ModTime().After(ri.ModTime()):
				diff = append(diff, newDifference(name, "left-newer", li, ri))
			case ri.ModTime().After(li.ModTime()):
				diff = append(diff, newDifference(name, "right-newer", li, ri))
			default:
				different := li.Size() != ri.Size()
				if !different {
					first, err := diffDigest(ctx, filepath.Join(left, filepath.FromSlash(name)), li)
					if err != nil {
						return nil, err
					}
					second, err := diffDigest(ctx, filepath.Join(right, filepath.FromSlash(name)), ri)
					if err != nil {
						return nil, err
					}
					different = first != second
				}
				if different {
					diff = append(diff, newDifference(name, "different", li, ri))
				}
			}
		default:
			diff = append(diff, newDifference(name, "special-item", li, ri))
		}
	}
	for name, item := range b {
		diff = append(diff, newDifference(name, "right-only", nil, item))
	}
	slices.SortFunc(diff, func(a, b FolderDifference) int { return strings.Compare(a.Path, b.Path) })
	return diff, nil
}

func newDifference(name, kind string, left, right fs.FileInfo) FolderDifference {
	item := FolderDifference{Path: name, Kind: kind, left: left, right: right}
	item.Directory = left != nil && left.IsDir() || right != nil && right.IsDir()
	for _, side := range []struct {
		name           string
		source, target fs.FileInfo
	}{{"left", left, right}, {"right", right, left}} {
		if side.source == nil {
			continue
		}
		if side.source.IsDir() && side.target == nil {
			item.Actions = append(item.Actions, "copy-"+side.name)
		}
		if side.source.Mode().IsRegular() {
			item.Actions = append(item.Actions, "recover-"+side.name)
			if side.target == nil || side.target.Mode().IsRegular() {
				item.Actions = append(item.Actions, "copy-"+side.name, "move-"+side.name)
			}
		}
	}
	return item
}

func collectFolder(ctx context.Context, root string, filter FolderFilter) (map[string]fs.FileInfo, error) {
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	files := make(map[string]fs.FileInfo)
	err = filepath.WalkDir(root, func(current string, item fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if current == root {
			return nil
		}
		relative, err := filepath.Rel(root, current)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(relative)
		if !filter.Hidden && strings.HasPrefix(item.Name(), ".") || folderMatches(filter.Exclude, name) {
			if item.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if len(filter.Include) > 0 && !folderMatches(filter.Include, name) {
			return nil
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		files[name] = info
		return nil
	})
	return files, err
}

func folderMatches(patterns []string, name string) bool {
	for _, pattern := range patterns {
		full, _ := path.Match(pattern, name)
		basename, _ := path.Match(pattern, path.Base(name))
		if full || basename {
			return true
		}
	}
	return false
}

func diffDigest(ctx context.Context, name string, expected fs.FileInfo) ([sha256.Size]byte, error) {
	var result [sha256.Size]byte
	file, err := os.Open(name)
	if err != nil {
		return result, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return result, err
	}
	if !unchanged(expected, info) {
		return result, ErrSourceChanged
	}
	hash := sha256.New()
	written, err := io.Copy(hash, cancellableReader{ctx: ctx, input: file})
	if err != nil {
		return result, err
	}
	current, err := os.Lstat(name)
	if err != nil {
		return result, err
	}
	if written != expected.Size() || !unchanged(expected, current) {
		return result, ErrSourceChanged
	}
	copy(result[:], hash.Sum(nil))
	return result, nil
}
