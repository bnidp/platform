package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// api is a service that takes a bearer token from a file. The file is read every time: others renew it.
type api struct {
	name      string
	url       string
	tokenFile string
	http      *http.Client
	metrics   *metrics
}

// apiError has no text of the answer, which may have a token or names in it.
type apiError struct {
	api, method, path string
	status            int
}

func (e *apiError) Error() string {
	return fmt.Sprintf("%s: %s %s: status %d", e.api, e.method, e.path, e.status)
}

func notFound(err error) bool {
	var known *apiError
	return errors.As(err, &known) && known.status == http.StatusNotFound
}

func newAPI(name, url, tokenFile string, roots *x509.CertPool, m *metrics) api {
	return api{name: name, url: strings.TrimSuffix(url, "/"), tokenFile: tokenFile, metrics: m, http: &http.Client{
		Timeout:       20 * time.Second,
		Transport:     &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, MaxIdleConnsPerHost: 2, IdleConnTimeout: time.Minute},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func readRoots(path string) (*x509.CertPool, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read the certificate authority: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(content) {
		return nil, fmt.Errorf("%s has no certificate", path)
	}
	return pool, nil
}

func (a api) call(ctx context.Context, method, path, accept string, body, into any) error {
	shown, _, _ := strings.Cut(path, "?")
	token, err := os.ReadFile(a.tokenFile)
	if err != nil {
		return fmt.Errorf("%s: read the token: %w", a.name, err)
	}
	var content io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("%s: encode the body of %s %s: %w", a.name, method, shown, err)
		}
		content = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, a.url+path, content)
	if err != nil {
		return fmt.Errorf("%s: build %s %s: %w", a.name, method, shown, err)
	}
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	request.Header.Set("Accept", accept)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := a.http.Do(request)
	if err != nil {
		// Without the URL, whose query may name somebody.
		var failure *url.Error
		if errors.As(err, &failure) {
			err = failure.Err
		}
		return fmt.Errorf("%s: %s %s: %w", a.name, method, shown, err)
	}
	defer func() { _ = response.Body.Close() }()
	a.metrics.answered(a.name, response.StatusCode)
	if response.StatusCode < 200 || response.StatusCode > 299 {
		return &apiError{api: a.name, method: method, path: shown, status: response.StatusCode}
	}
	if into == nil {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(into); err != nil {
		return fmt.Errorf("%s: decode the answer to %s %s: %w", a.name, method, shown, err)
	}
	return nil
}
