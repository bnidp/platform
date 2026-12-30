package request

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Action is what a request does with the catalog.
type Action string

const (
	NewTeam      Action = "new-team"
	RemoveTeam   Action = "remove-team"
	AddApp       Action = "add-app"
	RemoveApp    Action = "remove-app"
	AddPerson    Action = "add-person"
	RemovePerson Action = "remove-person"
	SetRole      Action = "set-role"
)

// Request is one change of one team.
type Request struct {
	Action      Action   `json:"action"`
	Team        string   `json:"team"`
	Description string   `json:"description,omitempty"` // new-team
	Members     []Member `json:"members,omitempty"`     // new-team, add-person: exactly one
	App         *App     `json:"app,omitempty"`         // new-team: optional, add-app
	Name        string   `json:"name,omitempty"`        // remove-app: the app, remove-person and set-role: the person
	Role        Role     `json:"role,omitempty"`        // set-role: the new one
}

// Problem is what is wrong with a request. It names the field and the rule, and never repeats the value: it is
// shown on the ticket.
type Problem struct {
	Field string
	Rule  string
}

func (p Problem) Error() string { return p.Field + ": " + p.Rule }

const (
	maxMembers = 20
	// A team with this many apps needs approval for one more: every app is a repository and namespaces' worth
	// of objects, and an account can be stolen.
	maxAppsWithoutApproval = 20
)

// Templates are those charts/team/values.schema.json offers.
var Templates = []string{
	"dotnet-app-template", "go-app-template", "java-app-template",
	"node-app-template", "python-app-template", "rust-app-template",
}

// pattern is a rule, and the words for it on a ticket.
type pattern struct {
	expression *regexp.Regexp
	rule       string
}

// The expressions of charts/team/values.schema.json. In Go, $ is the end of the text.
var (
	teamName     = pattern{regexp.MustCompile(`^[a-z][a-z0-9-]{1,18}[a-z0-9]$`), "must be 3 to 20 lower case letters, digits or dashes, and begin with a letter, for example payments"}
	reservedTeam = regexp.MustCompile(`^(default|platform)$|^kube-|-(system|staging|prod|preview|viewers)$`)
	appName      = pattern{regexp.MustCompile(`^[a-z][a-z0-9-]{1,38}[a-z0-9]$`), "must be 3 to 40 lower case letters, digits or dashes, and begin with a letter, for example invoices"}
	reservedApp  = regexp.MustCompile(`^(platform|gitops|[a-z]+-app-template)$`)
	folder       = pattern{regexp.MustCompile(`^[a-z0-9][a-z0-9-]*(/[a-z0-9][a-z0-9-]*)*$`), "must be a repository and a folder of lower case letters, digits and dashes, for example demo-apps/apps/invoices"}
	personName   = pattern{regexp.MustCompile(`^[a-z][a-z0-9]{1,30}$`), "a name for sign-in must be 2 to 31 lower case letters or digits, and begin with a letter, for example carol"}
	githubLogin  = regexp.MustCompile(`^[a-zA-Z0-9](-?[a-zA-Z0-9]){0,38}$`)
	description  = pattern{regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9 ,.()/-]{0,99}$`), "must be 1 to 100 letters, digits, spaces or , . ( ) / - and begin with a letter or digit, for example Payments and invoices"}
	jiraAccount  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9:_-]{9,127}$`)
)

// Names are written in any alphabet: refuse what means something to YAML, Markdown or a shell instead.
const notInDisplayName = "[]<>@$`\"\\{}|*_#&;:!"

func displayNameAllowed(name string) bool {
	return name != "" && strings.TrimSpace(name) == name && utf8.ValidString(name) && utf8.RuneCountInString(name) <= 100 &&
		!strings.ContainsAny(name, notInDisplayName) &&
		!strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

func matches(field, value string, wanted pattern) error {
	if value == "" {
		return Problem{field, "is empty. It " + strings.TrimPrefix(wanted.rule, "a name for sign-in ")}
	}
	if !wanted.expression.MatchString(value) {
		return Problem{field, wanted.rule}
	}
	if yamlBoolean(value) {
		return Problem{field, "this word means true or false in YAML"}
	}
	return nil
}

// yamlBoolean: Helm reads YAML 1.1, where these words without quotes are no text.
func yamlBoolean(value string) bool {
	return slices.Contains([]string{"y", "n", "yes", "no", "on", "off"}, strings.ToLower(value))
}

func first(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func checkTeamName(name string) error {
	if err := matches("Team", name, teamName); err != nil {
		return err
	}
	if reservedTeam.MatchString(name) {
		return Problem{"Team", "this name is reserved by the platform"}
	}
	return nil
}

func checkRepositoryName(field, name string) error {
	if err := matches(field, name, appName); err != nil {
		return err
	}
	if reservedApp.MatchString(name) {
		return Problem{field, "this name is a repository of the platform"}
	}
	return nil
}

func checkApp(app App) error {
	if err := checkRepositoryName("App", app.Name); err != nil {
		return err
	}
	switch {
	case app.Template != "":
		if app.Repository != "" || app.Path != "" {
			return Problem{"Repository", "a template makes a repository of its own, so it does not go with a folder"}
		}
		if !slices.Contains(Templates, app.Template) {
			return Problem{"Repository", "must be one of the templates"}
		}
	case app.Repository != "" || app.Path != "":
		if err := first(checkRepositoryName("Folder", app.Repository), matches("Folder", app.Path, folder)); err != nil {
			return err
		}
		if len(app.Path) > 100 || app.Path[strings.LastIndex(app.Path, "/")+1:] != app.Name {
			return Problem{"Folder", "the last part must be the name of the app, and the whole at most 100 characters"}
		}
	}
	return nil
}

func checkRole(field string, role Role) error {
	if role != Admin && role != Viewer {
		return Problem{field, "the role must be admin, who may change what the team has, or viewer, who only sees it"}
	}
	return nil
}

func checkMember(m Member) error {
	if err := first(matches("Members", m.Name, personName), checkRole("Members", m.Role)); err != nil {
		return err
	}
	if !displayNameAllowed(m.DisplayName) || yamlBoolean(m.DisplayName) {
		return Problem{"Members", "a display name is empty, too long, has special characters or means true or false in YAML"}
	}
	if m.GitHub != "" && !githubLogin.MatchString(m.GitHub) {
		return Problem{"Members", "a GitHub login has only letters, digits and single dashes, at most 39: the name in the address of the profile, without @"}
	}
	if m.JiraAccount != "" && !jiraAccount.MatchString(m.JiraAccount) {
		return Problem{"Members", "a mention is not a Jira account"}
	}
	return nil
}

// checkMembers compares new people with each other, with their team and with everybody else.
func checkMembers(catalog []Team, team Team, added []Member) error {
	for i, m := range added {
		if err := checkMember(m); err != nil {
			return err
		}
		for _, other := range catalog {
			if _, found := other.member(m.Name); found {
				return Problem{"Members", "somebody with this sign-in name is in the catalog; a person is in one team"}
			}
		}
		if _, _, found := FindPerson(catalog, m.JiraAccount); found {
			return Problem{"Members", "a mentioned Jira account belongs to another person in the catalog"}
		}
		for _, other := range slices.Concat(team.Members, added[:i]) {
			switch {
			case other.Name == m.Name:
				return Problem{"Members", "a sign-in name appears more than once"}
			case m.GitHub != "" && strings.EqualFold(other.GitHub, m.GitHub):
				return Problem{"Members", "a GitHub login appears more than once in the team"}
			case m.JiraAccount != "" && other.JiraAccount == m.JiraAccount:
				return Problem{"Members", "a Jira account is mentioned more than once"}
			}
		}
	}
	return nil
}

// checkAppIsNew: names of apps are unique, and a repository of one app is not shared as well.
func checkAppIsNew(catalog []Team, app App) error {
	for _, team := range catalog {
		for _, other := range team.Apps {
			switch {
			case other.Name == app.Name:
				return Problem{"App", "an app of this name is in the catalog"}
			case app.Repository != "" && other.Repository == "" && other.Name == app.Repository:
				return Problem{"Folder", "this repository belongs to one app, so it cannot be shared"}
			case app.Repository == "" && other.Repository == app.Name:
				return Problem{"App", "a shared repository has this name"}
			}
		}
	}
	return nil
}

// onlyFields refuses what does not belong to the action, so that nobody approves something that is then ignored.
func (r Request) onlyFields() error {
	allowed := map[Action]struct{ description, members, app, name, role bool }{
		NewTeam: {description: true, members: true, app: true}, RemoveTeam: {}, AddApp: {app: true}, RemoveApp: {name: true},
		AddPerson: {members: true}, RemovePerson: {name: true}, SetRole: {name: true, role: true},
	}
	fields, known := allowed[r.Action]
	if !known {
		return Problem{"Request", "no such kind of request"}
	}
	if (r.Description != "" && !fields.description) || (len(r.Members) > 0 && !fields.members) ||
		(r.App != nil && !fields.app) || (r.Name != "" && !fields.name) || (r.Role != "" && !fields.role) {
		return Problem{"Request", "has fields that do not belong to this kind of request"}
	}
	return nil
}

// Check returns the first Problem of a request, or nil when it can be applied to this catalog.
func Check(r Request, catalog []Team) error {
	if err := first(r.onlyFields(), checkTeamName(r.Team)); err != nil {
		return err
	}
	team, exists := FindTeam(catalog, r.Team)
	if r.Action == NewTeam {
		if exists {
			return Problem{"Team", "this team exists already"}
		}
		if len(r.Members) == 0 || len(r.Members) > maxMembers {
			return Problem{"Members", fmt.Sprintf("a new team has 1 to %d people", maxMembers)}
		}
		if err := first(matches("Description", r.Description, description), checkMembers(catalog, team, r.Members)); err != nil {
			return err
		}
		if !slices.ContainsFunc(r.Members, Member.isAdmin) {
			return Problem{"Members", "a team has at least one admin"}
		}
		if r.App == nil {
			return nil
		}
		return first(checkApp(*r.App), checkAppIsNew(catalog, *r.App))
	}
	if !exists {
		return Problem{"Team", "no such team in the catalog"}
	}
	switch r.Action {
	case AddApp:
		if r.App == nil {
			return Problem{"App", "is missing"}
		}
		return first(checkApp(*r.App), checkAppIsNew(catalog, *r.App))
	case RemoveApp:
		if err := matches("App", r.Name, appName); err != nil {
			return err
		}
		if _, found := team.app(r.Name); !found {
			return Problem{"App", "the team has no such app"}
		}
	case AddPerson:
		if len(r.Members) != 1 {
			return Problem{"Members", "name exactly one person"}
		}
		return checkMembers(catalog, team, r.Members)
	case RemovePerson:
		if err := matches("Person", r.Name, personName); err != nil {
			return err
		}
		if _, found := team.member(r.Name); !found {
			return Problem{"Person", "the team has no such person"}
		}
		if team.onlyAdmin(r.Name) {
			return Problem{"Person", "a team keeps at least one admin: add another one first, or remove the team"}
		}
	case SetRole:
		if err := first(matches("Person", r.Name, personName), checkRole("Role", r.Role)); err != nil {
			return err
		}
		member, found := team.member(r.Name)
		if !found {
			return Problem{"Person", "the team has no such person"}
		}
		if member.isAdmin() == (r.Role == Admin) {
			return Problem{"Role", "this person has this role already"}
		}
		if r.Role == Viewer && team.onlyAdmin(r.Name) {
			return Problem{"Person", "a team keeps at least one admin: make somebody else an admin first"}
		}
	case RemoveTeam:
		if len(team.Apps) > 0 {
			return Problem{"Team", "it still has apps, and Argo CD deletes them with the rights of the team: remove them first"}
		}
	}
	return nil
}

// Applied tells whether the catalog is already as the request wants it.
func Applied(r Request, catalog []Team) bool {
	team, exists := FindTeam(catalog, r.Team)
	switch r.Action {
	case NewTeam:
		return exists
	case RemoveTeam:
		return !exists
	case AddApp:
		app, found := team.app(r.App.Name)
		return found && app == *r.App
	case RemoveApp:
		_, found := team.app(r.Name)
		return !found
	case AddPerson:
		member, found := team.member(r.Members[0].Name)
		return found && member == r.Members[0]
	case RemovePerson:
		_, found := team.member(r.Name)
		return !found
	case SetRole:
		member, found := team.member(r.Name)
		return found && member.isAdmin() == (r.Role == Admin)
	default:
		return false
	}
}

// OwnApps tells whether a request changes nothing but apps that belong to the team alone: a new repository from a
// template, or the end of an app in a repository of its own. An existing repository gives the team write access to
// something that may be somebody else's, and a shared one is.
func OwnApps(r Request, catalog []Team) bool {
	team, exists := FindTeam(catalog, r.Team)
	if !exists {
		return false
	}
	switch r.Action {
	case AddApp:
		return r.App != nil && r.App.Template != "" && len(team.Apps) < maxAppsWithoutApproval
	case RemoveApp:
		app, found := team.app(r.Name)
		return found && app.Repository == ""
	default:
		return false
	}
}

// NeedsApproval tells whether the platform team has to approve what this Jira account asks for.
func NeedsApproval(r Request, catalog []Team, account string) bool {
	person, team, found := FindPerson(catalog, account)
	return !found || team.Name != r.Team || !person.isAdmin() || !OwnApps(r, catalog)
}
