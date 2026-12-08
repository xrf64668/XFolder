package main

// #include <stdlib.h>
// void *xfolderClipboardPNG(int *size);
// void *xfolderClipboardFiles(int fromDrag, int *size);
import "C"

import "encoding/json"

func clipboardFiles() []string { return readPasteboardFiles(0) }
func draggedFiles() []string   { return readPasteboardFiles(1) }

func readPasteboardFiles(fromDrag C.int) []string {
	var length C.int
	value := C.xfolderClipboardFiles(fromDrag, &length)
	if value == nil {
		return nil
	}
	defer C.free(value)
	var paths []string
	if err := json.Unmarshal(C.GoBytes(value, length), &paths); err != nil {
		return nil
	}
	return paths
}

func clipboardImage() []byte {
	var length C.int
	value := C.xfolderClipboardPNG(&length)
	if value == nil {
		return nil
	}
	defer C.free(value)
	return C.GoBytes(value, length)
}
