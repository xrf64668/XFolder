package main

import (
	"bufio"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
)

var macSystemDownloadClient = &http.Client{
	Transport:     macSystemDownloadTransport{},
	CheckRedirect: releaseHTTPClient.CheckRedirect,
}

type macSystemDownloadTransport struct{}

func (macSystemDownloadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet || req.URL.Scheme != "https" {
		return nil, errors.New("不接受此更新下载地址。")
	}
	proxy, err := releaseProxy(req)
	if err != nil {
		return nil, err
	}
	args := []string{"--disable", "--silent", "--include", "--raw", "--http1.1", "--suppress-connect-headers",
		"--proto", "=https", "--connect-timeout", "25", "--config", "-"}
	// URLs from the release CDN and proxy credentials stay out of process arguments.
	config := "url = " + strconv.Quote(req.URL.String()) + "\n"
	if proxy == nil {
		args = append(args, "--noproxy", "*")
	} else {
		args = append(args, "--noproxy", "")
		config += "proxy = " + strconv.Quote(proxy.String()) + "\n"
	}
	for _, name := range []string{"User-Agent", "Accept", "Accept-Encoding", "Range"} {
		if value := req.Header.Get(name); value != "" {
			args = append(args, "--header", name+": "+value)
		}
	}
	cmd := exec.CommandContext(req.Context(), "/usr/bin/curl", args...)
	cmd.Stdin = strings.NewReader(config)
	output, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = output.Close()
		return nil, err
	}
	stream := &macSystemDownloadBody{output: output, cmd: cmd}
	// Go follows each redirect and applies the shared GitHub host allowlist.
	reader := bufio.NewReader(output)
	var response *http.Response
	for {
		response, err = http.ReadResponse(reader, req)
		if err != nil {
			_ = stream.Close()
			if req.Context().Err() != nil {
				return nil, req.Context().Err()
			}
			return nil, io.ErrUnexpectedEOF
		}
		if response.StatusCode >= http.StatusOK {
			break
		}
		_ = response.Body.Close()
	}
	stream.ReadCloser = response.Body
	response.Body = stream
	return response, nil
}

type macSystemDownloadBody struct {
	io.ReadCloser
	output io.ReadCloser
	cmd    *exec.Cmd
}

func (body *macSystemDownloadBody) Close() error {
	_ = body.output.Close()
	_ = body.cmd.Process.Kill()
	_ = body.cmd.Wait()
	if body.ReadCloser != nil {
		return body.ReadCloser.Close()
	}
	return nil
}
