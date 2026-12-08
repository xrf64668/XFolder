package main

/*
#cgo LDFLAGS: -framework CoreFoundation
#include <CoreFoundation/CoreFoundation.h>
#include <stdlib.h>
#include <string.h>

static double xfolder_file_date(CFURLRef url, CFStringRef key) {
    CFTypeRef value = NULL;
    double date = 0;
    if (CFURLCopyResourcePropertyForKey(url, key, &value, NULL) && value != NULL && CFGetTypeID(value) == CFDateGetTypeID())
        date = CFDateGetAbsoluteTime((CFDateRef)value) + kCFAbsoluteTimeIntervalSince1970;
    if (value != NULL) CFRelease(value);
    return date;
}

static double xfolder_file_added(const char *path, int directory) {
    CFURLRef url = CFURLCreateFromFileSystemRepresentation(kCFAllocatorDefault, (const UInt8 *)path, strlen(path), directory);
    if (url == NULL) return 0;
    double date = xfolder_file_date(url, kCFURLAddedToDirectoryDateKey);
    CFRelease(url);
    return date;
}
*/
import "C"

import (
	"io/fs"
	"unsafe"
)

func nativeAddedDate(path string, info fs.FileInfo) float64 {
	value := C.CString(path)
	defer C.free(unsafe.Pointer(value))
	directory := C.int(0)
	if info.IsDir() {
		directory = 1
	}
	return float64(C.xfolder_file_added(value, directory))
}
