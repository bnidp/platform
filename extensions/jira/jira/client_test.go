package jira

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCall(t *testing.T) {
	for name, test := range map[string]struct {
		method string
		first  int // what Jira answers before it answers 200
		header string
		calls  int
		waited time.Duration
		fails  bool
	}{
		"it works":                        {"GET", 200, "", 1, 0, false},
		"too many requests":               {"POST", 429, "7", 2, 7 * time.Second, false},
		"too many requests for very long": {"GET", 429, "3600", 1, 0, true},
		"a GET while Jira is broken":      {"GET", 503, "", 2, time.Second, false},
		"a POST that may have arrived":    {"POST", 503, "", 1, 0, true},
		"a refusal":                       {"PUT", 400, "", 1, 0, true},
		"a redirect":                      {"GET", 302, "", 1, 0, true},
	} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				calls++
				if calls == 1 && test.first != 200 {
					w.Header().Set("Retry-After", test.header)
					w.Header().Set("Location", "https://example.com/")
					w.WriteHeader(test.first)
					_, _ = w.Write([]byte(`{"errors":{"summary":"the value SECRET"}}`))
					return
				}
				_, _ = w.Write([]byte(`{}`))
			}))
			defer server.Close()
			var waited time.Duration
			client := NewClient(server.URL, "Basic x", func(int) {}, func(_ context.Context, d time.Duration) error {
				waited += d
				return nil
			})
			var into map[string]any
			err := client.Call(t.Context(), test.method, "/x?jql=SECRET", nil, &into)
			if (err != nil) != test.fails || calls != test.calls || waited != test.waited {
				t.Errorf("got %v after %d calls and %s", err, calls, waited)
			}
			if err != nil && strings.Contains(err.Error(), "SECRET") {
				t.Errorf("a value of a ticket in an error: %v", err)
			}
		})
	}
}

func TestSettings(t *testing.T) {
	const id = "0a1b2c3d-0000-4000-8000-000000000000"
	good := Settings{Site: "https://example.atlassian.net", API: "https://example.atlassian.net", Project: "IDP", ApproverGroup: "platform"}
	for name, test := range map[string]struct {
		change func(*Settings)
		valid  bool
	}{
		"the site":                 {func(*Settings) {}, true},
		"the gateway":              {func(s *Settings) { s.API = "https://api.atlassian.com/ex/jira/" + id }, true},
		"another host":             {func(s *Settings) { s.API = "https://evil.example" }, false},
		"without encryption":       {func(s *Settings) { s.Site, s.API = "http://example.atlassian.net", "http://example.atlassian.net" }, false},
		"a project with a quote":   {func(s *Settings) { s.Project = `IDP" OR project = "X` }, false},
		"nobody who could approve": {func(s *Settings) { s.ApproverGroup = "" }, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := good
			test.change(&s)
			if err := s.Check(); (err == nil) != test.valid {
				t.Errorf("got %v", err)
			}
		})
	}
}
