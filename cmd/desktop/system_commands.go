package main

import (
	"errors"
	"fmt"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync/atomic"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"xfolder/internal/browser"
)

var activeDesktop atomic.Pointer[Browser]

type systemBinding struct {
	id       string
	shortcut string
}

func hotKeyBindings(prefs browser.CommandPreferences) ([]systemBinding, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		if len(prefs.Global) > 0 {
			return nil, errors.New("system-wide shortcuts are unavailable on this platform")
		}
		return nil, nil
	}
	keys := make([]systemBinding, 0, 2*len(prefs.Global))
	ids := slices.Clone(prefs.Global)
	sort.Strings(ids)
	defaultModifiers := "Shift+Meta+"
	if runtime.GOOS != "darwin" {
		defaultModifiers = "Ctrl+Shift+"
	}
	for _, id := range ids {
		choices, custom := prefs.Shortcuts[id]
		if id == "workspaces" && !custom {
			choices = []string{defaultModifiers + "KeyW"}
		} else if id == "launch" && !custom {
			choices = []string{defaultModifiers + "KeyG"}
		} else if id == "shelf" && !custom {
			choices = []string{defaultModifiers + "KeyS"}
		}
		if (id == "file-panel" || id == "desktop-toggle") && runtime.GOOS != "darwin" {
			continue
		}
		if id != "workspaces" && id != "launch" && id != "shelf" && id != "file-panel" && id != "desktop-toggle" && !strings.HasPrefix(id, "launch:") {
			return nil, fmt.Errorf("global shortcut is unavailable for %s", id)
		}
		for _, choice := range choices {
			if choice != "" {
				keys = append(keys, systemBinding{id, choice})
			}
		}
	}
	if len(keys) > 32 {
		return nil, errors.New("use at most 32 global shortcuts")
	}
	return keys, nil
}

func runNativeCommand(number int) {
	app := activeDesktop.Load()
	if app == nil {
		return
	}
	if number < 0 {
		commands := map[int]string{-1: "workspaces", -2: "search", -3: "shelf"}
		if id := commands[number]; id != "" {
			wailsruntime.EventsEmit(app.ctx, "xfolder:system-command", id)
		}
		return
	}
	app.mu.Lock()
	var id string
	if number < len(app.globalBindings) {
		id = app.globalBindings[number].id
	}
	app.mu.Unlock()
	if id == "desktop-toggle" {
		go app.ToggleMacDesktop()
		return
	}
	if id == "file-panel" {
		go func() {
			if err := app.JumpMacFilePanel(); err != nil {
				wailsruntime.EventsEmit(app.ctx, "xfolder:native-error", err.Error())
			}
		}()
		return
	}
	if id != "" {
		emitNativeCommand(id)
	}
}

func emitNativeCommand(id string) {
	app := activeDesktop.Load()
	if app != nil {
		wailsruntime.EventsEmit(app.ctx, "xfolder:system-command", id)
	}
}

func (b *Browser) applyGlobalBindings(bindings []systemBinding) error {
	if err := registerNativeBindings(bindings); err != nil {
		return err
	}
	b.mu.Lock()
	b.globalBindings = bindings
	b.mu.Unlock()
	return nil
}

func (b *Browser) SaveCommandPreferences(prefs browser.CommandPreferences) error {
	if b.secondary {
		return b.workspace.SaveCommandPreferences(prefs)
	}
	bindings, err := hotKeyBindings(prefs)
	if err != nil {
		return err
	}
	b.settingsMu.Lock()
	defer b.settingsMu.Unlock()
	b.mu.Lock()
	old := b.globalBindings
	b.mu.Unlock()
	if err := b.applyGlobalBindings(bindings); err != nil {
		return errors.Join(err, b.applyGlobalBindings(old))
	}
	if err := b.workspace.SaveCommandPreferences(prefs); err != nil {
		return errors.Join(err, b.applyGlobalBindings(old))
	}
	return nil
}

func (b *Browser) UpdateMenuBar(enabled bool, title string) {
	if b.secondary {
		return
	}
	if len(title) > 160 {
		title = "XFolder"
	}
	setNativeMenuBar(enabled, title)
}
