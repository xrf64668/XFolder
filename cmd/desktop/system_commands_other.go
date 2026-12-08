//go:build !darwin && !windows && !linux

package main

func registerNativeBindings([]systemBinding) error { return nil }
func setNativeMenuBar(bool, string)                {}
