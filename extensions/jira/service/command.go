package main

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/bnidp/platform/extensions/jira/jira"
	"github.com/bnidp/platform/extensions/jira/request"
)

const (
	verbApprove    = "/approve"
	verbReject     = "/reject"
	verbRetry      = "/retry"
	verbHelp       = "/help"
	verbResetLogin = "/reset-login"
)

// command is a comment whose first character is a slash. A change has the request it asks for.
type command struct {
	verb   string
	change *request.Request
}

var (
	errNotACommand = errors.New("not a command")
	reason         = regexp.MustCompile(`^.{3,200}$`)
)

// parseCommand understands one comment. It returns errNotACommand for what is none, and another error for what
// begins like one: that is answered with the help.
func parseCommand(body jira.Node, team string) (command, error) {
	lines, err := jira.Lines(body)
	if err != nil || len(lines) == 0 || !strings.HasPrefix(lines[0], "/") {
		return command{}, errNotACommand
	}
	if len(lines) != 1 {
		return command{}, errors.New("a command is one line")
	}
	verb, rest, _ := strings.Cut(lines[0], " ")
	rest = strings.TrimSpace(rest)
	words := strings.Fields(rest)
	wrong := fmt.Errorf("%s is not written like this", verb)
	change := func(r request.Request) (command, error) {
		r.Team = team
		return command{verb: verb, change: &r}, nil
	}
	switch verb {
	case verbApprove, verbRetry, verbHelp, verbResetLogin, "/remove-team":
		if rest != "" {
			return command{}, wrong
		}
		if verb == "/remove-team" {
			return change(request.Request{Action: request.RemoveTeam})
		}
		return command{verb: verb}, nil
	case verbReject:
		if !reason.MatchString(rest) {
			return command{}, wrong
		}
		return command{verb: verb}, nil
	case "/add-app":
		if len(words) != 2 {
			return command{}, wrong
		}
		app := request.App{Name: words[0]}
		repository, path, shared := strings.Cut(words[1], "/")
		switch {
		case shared:
			app.Repository, app.Path = repository, path
		case words[1] != "existing":
			app.Template = words[1]
		}
		return change(request.Request{Action: request.AddApp, App: &app})
	case "/remove-app", "/remove-person":
		if len(words) != 1 {
			return command{}, wrong
		}
		return change(request.Request{Action: request.Action(verb[1:]), Name: words[0]})
	case "/set-role":
		if len(words) != 2 {
			return command{}, wrong
		}
		return change(request.Request{Action: request.SetRole, Name: words[0], Role: request.Role(words[1])})
	case "/add-person":
		member, err := parseMember(rest)
		if err != nil {
			return command{}, wrong
		}
		return change(request.Request{Action: request.AddPerson, Members: []request.Member{member}})
	default:
		return command{}, errors.New("no such command")
	}
}

const memberForm = "one person per line: name, Display Name, admin or viewer, GitHub login or -, and if the person uses Jira an @mention"

// parseMember reads: name, Display Name, role, github-login[, @mention]. What each may be is checked with the request.
func parseMember(line string) (request.Member, error) {
	parts := strings.Split(line, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	if len(parts) != 4 && len(parts) != 5 {
		return request.Member{}, request.Problem{Field: "Members", Rule: memberForm}
	}
	member := request.Member{Name: parts[0], DisplayName: parts[1], Role: request.Role(parts[2]), GitHub: parts[3]}
	if member.GitHub == "-" {
		member.GitHub = ""
	}
	if len(parts) == 5 {
		account, started := strings.CutPrefix(parts[4], jira.MentionStart)
		account, ended := strings.CutSuffix(account, jira.MentionEnd)
		if !started || !ended {
			return request.Member{}, request.Problem{Field: "Members", Rule: "the last part must be a mention: type @ and choose the person"}
		}
		member.JiraAccount = account
	}
	return member, nil
}

// form is what the fields of a ticket say.
type form struct {
	Type        string     `json:"type"`
	Team        string     `json:"team"`
	Description string     `json:"description"`
	Members     *jira.Node `json:"members"`
	App         string     `json:"app"`
	Repository  string     `json:"repository"`
	Folder      string     `json:"folder"`
}

func (f form) app() (*request.App, error) {
	app := request.App{Name: strings.TrimSpace(f.App)}
	folder := strings.TrimSpace(f.Folder)
	if folder != "" && f.Repository != jira.RepositoryFolder {
		return nil, request.Problem{Field: "Folder", Rule: "needs the answer '" + jira.RepositoryFolder + "' in the field Repository"}
	}
	template, fromTemplate := strings.CutPrefix(f.Repository, jira.RepositoryNew)
	switch {
	case fromTemplate:
		app.Template = template
	case f.Repository == jira.RepositoryFolder:
		repository, path, found := strings.Cut(folder, "/")
		if !found {
			return nil, request.Problem{Field: "Folder", Rule: "must be the repository, a slash and the folder in it"}
		}
		app.Repository, app.Path = repository, path
	case f.Repository != jira.RepositoryExisting:
		return nil, request.Problem{Field: "Repository", Rule: "choose one of the answers"}
	}
	return &app, nil
}

func (f form) lines() ([]string, error) {
	if f.Members == nil {
		return nil, nil
	}
	lines, err := jira.Lines(*f.Members)
	if err != nil {
		return nil, request.Problem{Field: "Members", Rule: "only text and mentions are understood"}
	}
	return lines, nil
}

func (f form) members() ([]request.Member, error) {
	lines, err := f.lines()
	if err != nil {
		return nil, err
	}
	members := make([]request.Member, 0, len(lines))
	for _, line := range lines {
		member, err := parseMember(line)
		if err != nil {
			return nil, err
		}
		members = append(members, member)
	}
	return members, nil
}

// request reads the form of one issue type. Fields that type does not show are ignored: nobody sees them.
func (f form) request() (request.Request, error) {
	r := request.Request{Action: jira.Types[f.Type], Team: strings.TrimSpace(f.Team)}
	var err error
	switch r.Action {
	case request.NewTeam:
		r.Description = strings.TrimSpace(f.Description)
		if r.Members, err = f.members(); err != nil {
			return r, err
		}
		if strings.TrimSpace(f.App) != "" {
			r.App, err = f.app()
		}
	case request.AddApp:
		r.App, err = f.app()
	case request.RemoveApp:
		r.Name = strings.TrimSpace(f.App)
	case request.AddPerson:
		r.Members, err = f.members()
	case request.RemovePerson:
		var lines []string
		if lines, err = f.lines(); err == nil && len(lines) != 1 {
			err = request.Problem{Field: "Members", Rule: "only the sign-in name of one person"}
		}
		if err == nil {
			r.Name = lines[0]
		}
	case request.SetRole:
		var lines []string
		if lines, err = f.lines(); err != nil {
			return r, err
		}
		name, role, found := strings.Cut(strings.Join(lines, "\n"), ",")
		if !found || len(lines) != 1 {
			return r, request.Problem{Field: "Members", Rule: "one line: the sign-in name of one person, a comma, and admin or viewer"}
		}
		r.Name, r.Role = strings.TrimSpace(name), request.Role(strings.TrimSpace(role))
	}
	return r, err
}

// planLines shows a checked request as the lines it changes in the catalog.
func planLines(r request.Request) string {
	app := func(a request.App) string {
		switch {
		case a.Template != "":
			return "+ app " + a.Name + ": new repository from " + a.Template
		case a.Repository != "":
			return "+ app " + a.Name + ": folder " + a.Path + " of the repository " + a.Repository
		default:
			return "+ app " + a.Name + ": the existing repository of this name"
		}
	}
	person := func(m request.Member) string {
		return "+ person " + m.Name + ": " + m.DisplayName + ", role: " + string(m.Role) + ", GitHub: " + orNone(m.GitHub) + ", Jira: " + orNone(m.JiraAccount)
	}
	lines := []string{"team " + r.Team}
	switch r.Action {
	case request.NewTeam:
		lines = []string{"+ team " + r.Team + ": " + r.Description}
	case request.RemoveTeam:
		lines = []string{"- team " + r.Team + ", with its namespaces and every database in them"}
	case request.RemoveApp:
		lines = append(lines, "- app "+r.Name)
	case request.RemovePerson:
		lines = append(lines, "- person "+r.Name)
	case request.SetRole:
		lines = append(lines, "~ person "+r.Name+": role "+string(r.Role))
	}
	for _, member := range r.Members {
		lines = append(lines, person(member))
	}
	if r.App != nil {
		lines = append(lines, app(*r.App))
	}
	return strings.Join(lines, "\n")
}

func orNone(value string) string {
	if value == "" {
		return "none"
	}
	return value
}

// accounts are the Jira accounts a request gives an identity to: they are mentioned, so that the approver sees who
// they are for Jira and not only what the ticket calls them.
func accounts(r request.Request) []request.Member {
	return slices.DeleteFunc(slices.Clone(r.Members), func(m request.Member) bool { return m.JiraAccount == "" })
}
