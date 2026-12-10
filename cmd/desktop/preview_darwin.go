package main

// #cgo LDFLAGS: -framework Cocoa -framework QuickLookUI -framework QuickLookThumbnailing -framework PDFKit -framework Vision -framework ImageIO -framework AVFoundation -framework CoreMedia
// #include <stdlib.h>
// void xfolderQuickLook(const char *path);
// char *xfolderPreviewThumbnail(const char *path, int pixels);
// char *xfolderPreviewPDFPage(const char *path, int page, int *count);
// char *xfolderExtractPreviewText(const char *path, const char *mime, double position, int *mode, int *truncated);
import "C"

import "unsafe"

func nativePreviewThumbnail(path string, pixels int) string {
	value := C.CString(path)
	defer C.free(unsafe.Pointer(value))
	return nativePreviewString(C.xfolderPreviewThumbnail(value, C.int(pixels)))
}

func nativePreviewPDFPage(path string, page int) (string, int) {
	value := C.CString(path)
	defer C.free(unsafe.Pointer(value))
	var count C.int
	result := C.xfolderPreviewPDFPage(value, C.int(page), &count)
	return nativePreviewString(result), int(count)
}

func nativeExtractPreviewText(path, mime string, position float64) extractedPreviewText {
	value, kind := C.CString(path), C.CString(mime)
	defer C.free(unsafe.Pointer(value))
	defer C.free(unsafe.Pointer(kind))
	var mode, truncated C.int
	result := C.xfolderExtractPreviewText(value, kind, C.double(position), &mode, &truncated)
	source := ""
	switch mode {
	case 1:
		source = "PDF 原文与扫描页识别"
	case 2:
		source = "图片文字识别"
	case 3:
		source = "视频画面文字识别"
	case 4:
		source = "系统预览图文字识别"
	}
	return limitExtractedText(nativePreviewString(result), source, truncated != 0)
}

func nativePreviewString(value *C.char) string {
	if value == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(value))
	return C.GoString(value)
}

func quickLook(path string) error {
	value := C.CString(path)
	defer C.free(unsafe.Pointer(value))
	C.xfolderQuickLook(value)
	return nil
}
