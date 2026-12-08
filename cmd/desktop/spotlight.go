package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"xfolder/internal/browser"
)

type SpotlightRequest struct {
	Scope     string `json:"scope"`
	Folder    string `json:"folder"`
	Field     string `json:"field"`
	Terms     string `json:"terms"`
	Excluded  string `json:"excluded"`
	Join      string `json:"join"`
	Extension string `json:"extension"`
	UTI       string `json:"uti"`
	ExactTag  string `json:"exactTag"`
}

type spotlightHit struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Directory bool   `json:"directory"`
}

func spotlightLiteral(value string) string {
	return "\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"").Replace(value) + "\""
}

func spotlightPredicate(query SpotlightRequest) (string, error) {
	attribute := map[string]string{"name": "kMDItemFSName", "content": "kMDItemTextContent", "comment": "kMDItemFinderComment", "kind": "kMDItemKind", "tag": "kMDItemUserTags"}[query.Field]
	if attribute == "" || query.Join != "all" && query.Join != "any" {
		return "", errors.New("unknown Spotlight field or term operator")
	}
	terms := make([]string, 0)
	for _, raw := range strings.Split(query.Terms, ",") {
		if term := strings.TrimSpace(raw); term != "" {
			terms = append(terms, attribute+" == "+spotlightLiteral("*"+term+"*")+"cd")
		}
	}
	conditions := make([]string, 0)
	if query.ExactTag != "" {
		conditions = append(conditions, "kMDItemUserTags == "+spotlightLiteral(query.ExactTag)+"cd")
	}
	if len(terms) > 0 {
		join := " && "
		if query.Join == "any" {
			join = " || "
		}
		conditions = append(conditions, "("+strings.Join(terms, join)+")")
	}
	if extension := strings.TrimPrefix(strings.TrimSpace(query.Extension), "."); extension != "" {
		conditions = append(conditions, "kMDItemFSName == "+spotlightLiteral("*."+extension)+"cd")
	}
	if uti := strings.TrimSpace(query.UTI); uti != "" {
		conditions = append(conditions, "kMDItemContentTypeTree == "+spotlightLiteral(uti))
	}
	for _, raw := range strings.Split(query.Excluded, ",") {
		if term := strings.TrimSpace(raw); term != "" {
			conditions = append(conditions, "!("+attribute+" == "+spotlightLiteral("*"+term+"*")+"cd)")
		}
	}
	result := strings.Join(conditions, " && ")
	if result == "" || len(result) > 8192 || strings.ContainsRune(result, 0) {
		return "", errors.New("enter search terms or a valid filter")
	}
	return result, nil
}

func (b *Browser) Spotlight(request SpotlightRequest) ([]spotlightHit, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("Spotlight is available on macOS")
	}
	predicate, err := spotlightPredicate(request)
	if err != nil {
		return nil, err
	}
	ctx, finish, err := b.beginOperation()
	if err != nil {
		return nil, err
	}
	defer finish()
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	var scopes []string
	switch request.Scope {
	case "all":
	case "workspace":
		if b.spotlightClient != nil {
			call := b.spotlightClient.Go("Spotlight.Scopes", true, &scopes, nil)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case result := <-call.Done:
				if result.Error != nil {
					return nil, fmt.Errorf("could not read Spotlight workspace folders: %w", result.Error)
				}
			}
		} else {
			scopes = b.workspace.SearchDirectories()
		}
		if len(scopes) == 0 {
			return []spotlightHit{}, nil
		}
	case "folder":
		if !filepath.IsAbs(request.Folder) {
			return nil, errors.New("choose an absolute Spotlight folder path")
		}
		info, err := os.Stat(request.Folder)
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, errors.New("Spotlight scope must be a folder")
		}
		scopes = []string{request.Folder}
	default:
		return nil, errors.New("invalid Spotlight scope")
	}
	for i, scope := range scopes {
		if resolved, err := filepath.EvalSymlinks(scope); err == nil {
			scopes[i] = resolved
		}
	}
	return spotlightFind(ctx, scopes, predicate, 300)
}

func spotlightInScope(path string, scopes []string) bool {
	if len(scopes) == 0 {
		return true
	}
	for _, directory := range scopes {
		relative, err := filepath.Rel(directory, path)
		if err == nil && relative != "." && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func spotlightFind(ctx context.Context, scopes []string, predicate string, limit int) ([]spotlightHit, error) {
	// The index can return a file globally before -onlyin recognizes its new parent directory.
	cmd := exec.CommandContext(ctx, "/usr/bin/mdfind", "-0", predicate)
	output, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	scanner := bufio.NewScanner(output)
	scanner.Split(func(data []byte, eof bool) (int, []byte, error) {
		if end := bytes.IndexByte(data, 0); end >= 0 {
			return end + 1, data[:end], nil
		}
		if eof && len(data) > 0 {
			return len(data), data, nil
		}
		return 0, nil, nil
	})
	items := make([]spotlightHit, 0)
	seen := make(map[string]bool)
	for scanner.Scan() {
		item := scanner.Text()
		if seen[item] || !filepath.IsAbs(item) || !spotlightInScope(item, scopes) {
			continue
		}
		if info, err := os.Stat(item); err == nil {
			items = append(items, spotlightHit{filepath.Base(item), item, info.IsDir()})
			seen[item] = true
		}
		if len(items) == limit {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return items, ctx.Err()
		}
	}
	if scanner.Err() != nil {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := errors.Join(scanner.Err(), waitErr); err != nil {
		return nil, fmt.Errorf("Spotlight: %w %s", err, strings.TrimSpace(stderr.String()))
	}
	return items, nil
}

func (b *Browser) SpotlightAction(pane int, path, action string) (browser.SearchLocation, error) {
	if runtime.GOOS != "darwin" || !filepath.IsAbs(path) {
		return browser.SearchLocation{}, errors.New("invalid Spotlight result")
	}
	switch action {
	case "preview":
		return browser.SearchLocation{}, quickLook(path)
	case "finder":
		return browser.SearchLocation{}, revealLocal(path)
	case "window", "current", "tab":
		if b.spotlightClient != nil {
			var acknowledged bool
			err := b.spotlightClient.Call("Spotlight.Reveal", SpotlightResultCommand{Path: path, Action: action}, &acknowledged)
			return browser.SearchLocation{}, err
		}
		if action == "window" {
			return browser.SearchLocation{}, b.openWorkspaceWindow(true, path)
		}
		return b.workspace.RevealPath(pane, path, action == "tab")
	}
	return browser.SearchLocation{}, errors.New("unknown Spotlight result action")
}

func (b *Browser) SpotlightPreferences() (browser.SpotlightPreferences, error) {
	return b.workspace.SpotlightPreferences()
}

func (b *Browser) SaveSpotlightPreferences(prefs browser.SpotlightPreferences) error {
	return b.workspace.SaveSpotlightPreferences(prefs)
}

func (b *Browser) PinSpotlight(pinned bool) {
	if runtime.GOOS == "darwin" {
		wailsruntime.WindowSetAlwaysOnTop(b.ctx, pinned)
	}
}

func (b *Browser) StartupSelection(pane int) (browser.SearchLocation, error) {
	b.mu.Lock()
	path := b.startupSelection
	b.startupSelection = ""
	b.mu.Unlock()
	if path == "" {
		return browser.SearchLocation{}, nil
	}
	return b.workspace.RevealPath(pane, path, false)
}

func (b *Browser) SpotlightThumbnail(path string) (string, error) {
	if runtime.GOOS != "darwin" || !filepath.IsAbs(path) {
		return "", nil
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	return previewImageAt(path, info)
}
