package main

import (
	"crypto/rand"
	"errors"
	"io"
	"mime"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"xfolder/internal/fileops"
	"xfolder/internal/remote"
)

type externalServerEdit struct {
	session remote.FileSession
	version *remote.TextEdit
	folder  string
	source  string
	draft   string
}

func (b *Browser) OpenExternalServerEditor(directory, name, application string) (string, error) {
	if !path.IsAbs(directory) || name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return "", errors.New("invalid remote file path")
	}
	if application != "" && !filepath.IsAbs(application) {
		return "", errors.New("custom editor paths must be absolute")
	}
	ctx, done, err := b.beginOperation()
	if err != nil {
		return "", err
	}
	defer done()
	session, err := b.activeServer()
	if err != nil {
		return "", err
	}
	b.mu.Lock()
	conn := b.remote
	if conn == nil || conn.session != session {
		b.mu.Unlock()
		return "", errors.New("服务器已断开")
	}
	previous := conn.external
	b.mu.Unlock()
	if previous != nil {
		return "", errors.New("finish or close the current external draft before opening a new one")
	}
	view, err := session.List(ctx, directory)
	if err != nil {
		return "", err
	}
	allowed := false
	for _, item := range view.Items {
		allowed = allowed || item.Name == name && item.Regular && item.Size >= 0 && item.Size <= 32<<20
	}
	if !allowed {
		return "", errors.New("choose a regular remote file no larger than 32 MiB")
	}
	base := filepath.Join(b.workspace.StateDirectory(), "server-edits")
	if err := os.MkdirAll(base, 0700); err != nil {
		return "", err
	}
	folder, err := os.MkdirTemp(base, "draft-")
	if err != nil {
		return "", err
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(folder)
		}
	}()
	source := path.Join(directory, name)
	filename := filepath.Join(folder, name)
	var version *remote.TextEdit
	mediaType := mime.TypeByExtension(path.Ext(name))
	if strings.HasPrefix(mediaType, "text/") || path.Ext(name) == "" {
		var text string
		version, text, _ = remote.BeginTextEdit(ctx, session, source)
		if version != nil {
			if err := os.WriteFile(filename, []byte(text), 0600); err != nil {
				return "", err
			}
		}
	}
	if version == nil {
		if _, err := session.Download(ctx, source, folder); err != nil {
			return "", err
		}
	}
	if info, err := os.Lstat(filename); err != nil || !info.Mode().IsRegular() || info.Size() > 32<<20 {
		return "", errors.New("the downloaded file is unavailable or exceeds the draft limit")
	}
	if err := startEditor(filename, application); err != nil {
		return "", err
	}
	b.mu.Lock()
	conn.external = &externalServerEdit{session, version, folder, source, filename}
	b.mu.Unlock()
	keep = true
	return filename, nil
}

func (b *Browser) PublishExternalServerEdit() (string, error) {
	ctx, done, err := b.beginOperation()
	if err != nil {
		return "", err
	}
	defer done()
	b.mu.Lock()
	conn := b.remote
	if conn == nil {
		b.mu.Unlock()
		return "", errors.New("服务器已断开")
	}
	edit, session := conn.external, conn.session
	b.mu.Unlock()
	if edit == nil || edit.session != session {
		return "", errors.New("the editing session is unavailable; you can keep the draft locally")
	}
	info, err := os.Lstat(edit.draft)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > 32<<20 {
		return "", errors.New("the edited file is unavailable or exceeds the draft limit")
	}
	location := edit.source
	if edit.version != nil {
		if info.Size() > 256<<10 {
			return "", errors.New("this editable WebDAV text file exceeds 256 KiB")
		}
		draft, err := os.Open(edit.draft)
		if err != nil {
			return "", err
		}
		current, err := draft.Stat()
		if err != nil || !os.SameFile(info, current) {
			draft.Close()
			return "", fileops.ErrSourceChanged
		}
		content, err := io.ReadAll(io.LimitReader(draft, (256<<10)+1))
		err = errors.Join(err, draft.Close())
		if err != nil {
			return "", err
		}
		if len(content) > 256<<10 {
			return "", errors.New("this editable WebDAV text file exceeds 256 KiB")
		}
		if !utf8.Valid(content) || strings.ContainsRune(string(content), 0) {
			return "", errors.New("WebDAV text edits require UTF-8 text")
		}
		if err := edit.version.Save(ctx, session, string(content)); err != nil {
			return "", err
		}
	} else {
		base := path.Base(edit.source)
		ext := path.Ext(base)
		destination := path.Join(path.Dir(edit.source), strings.TrimSuffix(base, ext)+"-edited-"+strings.ToLower(rand.Text())+ext)
		location, err = remote.UploadFile(ctx, session, fileops.LocalItem{Path: edit.draft, Info: info}, destination)
		if err != nil {
			return "", err
		}
	}
	b.mu.Lock()
	if conn.external == edit {
		conn.external = nil
	}
	b.mu.Unlock()
	return location, os.RemoveAll(edit.folder)
}

func (b *Browser) KeepExternalServerDraft() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.remote == nil || b.remote.external == nil {
		return ""
	}
	draft := b.remote.external.draft
	b.remote.external = nil
	return draft
}
