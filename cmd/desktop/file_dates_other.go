//go:build !darwin

package main

import "io/fs"

func nativeAddedDate(string, fs.FileInfo) float64 { return 0 }
