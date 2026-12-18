package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"
)

const feedbackEndpoint = "repos/xrf64668/XFolder/issues"

var feedbackClient = &http.Client{
	Transport:     newReleaseTransport(),
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

var feedbackUnconfirmed = errors.New("未能确认提交结果，请先查看已有反馈，避免重复提交。")

type feedbackOptions struct {
	Environment string `json:"environment"`
	CLI         bool   `json:"cli"`
}

type feedbackRequest struct {
	Category           string `json:"category"`
	Title              string `json:"title"`
	Body               string `json:"body"`
	IncludeEnvironment bool   `json:"includeEnvironment"`
	Auth               string `json:"auth"`
	Token              string `json:"token"`
}

func feedbackCLI() string {
	if path, err := exec.LookPath("gh"); err == nil && filepath.IsAbs(path) {
		return path
	}
	if runtime.GOOS == "darwin" {
		for _, path := range []string{"/opt/homebrew/bin/gh", "/usr/local/bin/gh"} {
			if _, err := exec.LookPath(path); err == nil {
				return path
			}
		}
	}
	return ""
}

func (b *Browser) feedbackEnvironment() string {
	system := map[string]string{"darwin": "macOS", "linux": "Linux", "windows": "Windows"}[runtime.GOOS]
	return fmt.Sprintf("XFolder %s · %s · %s", b.ApplicationVersion(), system, runtime.GOARCH)
}

func (b *Browser) FeedbackOptions() feedbackOptions {
	return feedbackOptions{Environment: b.feedbackEnvironment(), CLI: feedbackCLI() != ""}
}

func (in feedbackRequest) payload(environment string) ([]byte, error) {
	prefix := map[string]string{"problem": "【问题】", "suggestion": "【建议】"}[in.Category]
	title, body := strings.TrimSpace(in.Title), strings.TrimSpace(in.Body)
	if prefix == "" || title == "" || body == "" || strings.ContainsAny(title, "\r\n") ||
		utf8.RuneCountInString(title) > 120 || utf8.RuneCountInString(body) > 8000 {
		return nil, errors.New("请填写反馈类型、标题（最多 120 字）和内容（最多 8000 字）。")
	}
	if token := strings.TrimSpace(in.Token); token != "" && (strings.Contains(title, token) || strings.Contains(body, token)) {
		return nil, errors.New("请从标题和内容中移除 GitHub 令牌。")
	}
	if in.IncludeEnvironment {
		body += "\n\n---\n" + environment
	}
	// Only these two fields are public. Never marshal the credential with the issue.
	return json.Marshal(map[string]string{"title": prefix + title, "body": body})
}

func (b *Browser) SubmitFeedback(in feedbackRequest) (int64, error) {
	payload, err := in.payload(b.feedbackEnvironment())
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(b.ctx, 25*time.Second)
	defer cancel()
	switch in.Auth {
	case "cli":
		if path := feedbackCLI(); path != "" {
			return submitFeedbackCLI(ctx, path, payload)
		}
		return 0, errors.New("未找到 GitHub CLI，请改用个人访问令牌。")
	case "token":
		token := strings.TrimSpace(in.Token)
		if token == "" || strings.ContainsAny(token, " \t\r\n") {
			return 0, errors.New("请输入有效的 GitHub 个人访问令牌。")
		}
		return postFeedback(ctx, feedbackClient, token, payload)
	default:
		return 0, errors.New("请选择 GitHub 授权方式。")
	}
}

func submitFeedbackCLI(ctx context.Context, path string, payload []byte) (int64, error) {
	cmd := exec.CommandContext(ctx, path, "api", "--hostname", "github.com", "--method", "POST", feedbackEndpoint, "--input", "-", "--jq", ".number")
	cmd.Stdin = bytes.NewReader(payload)
	// Use the signed-in account, even when XFolder was launched from a CI shell.
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch strings.ToUpper(key) {
		case "GH_TOKEN", "GITHUB_TOKEN", "GH_DEBUG", "GH_HOST", "GH_PROMPT_DISABLED":
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
	cmd.Env = append(cmd.Env, "GH_PROMPT_DISABLED=1")
	output, err := cmd.Output()
	if err != nil {
		return 0, errors.New("GitHub CLI 未确认提交。请先查看已有反馈，并确认已用 gh auth login 登录。")
	}
	var number int64
	if json.Unmarshal(output, &number) != nil || number <= 0 {
		return 0, feedbackUnconfirmed
	}
	return number, nil
}

func postFeedback(ctx context.Context, client *http.Client, token string, payload []byte) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.github.com/"+feedbackEndpoint, bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "XFolder")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Authorization", "Bearer "+token)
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
		if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&issue) == nil && issue.Number > 0 {
			return issue.Number, nil
		}
	case http.StatusUnauthorized:
		return 0, errors.New("GitHub 令牌无效或已过期，请重新输入。")
	case http.StatusForbidden, http.StatusNotFound:
		return 0, errors.New("GitHub 拒绝了提交，请检查令牌的 Issues 写入权限和请求频率。")
	case http.StatusUnprocessableEntity, http.StatusTooManyRequests:
		return 0, errors.New("GitHub 未接受反馈，请检查内容或稍后再试。")
	}
	return 0, feedbackUnconfirmed
}
