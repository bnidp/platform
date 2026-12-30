// Package request is a wanted change of catalog/teams: its type, the strict rules it must meet, who may make it
// without the platform team, and the signature that carries it to the workflow. The service in the cluster and the
// workflow run this same code.
package request

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
)

// Role is what a person may do with what the team has. The names are those of charts/team/values.schema.json.
type Role string

const (
	Admin  Role = "admin"
	Viewer Role = "viewer" // sees everything of the team, changes nothing
)

// Member is a person of a team. JiraAccount is the Atlassian account ID: opaque, never a name or an address.
type Member struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
	Role        Role   `json:"role,omitempty"` // empty in entries from before there were roles: an admin
	GitHub      string `json:"github,omitempty"`
	JiraAccount string `json:"jira,omitempty"`
}

func (m Member) isAdmin() bool { return m.Role == Admin || m.Role == "" }

// App is an app of a team: a new repository from Template, a folder Path of a shared Repository, or, with
// neither, the existing repository of its name.
type App struct {
	Name       string `json:"name"`
	Template   string `json:"template,omitempty"`
	Repository string `json:"repository,omitempty"`
	Path       string `json:"path,omitempty"`
}

// Team is one file of catalog/teams, as far as this service looks at it.
type Team struct {
	Name    string   `json:"team"`
	Members []Member `json:"members"`
	Apps    []App    `json:"apps"`
}

// ReadCatalog reads the files of catalog/teams as one JSON array.
func ReadCatalog(from io.Reader) ([]Team, error) {
	var teams []Team
	if err := json.NewDecoder(from).Decode(&teams); err != nil {
		return nil, fmt.Errorf("read the catalog: %w", err)
	}
	return teams, nil
}

// FindTeam returns the entry of a team, and whether there is one.
func FindTeam(catalog []Team, name string) (Team, bool) {
	i := slices.IndexFunc(catalog, func(t Team) bool { return t.Name == name })
	if i < 0 {
		return Team{}, false
	}
	return catalog[i], true
}

// FindPerson returns the person a Jira account belongs to, with the team. platform:pack makes sure it is one.
func FindPerson(catalog []Team, account string) (Member, Team, bool) {
	for _, team := range catalog {
		for _, member := range team.Members {
			if account != "" && member.JiraAccount == account {
				return member, team, true
			}
		}
	}
	return Member{}, Team{}, false
}

func (t Team) app(name string) (App, bool) {
	i := slices.IndexFunc(t.Apps, func(a App) bool { return a.Name == name })
	if i < 0 {
		return App{}, false
	}
	return t.Apps[i], true
}

func (t Team) member(name string) (Member, bool) {
	i := slices.IndexFunc(t.Members, func(m Member) bool { return m.Name == name })
	if i < 0 {
		return Member{}, false
	}
	return t.Members[i], true
}

// onlyAdmin tells whether a team would have no admin without this person.
func (t Team) onlyAdmin(name string) bool {
	return !slices.ContainsFunc(t.Members, func(m Member) bool { return m.isAdmin() && m.Name != name })
}
