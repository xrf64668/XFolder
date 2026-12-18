package remote

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"xfolder/internal/fileops"
)

type rcloneSession struct {
	program    string
	config     string
	alias      string
	publicLink atomic.Pointer[bool]
}

var remoteAlias = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_. -]{0,79}$`)

func validateRclone(profile Profile) error {
	if strings.TrimSpace(profile.Name) == "" || !remoteAlias.MatchString(profile.Host) || !filepath.IsAbs(profile.KeyFile) {
		return errors.New("enter a name, an rclone remote alias and an absolute rclone config path")
	}
	if profile.Program != "" && !filepath.IsAbs(profile.Program) {
		return errors.New("the rclone executable path must be absolute")
	}
	if profile.Start != "" && !path.IsAbs(profile.Start) {
		return errors.New("the remote starting folder must be absolute")
	}
	return nil
}

func openRclone(profile Profile) (FileSession, error) {
	if err := validateRclone(profile); err != nil {
		return nil, err
	}
	info, err := os.Stat(profile.KeyFile)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("rclone config must be a regular file")
	}
	program, err := RcloneProgram(profile.Program)
	if err != nil {
		return nil, err
	}
	return &rcloneSession{program: program, config: profile.KeyFile, alias: profile.Host}, nil
}

func RcloneProgram(program string) (string, error) {
	if program == "" {
		for _, name := range []string{"rclone", "/opt/homebrew/bin/rclone", "/usr/local/bin/rclone"} {
			if resolved, err := exec.LookPath(name); err == nil && filepath.IsAbs(resolved) {
				return resolved, nil
			}
		}
		return "", errors.New("rclone was not found")
	}
	if !filepath.IsAbs(program) {
		return "", errors.New("the rclone executable path must be absolute")
	}
	return exec.LookPath(program)
}

func (s *rcloneSession) Close() error { return nil }

func (s *rcloneSession) location(name string) string {
	return s.alias + ":" + strings.TrimPrefix(path.Clean("/"+name), "/")
}

func (s *rcloneSession) command(ctx context.Context, command string, options []string, name string) *exec.Cmd {
	args := []string{"--config", s.config, "--retries", "1", "--contimeout", "15s", command}
	args = append(args, options...)
	args = append(args, "--", s.location(name))
	return exec.CommandContext(ctx, s.program, args...)
}

func rcloneOutput(cmd *exec.Cmd, limit int64) ([]byte, error) {
	output, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	contents, err := io.ReadAll(io.LimitReader(output, limit+1))
	if err != nil || int64(len(contents)) > limit {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, errors.New("rclone output exceeds its size limit or could not be read")
	}
	if err := cmd.Wait(); err != nil {
		return nil, err
	}
	return contents, nil
}

func (s *rcloneSession) supportsPublicLink(ctx context.Context, directory string) bool {
	if supported := s.publicLink.Load(); supported != nil {
		return *supported
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	data, err := rcloneOutput(s.command(ctx, "backend", []string{"features"}, directory), 64<<10)
	if err != nil {
		return false
	}
	var backend struct {
		Features struct {
			PublicLink *bool
		}
	}
	if err := json.Unmarshal(data, &backend); err != nil || backend.Features.PublicLink == nil {
		return false
	}
	s.publicLink.CompareAndSwap(nil, backend.Features.PublicLink)
	return *s.publicLink.Load()
}

func (s *rcloneSession) List(ctx context.Context, name string) (Directory, error) {
	cmd := s.command(ctx, "lsjson", []string{"--max-depth", "1", "--no-mimetype"}, name)
	contents, err := rcloneOutput(cmd, 16<<20)
	if err != nil {
		return Directory{}, fmt.Errorf("rclone could not list the remote: %w", err)
	}
	var items []struct {
		Name  string
		IsDir bool
		Size  int64
	}
	if err := json.Unmarshal(contents, &items); err != nil {
		return Directory{}, err
	}
	result := Directory{Writable: true, UniqueUpload: true, Shareable: s.supportsPublicLink(ctx, name), Path: path.Clean("/" + name), Items: make([]Entry, 0, len(items))}
	for _, entry := range items {
		if entry.Name == "" || entry.Name != path.Base(entry.Name) || entry.Name == "." || entry.Name == ".." {
			continue
		}
		result.Items = append(result.Items, Entry{entry.Name, entry.IsDir, !entry.IsDir, max(entry.Size, 0)})
	}
	return result, nil
}

func (s *rcloneSession) Download(ctx context.Context, source, target string) (fileops.Result, error) {
	if checkpointDir(ctx) != "" {
		v, err := s.version(ctx, source)
		if err != nil {
			return fileops.Result{}, err
		}
		if v.IsDir {
			return fileops.Result{}, errors.New("select a regular remote file")
		}
		if v.Size >= 0 && v.ModTime != "" {
			return s.downloadPartial(ctx, source, target, v)
		}
	}
	return fileops.ReceiveFile(ctx, target, path.Base(source), func(output *os.File) error {
		cmd := s.command(ctx, "cat", nil, source)
		cmd.Stdout = downloadOutput(ctx, output, 0, -1)
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("rclone could not read the selected file: %w", err)
		}
		return nil
	})
}

func (s *rcloneSession) ReadPrefix(ctx context.Context, source string, limit int64) ([]byte, error) {
	stat := s.command(ctx, "lsjson", []string{"--stat", "--no-mimetype"}, source)
	description, err := rcloneOutput(stat, 64<<10)
	if err != nil {
		return nil, fmt.Errorf("rclone could not inspect the selected file: %w", err)
	}
	var item struct {
		Name  string
		IsDir bool
	}
	if err := json.Unmarshal(description, &item); err != nil || item.Name == "" || item.IsDir {
		return nil, errors.New("select an available remote file")
	}
	cmd := s.command(ctx, "cat", []string{"--count", strconv.FormatInt(limit, 10), "--max-depth", "1"}, source)
	data, err := rcloneOutput(cmd, limit)
	if err != nil {
		return nil, fmt.Errorf("rclone could not preview the selected file: %w", err)
	}
	return data, nil
}

func (s *rcloneSession) Upload(ctx context.Context, source fileops.LocalItem, destination string, progress func(int64)) (string, error) {
	if !path.IsAbs(destination) || strings.ContainsAny(destination, "\\\x00") {
		return "", errors.New("invalid remote upload path")
	}
	input, err := os.Open(source.Path)
	if err != nil {
		return "", err
	}
	defer input.Close()
	opened, err := input.Stat()
	if err != nil {
		return "", err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(source.Info, opened) || opened.Size() != source.Info.Size() ||
		!opened.ModTime().Equal(source.Info.ModTime()) {
		return "", fileops.ErrSourceChanged
	}
	// rclone backends do not share an atomic create-if-absent primitive.
	// Publish under a new random name so this operation cannot replace an ordinary path.
	base := path.Base(destination)
	ext := path.Ext(base)
	if ext == base {
		ext = ""
	}
	name := strings.TrimSuffix(base, ext) + "-" + strings.ToLower(rand.Text()) + ext
	location := path.Join(path.Dir(destination), name)
	cmd := s.command(ctx, "rcat", []string{"--size", strconv.FormatInt(opened.Size(), 10)}, location)
	cmd.Stdin = uploadBody(ctx, io.LimitReader(input, opened.Size()), progress)
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("could not confirm the upload at %s: %w", location, err)
	}
	contents, err := rcloneOutput(s.command(ctx, "lsjson", []string{"--stat", "--no-mimetype"}, location), 64<<10)
	if err != nil {
		return "", fmt.Errorf("the upload at %s could not be verified: %w", location, err)
	}
	var item struct {
		Name  string
		IsDir bool
		Size  *int64
	}
	if err := json.Unmarshal(contents, &item); err != nil || item.IsDir || item.Name == "" || item.Size == nil || *item.Size != opened.Size() {
		return "", fmt.Errorf("the upload at %s did not match the expected size", location)
	}
	current, err := os.Lstat(source.Path)
	if err != nil || !os.SameFile(opened, current) || current.Size() != opened.Size() || !current.ModTime().Equal(opened.ModTime()) {
		return "", fmt.Errorf("the source changed during upload to %s: %w", location, fileops.ErrSourceChanged)
	}
	return location, nil
}

func PublicLink(ctx context.Context, session FileSession, name string) (string, error) {
	rclone, ok := session.(*rcloneSession)
	if !ok {
		return "", errors.New("this connection does not support public links")
	}
	cmd := rclone.command(ctx, "link", nil, name)
	data, err := rcloneOutput(cmd, 16<<10)
	if err != nil {
		return "", fmt.Errorf("the storage provider could not create a public link: %w", err)
	}
	last := strings.TrimSpace(string(data))
	if index := strings.LastIndexByte(last, '\n'); index >= 0 {
		last = strings.TrimSpace(last[index+1:])
	}
	address, err := url.Parse(last)
	if err != nil || address.Scheme != "https" || address.Hostname() == "" || address.User != nil ||
		strings.ContainsAny(last, " \t\r\n") {
		return "", errors.New("the storage provider did not return a valid HTTPS link")
	}
	return last, nil
}
