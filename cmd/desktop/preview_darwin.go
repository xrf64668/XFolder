package main

// #cgo LDFLAGS: -framework Cocoa -framework QuickLookUI -framework QuickLookThumbnailing
// #include <stdlib.h>
// void xfolderQuickLook(const char *path);
// char *xfolderPreviewThumbnail(const char *path);
import "C"

import "unsafe"

func nativePreviewThumbnail(path string) string {
	value := C.CString(path)
	defer C.free(unsafe.Pointer(value))
	result := C.xfolderPreviewThumbnail(value)
	if result == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(result))
	return C.GoString(result)
}

func quickLook(path string) error {
	value := C.CString(path)
	defer C.free(unsafe.Pointer(value))
	C.xfolderQuickLook(value)
	return nil
}
