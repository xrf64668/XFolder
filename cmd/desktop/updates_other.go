//go:build !darwin

package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
)

func releaseProxy(req *http.Request) (*url.URL, error) { return http.ProxyFromEnvironment(req) }

func finishMacUpdate([]string) error { return errors.New("此平台不支持应用内更新。") }

func installDesktopUpdate(context.Context, string, releaseUpdate, func(releaseProgress)) (func() error, error) {
	return nil, errors.New("此平台请下载安装包更新。")
}
