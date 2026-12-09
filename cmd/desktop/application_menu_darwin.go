package main

/*
#include <stdlib.h>
void xfolderSetApplicationMenu(const char *json);
void xfolderToggleWindowFill(void);
*/
import "C"

import (
	"unsafe"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

func (b *Browser) ToggleMacWindowFill() { C.xfolderToggleWindowFill() }

func (b *Browser) SetMacApplicationMenu(json string) {
	if b.floatingShelf || b.spotlightClient != nil {
		return
	}
	value := C.CString(json)
	defer C.free(unsafe.Pointer(value))
	C.xfolderSetApplicationMenu(value)
}

//export xfolderApplicationMenuCommand
func xfolderApplicationMenuCommand(command *C.char) {
	if app := activeDesktop.Load(); app != nil {
		id := C.GoString(command)
		go wailsruntime.EventsEmit(app.ctx, "xfolder:application-menu", id)
	}
}
