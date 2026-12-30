// jira-service turns tickets of Jira into changes of the catalog, and tells the tickets what became of them.
// docs/jira.md has the flow and the security model.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/bnidp/platform/extensions/jira/jira"
	"github.com/bnidp/platform/extensions/jira/request"
)

const (
	// After a start, tickets that changed this long ago are looked at once more.
	atStart = 30 * 24 * time.Hour
	// Jira's search is some seconds behind, and a poll may fail.
	overlap = 10 * time.Minute
)

func readCatalog(path string) ([]request.Team, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open the catalog: %w", err)
	}
	defer func() { _ = file.Close() }()
	return request.ReadCatalog(file)
}

// poller remembers what it has seen only to ask less. Without it every ticket is looked at once more, and nothing
// happens twice.
type poller struct {
	engine engine
	seen   map[string]string // ticket: its last update that was handled
	waits  map[string]bool   // tickets to look at although they did not change
	last   time.Time         // the last search that worked
}

func (p *poller) poll(ctx context.Context) error {
	catalog, err := readCatalog(p.engine.config.catalogFile)
	if err != nil {
		return err
	}
	started := p.engine.now()
	within := atStart
	if !p.last.IsZero() {
		within = started.Sub(p.last) + overlap
	}
	found, err := p.engine.tickets.search(ctx, within)
	if err != nil {
		return err
	}
	p.last = started
	due := []string{}
	listed := map[string]bool{}
	for _, issue := range found {
		listed[issue.Key] = true
		if p.waits[issue.Key] || p.seen[issue.Key] != issue.Updated {
			due = append(due, issue.Key)
		}
	}
	for key := range p.waits {
		if !listed[key] {
			due = append(due, key)
		}
	}
	for _, key := range due {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p.visit(ctx, key, catalog)
	}
	p.engine.metrics.polled(p.engine.now(), len(p.waits))
	return nil
}

// visit handles one ticket. An error stops only that one, which is tried again at the next poll.
func (p *poller) visit(ctx context.Context, key string, catalog []request.Team) {
	waits, updated, err := p.engine.handle(ctx, key, catalog)
	if jira.IsStatus(err, http.StatusNotFound) {
		delete(p.waits, key)
		slog.Info("ticket is gone", "issue", key)
		return
	}
	if err != nil {
		p.engine.metrics.failed("ticket")
		slog.Error("ticket not handled", "issue", key, "error", err)
	}
	if waits || err != nil {
		p.waits[key] = true
	} else {
		delete(p.waits, key)
	}
	p.seen[key] = updated
}

func run(ctx context.Context) error {
	cfg, err := configFromEnv()
	if err != nil {
		return err
	}
	key, err := readSigningKey(filepath.Join(cfg.credentials, "signing-key"))
	if err != nil {
		return err
	}
	authorization, err := jira.ReadAuthorization(cfg.credentials)
	if err != nil {
		return err
	}
	kanidmRoots, err := readRoots(cfg.kanidmCA)
	if err != nil {
		return err
	}
	clusterRoots, err := readRoots(cfg.kubernetesCA)
	if err != nil {
		return err
	}
	m := newMetrics()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.Handle("GET /metrics", m)
	server := &http.Server{Addr: cfg.listen, Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 10 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10}
	failed := make(chan error, 1)
	go func() { failed <- server.ListenAndServe() }()

	client := jira.NewClient(cfg.settings.API, authorization, func(status int) { m.answered("jira", status) }, jira.Wait)
	known, err := openTickets(ctx, client, cfg.settings)
	if err != nil {
		return err
	}
	p := &poller{seen: map[string]string{}, waits: map[string]bool{}, engine: engine{
		tickets: known, key: key, config: cfg, metrics: m, now: time.Now,
		github:  github{api: newAPI("github", cfg.githubURL, cfg.githubToken, nil, m), repository: cfg.repository},
		kanidm:  kanidm{api: newAPI("kanidm", cfg.kanidmURL, cfg.kanidmToken, kanidmRoots, m), signInURL: cfg.signInURL},
		cluster: cluster{api: newAPI("kubernetes", cfg.kubernetesURL, cfg.kubernetesAuth, clusterRoots, m)},
	}}
	slog.Info("started", "project", cfg.settings.Project, "selfApproval", cfg.selfApproval)
	for {
		if err := p.poll(ctx); err != nil && ctx.Err() == nil {
			m.failed("poll")
			slog.Error("poll failed", "error", err)
		}
		select {
		case err := <-failed:
			return fmt.Errorf("serve on %s: %w", cfg.listen, err)
		case <-ctx.Done():
			stopping, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			return server.Shutdown(stopping)
		case <-time.After(cfg.pollInterval):
		}
	}
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("jira-service stopped", "error", err)
		os.Exit(1)
	}
}
