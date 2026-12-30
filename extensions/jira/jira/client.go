// Package jira talks to the REST API v3 of Jira Cloud, and knows what mise-tasks/jira/setup makes in a project.
package jira

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	maxAnswer = 16 << 20
	attempts  = 5
	// Jira says how long to wait. More than this is not waited for: the next poll tries again.
	maxWait = 2 * time.Minute
)

// StatusError is an answer of Jira that is no success. Its text has no value of a ticket, so it may be logged.
type StatusError struct {
	Method string
	Path   string // without the query
	Status int
	Fields []string // which fields Jira complains about
	Body   string   // may repeat values: never logged by the service
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("jira: %s %s: status %d, fields %v", e.Method, e.Path, e.Status, e.Fields)
}

// IsStatus tells whether an error is an answer with this status.
func IsStatus(err error, status int) bool {
	var known *StatusError
	return errors.As(err, &known) && known.Status == status
}

// Client is one account on one site.
type Client struct {
	api           string
	authorization string
	http          *http.Client
	answered      func(status int)
	wait          func(ctx context.Context, d time.Duration) error
}

// BasicAuthorization is the header for an account and its API token, scoped or not.
func BasicAuthorization(email, token string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(email+":"+token))
}

// Wait returns after a time, or when the context ends.
func Wait(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// NewClient makes a client for https://<site>.atlassian.net, or https://api.atlassian.com/ex/jira/<cloud id> for a
// scoped token. answered is called with the status of every answer.
func NewClient(api, authorization string, answered func(int), wait func(context.Context, time.Duration) error) *Client {
	return &Client{
		api: strings.TrimSuffix(api, "/"), authorization: authorization, answered: answered, wait: wait,
		http: &http.Client{
			Timeout: 30 * time.Second,
			// A redirect could carry the token elsewhere.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// Call sends body, when there is one, and decodes the answer into into, when that is wanted. It repeats what Jira
// refused for now, and what changes nothing when it is sent twice.
func (c *Client) Call(ctx context.Context, method, path string, body, into any) error {
	var content []byte
	if body != nil {
		var err error
		if content, err = json.Marshal(body); err != nil {
			return fmt.Errorf("jira: encode the body of %s: %w", method, err)
		}
	}
	for attempt := 1; ; attempt++ {
		again, err := c.once(ctx, method, path, content, into)
		if err == nil || again < 0 || attempt == attempts {
			return err
		}
		if err := c.wait(ctx, max(again, time.Duration(1<<attempt)*time.Second/2)); err != nil {
			return err
		}
	}
}

// once returns how long to wait before another try makes sense, or less than zero when it does not.
func (c *Client) once(ctx context.Context, method, path string, content []byte, into any) (time.Duration, error) {
	shown, _, _ := strings.Cut(path, "?")
	request, err := http.NewRequestWithContext(ctx, method, c.api+path, bytes.NewReader(content))
	if err != nil {
		return -1, fmt.Errorf("jira: build %s %s: %w", method, shown, err)
	}
	request.Header.Set("Authorization", c.authorization)
	request.Header.Set("Accept", "application/json")
	if content != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	repeatable := time.Duration(0)
	if method == http.MethodPost {
		repeatable = -1 // it may have arrived
	}
	response, err := c.http.Do(request)
	if err != nil {
		return repeatable, fmt.Errorf("jira: %s %s: %w", method, shown, errors.Unwrap(err))
	}
	defer func() { _ = response.Body.Close() }()
	c.answered(response.StatusCode)
	answer, err := io.ReadAll(io.LimitReader(response.Body, maxAnswer))
	if err != nil {
		return repeatable, fmt.Errorf("jira: read the answer to %s %s: %w", method, shown, err)
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		if into == nil {
			return 0, nil
		}
		if err := json.Unmarshal(answer, into); err != nil {
			return -1, fmt.Errorf("jira: decode the answer to %s %s: %w", method, shown, err)
		}
		return 0, nil
	}
	var refused struct {
		Errors map[string]string `json:"errors"`
	}
	// Not every refusal is JSON; the status says enough.
	_ = json.Unmarshal(answer, &refused)
	failure := &StatusError{Method: method, Path: shown, Status: response.StatusCode,
		Fields: slices.Sorted(maps.Keys(refused.Errors)), Body: string(answer)}
	switch {
	case response.StatusCode == http.StatusTooManyRequests:
		seconds, err := strconv.Atoi(response.Header.Get("Retry-After"))
		if err != nil {
			return 0, failure
		}
		if wait := time.Duration(seconds) * time.Second; wait <= maxWait {
			return wait, failure
		}
		return -1, failure
	case response.StatusCode >= 500:
		return repeatable, failure
	default:
		return -1, failure
	}
}
