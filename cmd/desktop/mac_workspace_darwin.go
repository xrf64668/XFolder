package main

/*
#cgo LDFLAGS: -framework CoreServices
#include <stdlib.h>
void xfolderPrepareDesktopStartup(const char *title, int *width, int *height);
void xfolderLastWindowResize(int *width, int *height);
void xfolderDesktopLayer(int enabled, const char *folder, int icons, int clickToShow);
void xfolderTouchBar(int enabled, int customize);
void xfolderDesktopWorkspaces(const char *names);
void xfolderDesktopMenu(const char *items);
void xfolderToggleDesktop(void);
char *xfolderFinderFavorites(void);
char *xfolderFinderTags(void);
int xfolderNavigateFilePanel(const char *folder);
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"unsafe"

	"xfolder/internal/browser"
)

func prepareDesktopStartup(title string, size browser.WindowSize) (int, int) {
	value := C.CString(title)
	defer C.free(unsafe.Pointer(value))
	w, h := C.int(size.Width), C.int(size.Height)
	C.xfolderPrepareDesktopStartup(value, &w, &h)
	if w == 0 || h == 0 {
		return 1160, 720
	}
	return int(w), int(h)
}

func closingWindowSize(context.Context) browser.WindowSize {
	var w, h C.int
	C.xfolderLastWindowResize(&w, &h)
	return browser.WindowSize{Width: int(w), Height: int(h)}
}

func jumpSystemFilePanel(folder string) error {
	value := C.CString(folder)
	defer C.free(unsafe.Pointer(value))
	switch C.xfolderNavigateFilePanel(value) {
	case 0:
		return nil
	case 1:
		return errors.New("请在 macOS 设置中授权 XFolder 使用辅助功能")
	case 3:
		return errors.New("已填入当前目录，系统文件面板未确认跳转")
	default:
		return errors.New("请将系统打开或保存面板置于前台后再试")
	}
}

//export xfolderDesktopDirectory
func xfolderDesktopDirectory(path *C.char) { desktopDirectoryActivated(C.GoString(path)) }

//export xfolderDesktopWorkspace
func xfolderDesktopWorkspace(name *C.char) { desktopWorkspaceActivated(C.GoString(name)) }

//export xfolderDesktopCommand
func xfolderDesktopCommand(id, folder *C.char) {
	desktopMenuActivated(C.GoString(id), C.GoString(folder))
}

func setDesktopMenu(items []desktopMenuItem) {
	data, err := json.Marshal(items)
	if err != nil {
		return
	}
	value := C.CString(string(data))
	defer C.free(unsafe.Pointer(value))
	C.xfolderDesktopMenu(value)
}

func setDesktopWorkspaces(names []string) {
	data, err := json.Marshal(names)
	if err != nil {
		return
	}
	value := C.CString(string(data))
	defer C.free(unsafe.Pointer(value))
	C.xfolderDesktopWorkspaces(value)
}

func objcFlag(enabled bool) C.int {
	if enabled {
		return 1
	}
	return 0
}

func configureDesktopLayer(enabled bool, folder string, icons, clickToShow bool) {
	value := C.CString(folder)
	defer C.free(unsafe.Pointer(value))
	C.xfolderDesktopLayer(objcFlag(enabled), value, objcFlag(icons), objcFlag(clickToShow))
}

func configureTouchBar(enabled, customize bool) {
	C.xfolderTouchBar(objcFlag(enabled), objcFlag(customize))
}

func finderFavorites() []finderLocation {
	value := C.xfolderFinderFavorites()
	if value == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(value))
	var items []finderLocation
	_ = json.Unmarshal([]byte(C.GoString(value)), &items)
	return items
}

func finderTags() []string {
	value := C.xfolderFinderTags()
	if value == nil {
		return nil
	}
	defer C.free(unsafe.Pointer(value))
	var names []string
	_ = json.Unmarshal([]byte(C.GoString(value)), &names)
	return names
}

func toggleDesktopApps() { C.xfolderToggleDesktop() }
