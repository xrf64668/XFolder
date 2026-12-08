package main

// #include <stdlib.h>
// void xfolderSharePaths(const char *json);
import "C"

import (
	"encoding/json"
	"errors"
	"unsafe"
)

func shareItemPaths(paths []string) error {
	if len(paths) == 0 {
		return errors.New("select items to share")
	}
	b, err := json.Marshal(paths)
	if err != nil {
		return err
	}
	value := C.CString(string(b))
	defer C.free(unsafe.Pointer(value))
	C.xfolderSharePaths(value)
	return nil
}
