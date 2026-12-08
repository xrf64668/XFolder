//go:build cgo

package fileops

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework Foundation
#import <Foundation/Foundation.h>
#include <stdlib.h>
#include <string.h>

static char *xfolderTrash(const char *source, char **message) {
	@autoreleasepool {
		NSURL *url = [NSURL fileURLWithFileSystemRepresentation:source isDirectory:NO relativeToURL:nil];
		NSURL *destination = nil;
		NSError *error = nil;
		if (![[NSFileManager defaultManager] trashItemAtURL:url resultingItemURL:&destination error:&error]) {
			const char *description = [[error localizedDescription] UTF8String];
			*message = strdup(description != NULL ? description : "could not move item to Trash");
			return NULL;
		}
		const char *path = [[destination filePathURL] fileSystemRepresentation];
		return path != NULL ? strdup(path) : NULL;
	}
}
*/
import "C"

import (
	"errors"
	"io/fs"
	"unsafe"
)

const SystemTrashAvailable = true

func moveToTrash(source string, _ fs.FileInfo) (string, error) {
	path := C.CString(source)
	defer C.free(unsafe.Pointer(path))
	var message *C.char
	result := C.xfolderTrash(path, &message)
	if message != nil {
		defer C.free(unsafe.Pointer(message))
		return "", errors.New(C.GoString(message))
	}
	if result == nil {
		return "", errors.New("item was accepted by Trash, but the system did not return its location")
	}
	defer C.free(unsafe.Pointer(result))
	return C.GoString(result), nil
}

func removeTrashInfo(_, _ string) error { return nil }
