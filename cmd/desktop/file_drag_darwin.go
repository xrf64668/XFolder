package main

// #cgo LDFLAGS: -framework Cocoa
// #include <stdlib.h>
// void xfolderInstallFileDrag(void);
// int xfolderStartFileDrag(const char *json, int sequence);
import "C"

import (
	"encoding/json"
	"unsafe"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func installNativeFileDrag() { C.xfolderInstallFileDrag() }

func startNativeFileDrag(paths []string, sequence int) (bool, error) {
	payload, err := json.Marshal(paths)
	if err != nil {
		return false, err
	}
	value := C.CString(string(payload))
	defer C.free(unsafe.Pointer(value))
	return C.xfolderStartFileDrag(value, C.int(sequence)) != 0, nil
}

//export xfolderFileDragEnded
func xfolderFileDragEnded(sequence C.int) {
	if app := activeDesktop.Load(); app != nil {
		go wailsruntime.EventsEmit(app.ctx, "xfolder:file-drag-ended", int(sequence))
	}
}
