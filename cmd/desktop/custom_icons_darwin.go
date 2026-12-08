package main

// #include <stdlib.h>
// int xfolderSetItemIcon(const char *name, const char *image);
// void *xfolderCopyIcon(const char *name, int *size);
import "C"

import (
	"encoding/base64"
	"errors"

	"golang.org/x/sys/unix"
	"unsafe"
)

func setNativeItemIcon(path, icon string) error {
	target := C.CString(path)
	source := C.CString(icon)
	defer C.free(unsafe.Pointer(target))
	defer C.free(unsafe.Pointer(source))
	if C.xfolderSetItemIcon(target, source) == 0 {
		return errors.New("macOS could not set the icon or the image format is unavailable")
	}
	return nil
}

func nativeItemIcon(path string) string {
	var attributes [32]byte
	length, err := unix.Getxattr(path, "com.apple.FinderInfo", attributes[:])
	if err != nil || length < 10 || attributes[8]&0x04 == 0 {
		return ""
	}
	target := C.CString(path)
	defer C.free(unsafe.Pointer(target))
	var size C.int
	image := C.xfolderCopyIcon(target, &size)
	if image == nil {
		return ""
	}
	defer C.free(image)
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(C.GoBytes(image, size))
}
