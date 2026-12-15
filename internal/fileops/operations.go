package fileops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type Action string

const (
	Mkdir  Action = "mkdir"
	Create Action = "create"
	Rename Action = "rename"
	Remove Action = "remove"
	Trash  Action = "trash"
	Copy   Action = "copy"
	Move   Action = "move"
)

var ErrSourceChanged = errors.New("source changed; refresh the folder and try again")

type Request struct {
	Action       Action
	SourceDir    string
	TargetDir    string
	Name         string
	NewName      string
	SourceInfo   fs.FileInfo
	Content      []byte
	TemplatePath string
}

type Result struct {
	Destination  string    `json:"destination"`
	RecoveryPath string    `json:"recoveryPath"`
	StagePath    string    `json:"stagePath"`
	Skipped      int       `json:"skipped,omitempty"`
	Undo         *UndoItem `json:"-"`
}

func Run(ctx context.Context, request Request) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	sourceDir, err := filepath.EvalSymlinks(request.SourceDir)
	if err != nil {
		return Result{}, err
	}
	if request.Action == Create {
		return createFile(ctx, sourceDir, request)
	}
	if request.Action == Mkdir {
		if err := validateName(request.NewName); err != nil {
			return Result{}, err
		}
		destination := filepath.Join(sourceDir, request.NewName)
		return createFolder(ctx, destination)
	}
	if err := validateName(request.Name); err != nil {
		return Result{}, err
	}
	source := filepath.Join(sourceDir, request.Name)
	info, err := os.Lstat(source)
	if err != nil {
		return Result{}, err
	}
	if request.SourceInfo != nil && !os.SameFile(request.SourceInfo, info) {
		return Result{}, ErrSourceChanged
	}

	switch request.Action {
	case Remove, Trash:
		if strings.HasPrefix(request.Name, ".xfolder-recovery-") {
			return Result{}, errors.New("manage retained originals through the recovery list")
		}
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		if request.SourceInfo != nil && !unchanged(request.SourceInfo, info) {
			return Result{}, ErrSourceChanged
		}
		if request.Action == Trash {
			trash, err := moveToTrash(source, info)
			result := Result{Destination: trash}
			if err == nil {
				result.remember(source, trash, info)
			}
			return result, err
		}
		recovery, err := retainOriginal(source, info)
		result := Result{RecoveryPath: recovery}
		if err == nil {
			result.remember(source, recovery, info)
		}
		return result, err
	case Rename:
		if err := validateName(request.NewName); err != nil {
			return Result{}, err
		}
		destination := filepath.Join(sourceDir, request.NewName)
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		if err := renameExclusive(source, destination); err != nil {
			return Result{}, err
		}
		result := Result{Destination: destination}
		result.remember(source, destination, info)
		return result, nil
	case Copy, Move:
		targetDir, err := filepath.EvalSymlinks(request.TargetDir)
		if err != nil {
			return Result{}, err
		}
		if info.IsDir() {
			if err := rejectDescendant(info, targetDir); err != nil {
				return Result{}, err
			}
		}
		destination := filepath.Join(targetDir, request.Name)
		if request.Action == Move {
			if err := ctx.Err(); err != nil {
				return Result{}, err
			}
			err := renameExclusive(source, destination)
			if err == nil {
				result := Result{Destination: destination}
				result.remember(source, destination, info)
				return result, nil
			}
			if !errors.Is(err, crossDeviceError) {
				return Result{}, err
			}
		}
		return transfer(ctx, source, destination, info, request.Action == Move)
	default:
		return Result{}, fmt.Errorf("unknown file operation %q", request.Action)
	}
}

func validateName(name string) error {
	valid := name != "" && name != "." && name != ".." && filepath.IsLocal(name) &&
		filepath.Base(name) == name && !strings.ContainsRune(name, 0)
	if runtime.GOOS == "windows" {
		valid = valid && !strings.ContainsAny(name, `<>:"/\|?*`) &&
			!strings.HasSuffix(name, ".") && !strings.HasSuffix(name, " ") &&
			!strings.ContainsFunc(name, func(r rune) bool { return r < 32 })
	}
	if !valid {
		return fmt.Errorf("invalid single item name %q", name)
	}
	return nil
}

func rejectDescendant(source fs.FileInfo, destinationDir string) error {
	for dir := destinationDir; ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		if err != nil {
			return err
		}
		if os.SameFile(source, info) {
			return errors.New("destination is inside the source folder")
		}
		if filepath.Dir(dir) == dir {
			return nil
		}
	}
}

func requireVacant(path string) error {
	_, err := os.Lstat(path)
	if err == nil {
		return &os.PathError{Op: "destination", Path: path, Err: fs.ErrExist}
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func renameExclusive(source, destination string) error {
	if err := requireVacant(destination); err != nil {
		return err
	}
	if err := renameNoReplace(source, destination); err != nil {
		return &os.LinkError{Op: "rename", Old: source, New: destination, Err: err}
	}
	return nil
}
