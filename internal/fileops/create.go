package fileops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func createFolder(ctx context.Context, destination string) (result Result, operationErr error) {
	if err := requireVacant(destination); err != nil {
		return result, err
	}
	stage, err := os.MkdirTemp(filepath.Dir(destination), ".xfolder-create-")
	if err != nil {
		return result, err
	}
	stageInfo, err := os.Lstat(stage)
	if err != nil {
		return Result{StagePath: stage}, err
	}
	defer func() {
		if err := removeStage(stage, stageInfo); err != nil {
			result.StagePath = stage
			operationErr = errors.Join(operationErr, fmt.Errorf("could not clean %s: %w", stage, err))
		}
	}()
	folder := filepath.Join(stage, "folder")
	if err := os.Mkdir(folder, 0o777); err != nil {
		return result, err
	}
	info, err := os.Lstat(folder)
	if err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if err := renameExclusive(folder, destination); err != nil {
		return result, err
	}
	result.Destination = destination
	result.remember("", destination, info)
	return result, nil
}

func createFile(ctx context.Context, directory string, request Request) (result Result, operationErr error) {
	if err := validateName(request.NewName); err != nil {
		return result, err
	}
	destination := filepath.Join(directory, request.NewName)
	if err := requireVacant(destination); err != nil {
		return result, err
	}
	if request.TemplatePath != "" {
		info, err := os.Lstat(request.TemplatePath)
		if err != nil {
			return result, err
		}
		if !info.Mode().IsRegular() {
			return result, errors.New("template must be a regular file")
		}
		return transfer(ctx, request.TemplatePath, destination, info, false)
	}
	return publishFile(ctx, destination, func(file *os.File) error {
		_, err := io.Copy(file, cancellableReader{ctx: ctx, input: bytes.NewReader(request.Content)})
		return err
	})
}

func publishFile(ctx context.Context, destination string, write func(*os.File) error) (result Result, operationErr error) {
	temp, err := os.CreateTemp(filepath.Dir(destination), ".xfolder-create-")
	if err != nil {
		return result, err
	}
	staged := temp.Name()
	stagedInfo, err := temp.Stat()
	if err != nil {
		return Result{StagePath: staged}, errors.Join(err, temp.Close())
	}
	published := false
	defer func() {
		if published {
			return
		}
		current, err := os.Lstat(staged)
		if err == nil && !os.SameFile(stagedInfo, current) {
			err = errors.New("temporary file was replaced")
		} else if err == nil {
			err = os.Remove(staged)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			result.StagePath = staged
			operationErr = errors.Join(operationErr, fmt.Errorf("could not remove temporary file %s: %w", staged, err))
		}
	}()
	err = write(temp)
	if err == nil {
		err = temp.Sync()
	}
	if err = errors.Join(err, temp.Close()); err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	current, err := os.Lstat(staged)
	if err != nil {
		return result, err
	}
	if !os.SameFile(stagedInfo, current) {
		return result, errors.New("temporary file was replaced before publication")
	}
	if err := renameExclusive(staged, destination); err != nil {
		return result, err
	}
	published = true
	result.Destination = destination
	result.remember("", destination, current)
	return result, nil
}

func ReceiveFile(ctx context.Context, directory, name string, write func(*os.File) error) (Result, error) {
	if err := validateName(name); err != nil {
		return Result{}, err
	}
	destination := filepath.Join(directory, name)
	if err := requireVacant(destination); err != nil {
		return Result{}, err
	}
	return publishFile(ctx, destination, write)
}
