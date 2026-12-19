//go:build (!darwin && !linux && !windows) || (darwin && !cgo)

package main

func newSizeWatch(string) sizeWatch { return nil }
