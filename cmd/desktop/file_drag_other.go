//go:build !darwin

package main

func installNativeFileDrag() {}

func startNativeFileDrag([]string, int) (bool, error) { return false, nil }
