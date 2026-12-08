package main

// Wails 2.17 uses UTType in its Cocoa frontend without linking its framework.

// #cgo LDFLAGS: -framework UniformTypeIdentifiers
import "C"
