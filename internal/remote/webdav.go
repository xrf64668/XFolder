package remote

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"xfolder/internal/fileops"
)

type FileSession interface {
	List(context.Context, string) (Directory, error)
	ReadPrefix(context.Context, string, int64) ([]byte, error)
	Download(context.Context, string, string) (fileops.Result, error)
	Upload(context.Context, fileops.LocalItem, string, func(int64)) (string, error)
	Close() error
}

type webdavSession struct {
	base           *url.URL
	user, password string
	http           *http.Client
}

const MaxEditableText = 256 << 10

type TextEdit struct {
	session *webdavSession
	name    string
	etag    string
}

func ConnectFiles(ctx context.Context, profile Profile, secret string) (FileSession, error) {
	if profile.Protocol == "rclone" {
		return openRclone(profile)
	}
	if profile.Protocol != "webdav" {
		return Connect(ctx, profile, secret)
	}
	if err := profile.Validate(); err != nil {
		return nil, err
	}
	client := &http.Client{
		Transport:     http.DefaultTransport.(*http.Transport).Clone(),
		Timeout:       5 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	base := &url.URL{Scheme: "https", Host: net.JoinHostPort(strings.Trim(profile.Host, "[]"), strconv.Itoa(profile.Port))}
	return &webdavSession{base: base, user: profile.User, password: secret, http: client}, nil
}

func (s *webdavSession) Close() error {
	s.http.CloseIdleConnections()
	return nil
}

func (s *webdavSession) address(name string) string {
	target := *s.base
	target.Path = path.Clean("/" + name)
	return target.String()
}

func (s *webdavSession) send(ctx context.Context, method, name string, body io.Reader, headers map[string]string, size int64) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, s.address(name), body)
	if err != nil {
		return nil, err
	}
	if body != nil && size >= 0 {
		req.ContentLength = size
	}
	if s.user != "" {
		req.SetBasicAuth(s.user, s.password)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	// Streaming can include user pauses. Keep the metadata request deadline.
	if transferProgress(ctx) != nil && (method == http.MethodGet || method == http.MethodPut) {
		client := *s.http
		client.Timeout = 0
		return client.Do(req)
	}
	return s.http.Do(req)
}

func davError(status int, action string) error {
	switch status {
	case http.StatusNotFound:
		return os.ErrNotExist
	case http.StatusPreconditionFailed:
		return os.ErrExist
	default:
		return fmt.Errorf("WebDAV %s failed with HTTP %d", action, status)
	}
}

type davProperty struct {
	Length   string `xml:"getcontentlength"`
	ETag     string `xml:"getetag"`
	Resource struct {
		Collection *struct{} `xml:"collection"`
	} `xml:"resourcetype"`
}

type davResponse struct {
	Href       string `xml:"href"`
	Properties []struct {
		Status string      `xml:"status"`
		Value  davProperty `xml:"prop"`
	} `xml:"propstat"`
}

func (s *webdavSession) properties(ctx context.Context, name, depth string) (map[string]davProperty, error) {
	payload := `<propfind xmlns="DAV:"><prop><resourcetype/><getcontentlength/><getetag/></prop></propfind>`
	response, err := s.send(ctx, "PROPFIND", name, strings.NewReader(payload),
		map[string]string{"Depth": depth, "Content-Type": "application/xml"}, int64(len(payload)))
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusMultiStatus {
		return nil, davError(response.StatusCode, "listing")
	}
	var data struct {
		Entries []davResponse `xml:"response"`
	}
	if err := xml.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&data); err != nil {
		return nil, err
	}
	items := make(map[string]davProperty, len(data.Entries))
	for _, entry := range data.Entries {
		href, err := url.Parse(entry.Href)
		if err != nil || href.Host != "" && !strings.EqualFold(href.Host, s.base.Host) || !path.IsAbs(href.Path) {
			continue
		}
		for _, prop := range entry.Properties {
			if strings.Contains(prop.Status, " 200 ") {
				items[path.Clean(href.Path)] = prop.Value
			}
		}
	}
	return items, nil
}

func (s *webdavSession) List(ctx context.Context, name string) (Directory, error) {
	name = path.Clean("/" + name)
	items, err := s.properties(ctx, name, "1")
	if err != nil {
		return Directory{}, err
	}
	self, exists := items[name]
	if !exists || self.Resource.Collection == nil {
		return Directory{}, errors.New("WebDAV path is not a directory")
	}
	result := Directory{Writable: true, Movable: true, TextEdit: true, Path: name, Items: make([]Entry, 0, len(items))}
	for key, prop := range items {
		if key == name || path.Dir(key) != name {
			continue
		}
		directory := prop.Resource.Collection != nil
		size, _ := strconv.ParseInt(prop.Length, 10, 64)
		result.Items = append(result.Items, Entry{path.Base(key), directory, !directory, size})
	}
	return result, nil
}

func (s *webdavSession) ReadPrefix(ctx context.Context, source string, limit int64) ([]byte, error) {
	input, _, err := s.openDownload(ctx, source)
	if err != nil {
		return nil, err
	}
	defer input.Close()
	return io.ReadAll(io.LimitReader(input, limit))
}

func BeginTextEdit(ctx context.Context, session FileSession, name string) (*TextEdit, string, error) {
	dav, ok := session.(*webdavSession)
	if !ok {
		return nil, "", errors.New("this connection has no conditional text write support")
	}
	properties, err := dav.properties(ctx, name, "0")
	if err != nil {
		return nil, "", err
	}
	item, ok := properties[path.Clean(name)]
	etag := item.ETag
	if !ok || item.Resource.Collection != nil || !strongETag(etag) {
		return nil, "", errors.New("select a WebDAV file with a strong version identifier")
	}
	response, err := dav.send(ctx, http.MethodGet, name, nil, map[string]string{
		"If-Match": etag, "Accept-Encoding": "identity",
	}, 0)
	if err != nil {
		return nil, "", err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, "", davError(response.StatusCode, "open for editing")
	}
	if response.Header.Get("ETag") != etag {
		return nil, "", errors.New("could not verify the WebDAV file version")
	}
	content, err := io.ReadAll(io.LimitReader(response.Body, MaxEditableText+1))
	if err != nil {
		return nil, "", err
	}
	if len(content) > MaxEditableText || !utf8.Valid(content) || bytes.IndexByte(content, 0) >= 0 {
		return nil, "", errors.New("select a UTF-8 text file up to 256 KiB")
	}
	return &TextEdit{session: dav, name: name, etag: etag}, string(content), nil
}

func strongETag(value string) bool {
	return len(value) >= 2 && value[0] == '"' && value[len(value)-1] == '"' &&
		!strings.ContainsAny(value[1:len(value)-1], "\" \t\r\n")
}

func (edit *TextEdit) Save(ctx context.Context, session FileSession, content string) error {
	if edit.session != session {
		return errors.New("the active connection has changed")
	}
	if len(content) > MaxEditableText || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return errors.New("edited text must be UTF-8 and at most 256 KiB")
	}
	if err := edit.session.checkConditionalWrite(ctx, path.Dir(edit.name)); err != nil {
		return err
	}
	response, err := edit.session.send(ctx, http.MethodPut, edit.name, strings.NewReader(content),
		map[string]string{"If-Match": edit.etag, "Content-Type": "text/plain; charset=utf-8"}, int64(len(content)))
	if err != nil {
		return fmt.Errorf("could not confirm the remote save: %w", err)
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusOK, http.StatusNoContent:
		return nil
	case http.StatusNotFound, http.StatusPreconditionFailed:
		return errors.New("the remote file changed or was removed during editing")
	default:
		return davError(response.StatusCode, "save edited text")
	}
}

func (s *webdavSession) checkConditionalWrite(ctx context.Context, parent string) (result error) {
	name := path.Join(parent, ".xfolder-edit-check-"+rand.Text())
	created, err := s.send(ctx, http.MethodPut, name, nil, map[string]string{"If-None-Match": "*"}, 0)
	if err != nil {
		return fmt.Errorf("could not confirm the WebDAV write check at %s: %w", name, err)
	}
	created.Body.Close()
	if created.StatusCode != http.StatusCreated {
		return davError(created.StatusCode, "create write check")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		deleted, err := s.send(cleanup, http.MethodDelete, name, nil, nil, 0)
		if err == nil {
			deleted.Body.Close()
			if deleted.StatusCode >= 300 && deleted.StatusCode != http.StatusNotFound {
				err = davError(deleted.StatusCode, "clean up write check")
			}
		}
		if err != nil {
			result = errors.Join(result, fmt.Errorf("could not clean up WebDAV write check %s: %w", name, err))
		}
	}()
	badETag := "\"" + rand.Text() + "\""
	response, err := s.send(ctx, http.MethodPut, name, nil, map[string]string{"If-Match": badETag}, 0)
	if err != nil {
		return err
	}
	response.Body.Close()
	if response.StatusCode != http.StatusPreconditionFailed {
		return errors.New("the WebDAV server did not enforce conditional writes")
	}
	return nil
}

func (s *webdavSession) openDownload(ctx context.Context, source string) (io.ReadCloser, int64, error) {
	properties, err := s.properties(ctx, source, "0")
	if err != nil {
		return nil, 0, err
	}
	item, ok := properties[path.Clean(source)]
	if !ok || item.Resource.Collection != nil {
		return nil, 0, errors.New("select a WebDAV file")
	}
	headers := map[string]string{"Accept-Encoding": "identity"}
	if item.ETag != "" {
		headers["If-Match"] = item.ETag
	}
	response, err := s.send(ctx, http.MethodGet, source, nil, headers, 0)
	if err != nil {
		return nil, 0, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, 0, davError(response.StatusCode, "download")
	}
	expected, err := strconv.ParseInt(item.Length, 10, 64)
	if err != nil {
		expected = -1
	}
	return response.Body, expected, nil
}

func (s *webdavSession) Download(ctx context.Context, source, target string) (fileops.Result, error) {
	return fileops.ReceiveFile(ctx, target, path.Base(source), func(output *os.File) error {
		input, expected, err := s.openDownload(ctx, source)
		if err != nil {
			return err
		}
		defer input.Close()
		size, err := io.Copy(downloadOutput(ctx, output, 0, expected), input)
		if err == nil && expected >= 0 && size != expected {
			return fileops.ErrSourceChanged
		}
		return err
	})
}

func (s *webdavSession) Upload(ctx context.Context, source fileops.LocalItem, destination string, progress func(int64)) (staging string, operationErr error) {
	input, err := os.Open(source.Path)
	if err != nil {
		return "", err
	}
	defer input.Close()
	info, err := input.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || !os.SameFile(info, source.Info) {
		return "", fileops.ErrSourceChanged
	}
	var temp, tag string
	if checkpointDir(ctx) != "" && info.Size() > WebDAVBlockSize {
		temp, tag, err = s.uploadBlocks(ctx, input, destination, info.Size(), progress)
		if err != nil {
			return "", err
		}
	}
	if temp == "" {
		temp = path.Join(path.Dir(destination), ".xfolder-upload-"+rand.Text())
		body := uploadBody(ctx, input, progress)
		if info.Size() == 0 {
			body = nil
		}
		created, err := s.send(ctx, http.MethodPut, temp, body, map[string]string{"If-None-Match": "*"}, info.Size())
		if err != nil {
			return temp, fmt.Errorf("could not confirm temporary upload %s: %w", temp, err)
		}
		created.Body.Close()
		if created.StatusCode != http.StatusCreated && created.StatusCode != http.StatusNoContent {
			return "", davError(created.StatusCode, "temporary upload")
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			response, err := s.send(cleanup, http.MethodDelete, temp, nil, nil, 0)
			if err == nil {
				response.Body.Close()
				if response.StatusCode >= 300 && response.StatusCode != http.StatusNotFound {
					err = davError(response.StatusCode, "cleanup")
				}
			}
			if err != nil {
				staging = temp
				operationErr = errors.Join(operationErr, fmt.Errorf("could not remove remote staging file %s: %w", temp, err))
			}
		}()
	}
	current, err := os.Lstat(source.Path)
	if err != nil || !os.SameFile(info, current) || current.Size() != info.Size() || !current.ModTime().Equal(info.ModTime()) {
		return "", fileops.ErrSourceChanged
	}
	headers := map[string]string{"Destination": s.address(destination), "Overwrite": "F"}
	if tag != "" {
		headers["If-Match"] = tag
	}
	published, err := s.send(ctx, "MOVE", temp, nil, headers, 0)
	if err != nil {
		return "", fmt.Errorf("could not confirm WebDAV publication at %s: %w", destination, err)
	}
	defer published.Body.Close()
	if published.StatusCode != http.StatusCreated && published.StatusCode != http.StatusNoContent {
		return "", davError(published.StatusCode, "publish")
	}
	return "", nil
}
