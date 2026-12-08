package main

/*
#cgo LDFLAGS: -framework Carbon -framework ApplicationServices
#include <ApplicationServices/ApplicationServices.h>
#include <Carbon/Carbon.h>
#include <stdlib.h>
int xfolderRegisterKeys(const UInt32 *codes, const UInt32 *modifiers, const UInt32 *background, int count);
void xfolderMenuBar(int enabled, const char *title);
void xfolderRequestAccessibility(void);
void xfolderWatchDisplayAccessibility(int *motion, int *transparency);
*/
import "C"

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (b *Browser) MacAccessibilityGranted() bool { return C.AXIsProcessTrusted() != 0 }

func (b *Browser) RequestMacAccessibility() { C.xfolderRequestAccessibility() }

type macDisplayOptions struct {
	ReduceMotion       bool `json:"reduceMotion"`
	ReduceTransparency bool `json:"reduceTransparency"`
}

var macDisplay = struct {
	once    sync.Once
	latest  atomic.Pointer[macDisplayOptions]
	changed chan struct{}
}{changed: make(chan struct{}, 1)}

func (b *Browser) WatchMacDisplayAccessibility() macDisplayOptions {
	macDisplay.once.Do(func() {
		// Deliver changes after returning from the AppKit notification callback.
		go func() {
			for range macDisplay.changed {
				if app := activeDesktop.Load(); app != nil {
					wailsruntime.EventsEmit(app.ctx, "xfolder:display-accessibility", macDisplay.latest.Load())
				}
			}
		}()
	})
	var motion, transparency C.int
	C.xfolderWatchDisplayAccessibility(&motion, &transparency)
	return macDisplayOptions{ReduceMotion: motion != 0, ReduceTransparency: transparency != 0}
}

//export xfolderDisplayAccessibilityChanged
func xfolderDisplayAccessibilityChanged(motion, transparency C.int) {
	macDisplay.latest.Store(&macDisplayOptions{ReduceMotion: motion != 0, ReduceTransparency: transparency != 0})
	select {
	case macDisplay.changed <- struct{}{}:
	default:
	}
}

func (b *Browser) MacDiskAccess() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "unknown"
	}
	denied := false
	for _, relative := range []string{"Library/Safari", "Library/Mail", "Library/Messages"} {
		directory, err := os.Open(filepath.Join(home, relative))
		if err == nil {
			_, err = directory.Readdirnames(1)
			_ = directory.Close()
		}
		if err == nil || errors.Is(err, io.EOF) {
			return "readable"
		}
		denied = denied || errors.Is(err, os.ErrPermission)
	}
	if denied {
		return "denied"
	}
	return "unknown"
}

func (b *Browser) OpenMacPrivacySettings(page string) error {
	var section string
	switch page {
	case "accessibility":
		section = "Privacy_Accessibility"
	case "disk":
		section = "Privacy_AllFiles"
	default:
		return errors.New("unknown macOS permission")
	}
	return exec.Command("/usr/bin/open", "x-apple.systempreferences:com.apple.preference.security?"+section).Run()
}

//export xfolderGlobalCommand
func xfolderGlobalCommand(index C.int) { runNativeCommand(int(index)) }

var macKeyCodes = map[string]C.UInt32{
	"KeyA": C.kVK_ANSI_A, "KeyB": C.kVK_ANSI_B, "KeyC": C.kVK_ANSI_C, "KeyD": C.kVK_ANSI_D,
	"KeyE": C.kVK_ANSI_E, "KeyF": C.kVK_ANSI_F, "KeyG": C.kVK_ANSI_G, "KeyH": C.kVK_ANSI_H,
	"KeyI": C.kVK_ANSI_I, "KeyJ": C.kVK_ANSI_J, "KeyK": C.kVK_ANSI_K, "KeyL": C.kVK_ANSI_L,
	"KeyM": C.kVK_ANSI_M, "KeyN": C.kVK_ANSI_N, "KeyO": C.kVK_ANSI_O, "KeyP": C.kVK_ANSI_P,
	"KeyQ": C.kVK_ANSI_Q, "KeyR": C.kVK_ANSI_R, "KeyS": C.kVK_ANSI_S, "KeyT": C.kVK_ANSI_T,
	"KeyU": C.kVK_ANSI_U, "KeyV": C.kVK_ANSI_V, "KeyW": C.kVK_ANSI_W, "KeyX": C.kVK_ANSI_X,
	"KeyY": C.kVK_ANSI_Y, "KeyZ": C.kVK_ANSI_Z, "Space": C.kVK_Space, "Period": C.kVK_ANSI_Period,
	"Digit0": C.kVK_ANSI_0, "Digit1": C.kVK_ANSI_1, "Digit2": C.kVK_ANSI_2, "Digit3": C.kVK_ANSI_3,
	"Digit4": C.kVK_ANSI_4, "Digit5": C.kVK_ANSI_5, "Digit6": C.kVK_ANSI_6, "Digit7": C.kVK_ANSI_7,
	"Digit8": C.kVK_ANSI_8, "Digit9": C.kVK_ANSI_9,
	"ArrowUp": C.kVK_UpArrow, "ArrowDown": C.kVK_DownArrow, "ArrowLeft": C.kVK_LeftArrow, "ArrowRight": C.kVK_RightArrow,
	"F1": C.kVK_F1, "F2": C.kVK_F2, "F3": C.kVK_F3, "F4": C.kVK_F4, "F5": C.kVK_F5, "F6": C.kVK_F6,
	"F7": C.kVK_F7, "F8": C.kVK_F8, "F9": C.kVK_F9, "F10": C.kVK_F10, "F11": C.kVK_F11, "F12": C.kVK_F12,
}

func registerNativeBindings(keys []systemBinding) error {
	if len(keys) == 0 {
		C.xfolderRegisterKeys(nil, nil, nil, 0)
		return nil
	}
	codes := make([]C.UInt32, len(keys))
	modifiers := make([]C.UInt32, len(keys))
	background := make([]C.UInt32, len(keys))
	for i, key := range keys {
		if key.id == "file-panel" || key.id == "desktop-toggle" {
			background[i] = 1
		}
		parts := strings.Split(key.shortcut, "+")
		code, ok := macKeyCodes[parts[len(parts)-1]]
		if !ok {
			return errors.New("the key has no system shortcut mapping")
		}
		codes[i] = code
		for _, modifier := range parts[:len(parts)-1] {
			switch modifier {
			case "Ctrl":
				modifiers[i] |= C.controlKey
			case "Alt":
				modifiers[i] |= C.optionKey
			case "Meta":
				modifiers[i] |= C.cmdKey
			case "Shift":
				modifiers[i] |= C.shiftKey
			default:
				return errors.New("the shortcut contains an unknown modifier")
			}
		}
	}
	if C.xfolderRegisterKeys(&codes[0], &modifiers[0], &background[0], C.int(len(keys))) != 0 {
		return errors.New("macOS could not register a global shortcut, possibly because it is already in use")
	}
	return nil
}

func setNativeMenuBar(enabled bool, title string) {
	value := C.CString(title)
	defer C.free(unsafe.Pointer(value))
	var show C.int
	if enabled {
		show = 1
	}
	C.xfolderMenuBar(show, value)
}
