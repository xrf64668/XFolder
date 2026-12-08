//go:build !darwin

package main

func clipboardImage() []byte   { return nil }
func clipboardFiles() []string { return nil }
func draggedFiles() []string   { return nil }
