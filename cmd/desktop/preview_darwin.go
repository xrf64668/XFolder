package main

// #cgo LDFLAGS: -framework Cocoa -framework QuickLookUI
// #include <stdlib.h>
// void xfolderQuickLook(const char *path);
import "C"

import "unsafe"

func quickLook(path string) error {
	value := C.CString(path)
	defer C.free(unsafe.Pointer(value))
	C.xfolderQuickLook(value)
	return nil
}
