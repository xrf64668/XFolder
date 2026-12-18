package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type feedbackTransport func(*http.Request) (*http.Response, error)

func (f feedbackTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestFeedbackPayload(t *testing.T) {
	in := feedbackRequest{Category: "problem", Title: "  标题  ", Body: " 内容\n描述 ", Token: "private-value", Auth: "token"}
	for _, env := range []bool{false, true} {
		in.IncludeEnvironment = env
		raw, err := in.payload("XFolder test")
		if err != nil {
			t.Fatal(err)
		}
		var issue map[string]string
		want := "内容\n描述"
		if env {
			want += "\n\n---\nXFolder test"
		}
		if json.Unmarshal(raw, &issue) != nil || len(issue) != 2 || issue["title"] != "【问题】标题" || issue["body"] != want {
			t.Fatalf("unexpected issue %s", raw)
		}
	}
	for _, invalid := range []feedbackRequest{
		{Category: "other", Title: "a", Body: "b"},
		{Category: "problem", Title: "a\nb", Body: "b"},
		{Category: "problem", Title: "a", Body: " "},
		{Category: "problem", Title: "a", Body: "secret here", Token: " secret "},
		{Category: "problem", Title: "a", Body: strings.Repeat("文", 8001)},
	} {
		if _, err := invalid.payload(""); err == nil {
			t.Error("invalid feedback accepted")
		}
	}
}

func TestFeedbackSubmission(t *testing.T) {
	for _, tc := range []struct {
		code int
		body string
		want int64
	}{
		{201, `{"number":42}`, 42}, {201, `{"number":0}`, 0}, {201, "invalid", 0}, {401, "private-value", 0},
		{403, "", 0}, {422, "", 0}, {429, "", 0}, {500, "", 0}, {307, "", 0}, {0, "", 0},
	} {
		calls := 0
		client := *feedbackClient
		client.Transport = feedbackTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.Method != "POST" || req.URL.String() != "https://api.github.com/repos/xrf64668/XFolder/issues" || req.Header.Get("Authorization") != "Bearer private-value" {
				t.Fatal("incorrect issue request")
			}
			data, _ := io.ReadAll(req.Body)
			if string(data) != "test" {
				t.Fatal("unexpected request body")
			}
			if tc.code == 0 {
				return nil, context.DeadlineExceeded
			}
			return &http.Response{StatusCode: tc.code, Header: http.Header{"Location": {"https://example.invalid/"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
		})
		number, err := postFeedback(t.Context(), &client, "private-value", []byte("test"))
		if calls != 1 || number != tc.want || (err == nil) != (tc.want > 0) || err != nil && strings.Contains(err.Error(), "private-value") {
			t.Fatalf("status %d got %d, %v, %d requests", tc.code, number, err, calls)
		}
		if tc.code == 0 && !errors.Is(err, feedbackUnconfirmed) {
			t.Error("timeout should prompt user to check existing issues")
		}
	}
}

func TestFeedbackCLI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	t.Setenv("GH_TOKEN", "should-not-inherit")
	t.Setenv("GITHUB_TOKEN", "should-not-inherit")
	path := filepath.Join(t.TempDir(), "gh")
	script := `#!/bin/sh
test "$*" = 'api --hostname github.com --method POST repos/xrf64668/XFolder/issues --input - --jq .number' || exit 1
test -z "$GH_TOKEN$GITHUB_TOKEN" || exit 1
test "$(cat)" = '{"title":"test"}' || exit 1
echo 73
`
	if err := os.WriteFile(path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	n, err := submitFeedbackCLI(t.Context(), path, []byte(`{"title":"test"}`))
	if err != nil || n != 73 {
		t.Fatalf("got %d, %v", n, err)
	}
}
