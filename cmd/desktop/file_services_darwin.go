package main

// #include <stdlib.h>
// int xfolderPerformFileService(const char *name, const char *pathsJSON);
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"unsafe"
)

func performFileService(name string, paths []string) error {
	data, err := json.Marshal(paths)
	if err != nil {
		return err
	}
	title, payload := C.CString(name), C.CString(string(data))
	defer C.free(unsafe.Pointer(title))
	defer C.free(unsafe.Pointer(payload))
	switch C.xfolderPerformFileService(title, payload) {
	case 1:
		return nil
	case -1:
		return errors.New("无法准备所选文件以调用 macOS 服务")
	default:
		return fmt.Errorf("macOS 服务「%s」调用失败，请检查服务名称、系统启用状态及文件类型", name)
	}
}
