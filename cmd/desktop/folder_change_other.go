//go:build !linux && !windows

package main

import "os"

func sizeDirectoryChange(*os.File, os.FileInfo) (int64, bool) { return 0, true }
