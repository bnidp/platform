package jira

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bnidp/platform/extensions/jira/request"
)

// Names of what a project has. They are the same on every site; numbers are looked up.
const (
	FieldTeam        = "Platform team"
	FieldDescription = "Platform team description"
	FieldMembers     = "Platform members"
	FieldApp         = "Platform app"
	FieldRepository  = "Platform repository"
	FieldFolder      = "Platform folder"

	TypeLogin = "Platform: sign-in"

	StatusNew      = "To Do"
	StatusWaiting  = "Waiting for approval"
	StatusFix      = "Needs a correction"
	StatusProgress = "In Progress"
	StatusDone     = "Done"
	StatusRejected = "Rejected"

	// LevelPerson is the issue security level of a sign-in ticket: its assignee and the service.
	LevelPerson = "Only this person"

	RepositoryExisting = "Existing repository of this name"
	RepositoryFolder   = "Folder of an existing repository"
	RepositoryNew      = "New, from " // and the template
)

// Types are the kinds of request, by issue type.
var Types = map[string]request.Action{
	"Platform: new team":      request.NewTeam,
	"Platform: remove team":   request.RemoveTeam,
	"Platform: add app":       request.AddApp,
	"Platform: remove app":    request.RemoveApp,
	"Platform: add person":    request.AddPerson,
	"Platform: remove person": request.RemovePerson,
	"Platform: change role":   request.SetRole,
}

// Settings are what an installation decides, in settings.json next to email and api-token.
type Settings struct {
	Site          string `json:"site"`          // https://<name>.atlassian.net
	API           string `json:"api"`           // the same, or https://api.atlassian.com/ex/jira/<cloud id> for a scoped token
	Project       string `json:"project"`       // its key
	ApproverGroup string `json:"approverGroup"` // whose members approve
}

var (
	site    = regexp.MustCompile(`^https://[a-z0-9][a-z0-9-]*\.atlassian\.net$`)
	gateway = regexp.MustCompile(`^https://api\.atlassian\.com/ex/jira/[0-9a-f-]{36}$`)
	project = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,9}$`)
	group   = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9 ._-]{0,99}$`)
)

// Check returns what is wrong with the settings.
func (s Settings) Check() error {
	var errs []error
	if !site.MatchString(s.Site) {
		errs = append(errs, fmt.Errorf("site must match %s", site))
	}
	if s.API != s.Site && !gateway.MatchString(s.API) {
		errs = append(errs, fmt.Errorf("api must be the site or match %s", gateway))
	}
	if !project.MatchString(s.Project) {
		errs = append(errs, fmt.Errorf("project must match %s", project))
	}
	if !group.MatchString(s.ApproverGroup) {
		errs = append(errs, fmt.Errorf("approverGroup must match %s", group))
	}
	return errors.Join(errs...)
}

// APIHost is the one host the service talks to.
func (s Settings) APIHost() (string, error) {
	parsed, err := url.Parse(s.API)
	if err != nil {
		return "", fmt.Errorf("api is no URL: %w", err)
	}
	return parsed.Host, nil
}

// ReadSettings reads settings.json of a directory.
func ReadSettings(directory string) (Settings, error) {
	path := filepath.Join(directory, "settings.json")
	file, err := os.Open(path)
	if err != nil {
		return Settings{}, fmt.Errorf("open the settings: %w", err)
	}
	defer func() { _ = file.Close() }()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var s Settings
	if err := decoder.Decode(&s); err != nil {
		return Settings{}, fmt.Errorf("decode %s: %w", path, err)
	}
	if err := s.Check(); err != nil {
		return Settings{}, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// ReadAuthorization reads email and api-token of a directory.
func ReadAuthorization(directory string) (string, error) {
	read := func(name string) (string, error) {
		content, err := os.ReadFile(filepath.Join(directory, name))
		if err != nil {
			return "", fmt.Errorf("read the credentials of the Jira account: %w", err)
		}
		value := strings.TrimSpace(string(content))
		if value == "" || strings.ContainsAny(value, " \r\n") {
			return "", fmt.Errorf("%s in %s is empty or more than one word", name, directory)
		}
		return value, nil
	}
	email, emailErr := read("email")
	token, tokenErr := read("api-token")
	if err := errors.Join(emailErr, tokenErr); err != nil {
		return "", err
	}
	return BasicAuthorization(email, token), nil
}
