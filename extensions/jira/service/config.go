package main

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/bnidp/platform/extensions/jira/jira"
)

// config is everything an installation decides. All of it is required.
type config struct {
	settings       jira.Settings
	credentials    string // directory with email, api-token and signing-key
	listen         string
	pollInterval   time.Duration
	selfApproval   bool // for a lab with one person: who asks may approve
	catalogFile    string
	repository     string // <owner>/<name> of the platform
	githubURL      string
	githubToken    string // file, made anew before it expires
	kanidmURL      string
	kanidmToken    string // file
	kanidmCA       string // file
	signInURL      string // what people open
	kubernetesURL  string
	kubernetesCA   string // file
	kubernetesAuth string // file
	baseDomain     string // of the apps
}

func requiredEnv(name string, errs *[]error) string {
	value := os.Getenv(name)
	if value == "" {
		*errs = append(*errs, fmt.Errorf("environment variable %s is not set", name))
	}
	return value
}

func configFromEnv() (config, error) {
	var errs []error
	env := func(name string) string { return requiredEnv(name, &errs) }
	c := config{
		settings: jira.Settings{Site: env("JIRA_SITE"), API: env("JIRA_API"), Project: env("JIRA_PROJECT"), ApproverGroup: env("JIRA_APPROVER_GROUP")},

		credentials: env("CREDENTIALS_DIRECTORY"), listen: env("LISTEN_ADDRESS"), catalogFile: env("CATALOG_FILE"),
		repository: env("PLATFORM_REPOSITORY"), githubURL: env("GITHUB_API_URL"), githubToken: env("GITHUB_TOKEN_FILE"),
		kanidmURL: env("KANIDM_URL"), kanidmToken: env("KANIDM_TOKEN_FILE"), kanidmCA: env("KANIDM_CA_FILE"), signInURL: env("SIGN_IN_URL"),
		kubernetesURL: env("KUBERNETES_URL"), kubernetesCA: env("KUBERNETES_CA_FILE"), kubernetesAuth: env("KUBERNETES_TOKEN_FILE"),
		baseDomain: env("BASE_DOMAIN"),
	}
	interval, ownRequests := env("POLL_INTERVAL"), env("OWN_REQUESTS")
	if err := errors.Join(errs...); err != nil {
		return config{}, err
	}
	var err error
	if c.pollInterval, err = time.ParseDuration(interval); err != nil || c.pollInterval < 5*time.Second {
		return config{}, fmt.Errorf("POLL_INTERVAL %q must be a duration of at least 5s", interval)
	}
	switch ownRequests {
	case "refused":
	case "allowed":
		c.selfApproval = true
	default:
		return config{}, fmt.Errorf("OWN_REQUESTS %q must be allowed or refused", ownRequests)
	}
	if strings.Count(c.repository, "/") != 1 {
		return config{}, fmt.Errorf("PLATFORM_REPOSITORY %q must be <owner>/<name>", c.repository)
	}
	if err := c.settings.Check(); err != nil {
		return config{}, fmt.Errorf("settings of Jira: %w", err)
	}
	return c, nil
}

// readSigningKey reads the Ed25519 key as openssl writes it (PKCS #8, PEM).
func readSigningKey(path string) (ed25519.PrivateKey, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read the signing key: %w", err)
	}
	block, _ := pem.Decode(content)
	if block == nil {
		return nil, fmt.Errorf("%s is no PEM", path)
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse the signing key in %s: %w", path, err)
	}
	key, ok := parsed.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("the signing key in %s is no Ed25519 key", path)
	}
	return key, nil
}
