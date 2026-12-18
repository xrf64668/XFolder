package remote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"time"

	"xfolder/internal/fileops"
)

const WebDAVBlockSize = 4 << 20

type davUpload struct {
	Offset int64
	Tag    string
	Full   bool
}

// WebDAVRequiresRestart reports a previously negotiated single PUT fallback.
func WebDAVRequiresRestart(dir string) bool {
	var state davUpload
	data, err := os.ReadFile(filepath.Join(dir, "dav.json"))
	return err == nil && json.Unmarshal(data, &state) == nil && state.Full
}

// Partial PUT is optional. Test only against a new task-specific staging object.
// Advance the checkpoint only after the server confirms both length and a
// strong validator. A server ignoring Content-Range must never publish a tail.
func (s *webdavSession) uploadBlocks(ctx context.Context, input *os.File, destination string, size int64, progress func(int64)) (string, string, error) {
	dir := checkpointDir(ctx)
	record := filepath.Join(dir, "dav.json")
	temp := path.Join(path.Dir(destination), ".xfolder-upload-"+filepath.Base(dir))
	var state davUpload
	if data, err := os.ReadFile(record); err == nil {
		if json.Unmarshal(data, &state) != nil || state.Offset < 0 || state.Offset > size || state.Offset > 0 && !strongETag(state.Tag) {
			return "", "", fileops.ErrSourceChanged
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", "", err
	}
	if state.Full {
		return "", "", nil
	}
	save := func() error {
		data, err := json.Marshal(state)
		if err != nil {
			return err
		}
		if err = os.WriteFile(record+".new", data, 0600); err != nil {
			return err
		}
		return os.Rename(record+".new", record)
	}
	fallback := func(tag string) (string, string, error) {
		if strongETag(tag) {
			s.discardBlock(temp, tag)
		}
		state = davUpload{Full: true}
		return "", "", save()
	}
	if progress != nil {
		progress(state.Offset)
	}
	for state.Offset < size {
		if err := ctx.Err(); err != nil {
			return "", "", err
		}
		start := state.Offset
		length := min(int64(WebDAVBlockSize), size-start)
		headers := map[string]string{"If-None-Match": "*"}
		if start > 0 {
			headers = map[string]string{"If-Match": state.Tag, "Content-Range": fmt.Sprintf("bytes %d-%d/%d", start, start+length-1, size)}
		}
		body := io.NewSectionReader(input, start, length)
		notify := func(n int64) {
			if progress != nil {
				progress(start + n)
			}
		}
		response, err := s.send(ctx, http.MethodPut, temp, uploadBody(ctx, body, notify), headers, length)
		if err != nil {
			if context.Cause(ctx) == context.Canceled {
				s.discardBlock(temp, state.Tag)
			}
			return "", "", err
		}
		response.Body.Close()
		switch response.StatusCode {
		case http.StatusOK, http.StatusCreated, http.StatusNoContent:
		case http.StatusPreconditionFailed:
			// An acknowledgement could have been lost. Never append to unknown data.
			return fallback("")
		case http.StatusBadRequest, http.StatusNotImplemented, http.StatusRequestedRangeNotSatisfiable, http.StatusMethodNotAllowed:
			return fallback(state.Tag)
		default:
			return "", "", davError(response.StatusCode, "upload block")
		}
		props, err := s.properties(ctx, temp, "0")
		if err != nil {
			return "", "", err
		}
		prop, found := props[temp]
		actual, err := strconv.ParseInt(prop.Length, 10, 64)
		if !found || err != nil || actual != start+length || !strongETag(prop.ETag) || prop.ETag == state.Tag {
			if found && !strongETag(prop.ETag) {
				// This successful PUT created our own private staging resource.
				s.discardBlock(temp, "*")
			}
			return fallback(prop.ETag)
		}
		state.Offset, state.Tag = actual, prop.ETag
		if err := save(); err != nil {
			return "", "", err
		}
	}
	return temp, state.Tag, nil
}

func (s *webdavSession) discardBlock(name, tag string) {
	if tag != "*" && !strongETag(tag) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if resp, err := s.send(ctx, http.MethodDelete, name, nil, map[string]string{"If-Match": tag}, 0); err == nil {
		resp.Body.Close()
	}
}
