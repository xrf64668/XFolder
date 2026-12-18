package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type feedbackTransport func(*http.Request) (*http.Response, error)

func (f feedbackTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestFeedbackPayload(t *testing.T) {
	in := feedbackRequest{Category: "problem", Title: "  标题  ", Body: " 内容\n描述 "}
	for _, env := range []bool{false, true} {
		in.IncludeEnvironment = env
		raw, err := in.payload("XFolder test")
		if err != nil {
			t.Fatal(err)
		}
		var issue map[string]string
		if json.Unmarshal(raw, &issue) != nil || issue["category"] != "problem" || issue["title"] != "标题" || issue["body"] != "内容\n描述" {
			t.Fatalf("unexpected payload %s", raw)
		}
		if env && (len(issue) != 4 || issue["environment"] != "XFolder test") || !env && len(issue) != 3 {
			t.Fatalf("unexpected environment %s", raw)
		}
	}
	for _, invalid := range []feedbackRequest{
		{Category: "other", Title: "a", Body: "b"},
		{Category: "problem", Title: "a\nb", Body: "b"},
		{Category: "problem", Title: "a", Body: " "},
		{Category: "problem", Title: "a", Body: strings.Repeat("文", 8001)},
	} {
		if _, err := invalid.payload(""); err == nil {
			t.Error("invalid feedback accepted")
		}
	}
}

func feedbackResponse(status int, data string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Location": {"https://example.invalid/"}}, Body: io.NopCloser(strings.NewReader(data))}
}

func TestFeedbackRejectsUnsafeOrInactiveRoutes(t *testing.T) {
	for _, origin := range []string{"", "https://ryanxie.dpdns.org", feedbackDomain + ".example.org", feedbackDomain + "/other", "http://xfolder-feedback.demo.workers.dev", "https://xfolder-feedback.demo.workers.dev.example.com",
		"https://xfolder-feedback.demo.workers.dev@evil.test", "https://xfolder-feedback.demo.workers.dev/a", "https://127.0.0.1"} {
		client := *feedbackClient
		client.Transport = feedbackTransport(func(req *http.Request) (*http.Response, error) {
			if req.Method != "GET" || req.Body != nil || req.URL.Host != "raw.githubusercontent.com" {
				t.Fatal("private data sent without a valid endpoint")
			}
			return feedbackResponse(200, `{"worker":"`+origin+`"}`), nil
		})
		if _, err := postFeedback(t.Context(), &client, []byte("test")); err == nil {
			t.Error("accepted " + origin)
		}
	}
}

func TestFeedbackSubmission(t *testing.T) {
	for _, tc := range []struct {
		code int
		body string
		want int64
	}{
		{201, `{"number":42}`, 42}, {201, `{"number":0}`, 0}, {201, "invalid", 0}, {400, "private-value", 0},
		{403, "", 0}, {422, "", 0}, {429, "", 0}, {502, "", 0}, {503, "", 0}, {307, "", 0}, {0, "", 0},
	} {
		calls := 0
		client := *feedbackClient
		client.Transport = feedbackTransport(func(req *http.Request) (*http.Response, error) {
			if req.Header.Get("Authorization") != "" {
				t.Fatal("unexpected credentials")
			}
			if req.Method == "GET" {
				if req.URL.Host == "raw.githubusercontent.com" {
					return nil, context.DeadlineExceeded
				}
				if req.URL.String() != "https://api.github.com/repos/xrf64668/XFolder/contents/feedback/endpoint.json?ref=main" || req.Body != nil {
					t.Fatal("unexpected config request")
				}
				return feedbackResponse(200, `{"worker":"https://xfolder-feedback.demo.workers.dev/"}`), nil
			}
			calls++
			if req.Method != "POST" || req.URL.String() != "https://xfolder-feedback.demo.workers.dev/feedback" || req.Header.Get("Content-Type") != "application/json" {
				t.Fatal("incorrect feedback request")
			}
			data, _ := io.ReadAll(req.Body)
			if string(data) != "test" {
				t.Fatal("unexpected request body")
			}
			if tc.code == 0 {
				return nil, context.DeadlineExceeded
			}
			return feedbackResponse(tc.code, tc.body), nil
		})
		number, err := postFeedback(t.Context(), &client, []byte("test"))
		if calls != 1 || number != tc.want || (err == nil) != (tc.want > 0) || err != nil && strings.Contains(err.Error(), "private-value") {
			t.Fatalf("status %d got %d, %v, %d requests", tc.code, number, err, calls)
		}
		if tc.code == 0 && !errors.Is(err, feedbackUnconfirmed) {
			t.Error("timeout should prompt user to check existing issues")
		}
	}
}

func TestFeedbackCustomDomain(t *testing.T) {
	for _, offline := range []bool{true, false} {
		client := *feedbackClient
		gets := 0
		client.Transport = feedbackTransport(func(req *http.Request) (*http.Response, error) {
			if req.Method == "GET" {
				gets++
				if offline {
					return nil, context.DeadlineExceeded
				}
				return feedbackResponse(200, `{"worker":"https://xfolder-feedback.ryanxie.dpdns.org"}`), nil
			}
			if req.URL.String() != "https://xfolder-feedback.ryanxie.dpdns.org/feedback" || req.Method != "POST" {
				t.Fatal("wrong custom domain")
			}
			return feedbackResponse(201, `{"number":13}`), nil
		})
		n, err := postFeedback(t.Context(), &client, []byte("test"))
		if err != nil || n != 13 || (offline && gets != 2) || (!offline && gets != 1) {
			t.Fatalf("offline=%t: %d config calls, #%d, %v", offline, gets, n, err)
		}
	}
}
