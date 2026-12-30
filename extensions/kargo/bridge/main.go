// kargo-bridge lets the Argo CD UI show and promote what Kargo runs, and show the metrics and logs of an app. Argo CD
// authenticates the user and calls it through its extension proxy; it acts in Kargo as the ServiceAccount `team` of
// the Application's project. docs/kargo-ui.md has the security model.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"k8s.io/client-go/rest"
)

type config struct {
	listen      string
	tokenFile   string
	kargoURL    string
	adminGroups []string
	metricsURL  string
	logsURL     string
}

func requiredEnv(name string) (string, error) {
	value := os.Getenv(name)
	if value == "" {
		return "", fmt.Errorf("environment variable %s is not set", name)
	}
	return value, nil
}

func configFromEnv() (config, error) {
	listen, listenErr := requiredEnv("LISTEN_ADDRESS")
	tokenFile, tokenErr := requiredEnv("ARGOCD_TOKEN_FILE")
	kargoURL, kargoErr := requiredEnv("KARGO_API_URL")
	admins, adminsErr := requiredEnv("ADMIN_GROUPS")
	metricsURL, metricsErr := requiredEnv("METRICS_URL")
	logsURL, logsErr := requiredEnv("LOGS_URL")
	if err := errors.Join(listenErr, tokenErr, kargoErr, adminsErr, metricsErr, logsErr); err != nil {
		return config{}, err
	}
	return config{listen: listen, tokenFile: tokenFile, kargoURL: kargoURL, adminGroups: strings.Split(admins, ","),
		metricsURL: metricsURL, logsURL: logsURL}, nil
}

func run(ctx context.Context) error {
	cfg, err := configFromEnv()
	if err != nil {
		return err
	}
	token, err := readToken(cfg.tokenFile)
	if err != nil {
		return err
	}
	kube, err := rest.InClusterConfig()
	if err != nil {
		return fmt.Errorf("load the in-cluster Kubernetes configuration: %w", err)
	}
	server := &http.Server{
		Addr:              cfg.listen,
		Handler:           newHandler(token, cfg.adminGroups, cluster{kube: kube, kargoURL: cfg.kargoURL}, newStores(cfg.metricsURL, cfg.logsURL)),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       90 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	failed := make(chan error, 1)
	go func() { failed <- server.ListenAndServe() }()
	slog.Info("listening", "address", cfg.listen)

	select {
	case err := <-failed:
		return fmt.Errorf("serve on %s: %w", cfg.listen, err)
	case <-ctx.Done():
		stopping, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(stopping)
	}
}

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("kargo-bridge stopped", "error", err)
		os.Exit(1)
	}
}
