//go:build !darwin || !cgo

package main

import "os"

func sizeCheckpoint(os.FileInfo) journalCheckpoint                                   { return journalCheckpoint{} }
func resumeSizeWatch(string, os.FileInfo, journalCheckpoint, func() error) sizeWatch { return nil }
