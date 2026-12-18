package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
)

var feedbackClient = &http.Client{
	Transport:     newReleaseTransport(),
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

var feedbackUnconfirmed = errors.New("未能确认提交结果，请先查看已有反馈，避免重复提交。")

const feedbackDomain = "https://xfolder-feedback.ryanxie.dpdns.org"

var feedbackWorkersOrigin = regexp.MustCompile(`^https://xfolder-feedback\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.workers\.dev/?$`)

type feedbackRequest struct {
	Category           string `json:"category"`
	Title              string `json:"title"`
	Body               string `json:"body"`
	IncludeEnvironment bool   `json:"includeEnvironment"`
}

func (b *Browser) FeedbackEnvironment() string {
	system := map[string]string{"darwin": "macOS", "linux": "Linux", "windows": "Windows"}[runtime.GOOS]
	return fmt.Sprintf("XFolder %s · %s · %s", b.ApplicationVersion(), system, runtime.GOARCH)
}

func (in feedbackRequest) payload(environment string) ([]byte, error) {
	title, body := strings.TrimSpace(in.Title), strings.TrimSpace(in.Body)
	if (in.Category != "problem" && in.Category != "suggestion") || title == "" || body == "" ||
		strings.ContainsAny(title, "\r\n") || utf8.RuneCountInString(title) > 120 || utf8.RuneCountInString(body) > 8000 {
		return nil, errors.New("请填写反馈类型、标题（最多 120 字）和内容（最多 8000 字）。")
	}
	data := map[string]string{"category": in.Category, "title": title, "body": body}
	if in.IncludeEnvironment {
		data["environment"] = environment
	}
	return json.Marshal(data)
}

// The public routing file can be activated after the desktop release. Neither
// the renderer nor a redirect may choose an arbitrary destination.
func feedbackEndpoint(ctx context.Context, client *http.Client) (string, error) {
	for _, source := range []string{
		"https://raw.githubusercontent.com/xrf64668/XFolder/main/feedback/endpoint.json",
		"https://api.github.com/repos/xrf64668/XFolder/contents/feedback/endpoint.json?ref=main",
	} {
		data, err := readFeedbackConfig(ctx, client, source)
		if err != nil {
			continue
		}
		var config struct {
			Worker string `json:"worker"`
		}
		if json.Unmarshal(data, &config) != nil ||
			(strings.TrimSuffix(config.Worker, "/") != feedbackDomain && !feedbackWorkersOrigin.MatchString(config.Worker)) {
			return "", errors.New("免登录反馈服务尚未启用，请稍后再试。")
		}
		return strings.TrimSuffix(config.Worker, "/") + "/feedback", nil
	}
	// GitHub may be unreachable from the desktop even when Cloudflare is reachable.
	return feedbackDomain + "/feedback", nil
}

func readFeedbackConfig(ctx context.Context, client *http.Client, source string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github.raw+json")
	req.Header.Set("User-Agent", "XFolder")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("feedback configuration unavailable")
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1024))
}

func (b *Browser) SubmitFeedback(in feedbackRequest) (int64, error) {
	payload, err := in.payload(b.FeedbackEnvironment())
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(b.ctx, 32*time.Second)
	defer cancel()
	return postFeedback(ctx, feedbackClient, payload)
}

func postFeedback(ctx context.Context, client *http.Client, payload []byte) (int64, error) {
	endpoint, err := feedbackEndpoint(ctx, client)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "XFolder")
	resp, err := client.Do(req)
	if err != nil {
		return 0, feedbackUnconfirmed
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated:
		var issue struct {
			Number int64 `json:"number"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 1024)).Decode(&issue) == nil && issue.Number > 0 {
			return issue.Number, nil
		}
	case http.StatusTooManyRequests:
		return 0, errors.New("提交过于频繁，请稍后再试。")
	case http.StatusBadRequest, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return 0, errors.New("反馈未被接受，请检查标题和内容后重试。")
	case http.StatusForbidden, http.StatusNotFound, http.StatusServiceUnavailable:
		return 0, errors.New("反馈服务暂时不可用，请稍后再试。")
	}
	return 0, feedbackUnconfirmed
}
