package main

import (
	"bytes"
	"encoding/binary"
)

func previewMediaMIME(sample []byte, detected, extension string) string {
	if bytes.HasPrefix(sample, []byte("fLaC")) {
		return "audio/flac"
	}
	if detected == "application/ogg" {
		if extension == ".ogv" {
			return "video/ogg"
		}
		return "audio/ogg"
	}
	if len(sample) < 16 || string(sample[4:8]) != "ftyp" {
		return detected
	}
	size := int64(binary.BigEndian.Uint32(sample[:4]))
	if size < 16 || size%4 != 0 {
		return detected
	}
	major := string(sample[8:12])
	if major == "avif" || major == "avis" {
		return "image/avif"
	}
	if major == "M4A " || major == "M4B " {
		return "audio/mp4"
	}
	for offset := 16; int64(offset+4) <= size && offset+4 <= len(sample); offset += 4 {
		switch string(sample[offset : offset+4]) {
		case "avif", "avis":
			return "image/avif"
		}
	}
	if detected == "video/mp4" {
		switch extension {
		case ".m4a", ".m4b", ".m4r":
			return "audio/mp4"
		}
	}
	return detected
}

func inlineMediaKind(mime string) string {
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp", "image/x-icon", "image/avif":
		return "image"
	case "audio/mpeg", "audio/aiff", "audio/wave", "audio/ogg", "audio/flac", "audio/mp4":
		return "audio"
	case "video/mp4", "video/webm", "video/ogg":
		return "video"
	default:
		return ""
	}
}
