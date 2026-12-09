//go:build !darwin

package main

import (
	"context"
	"errors"
)

func installDesktopUpdate(context.Context, string, releaseUpdate) (func() error, error) {
	return nil, errors.New("此平台请下载安装包更新。")
}
