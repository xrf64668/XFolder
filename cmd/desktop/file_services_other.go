//go:build !darwin

package main

import "errors"

func performFileService(_ string, _ []string) error {
	return errors.New("macOS 服务只能在 Mac 上运行")
}
