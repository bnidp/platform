package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
)

const (
	headerToken       = "Kargo-Bridge-Token"
	headerApplication = "Argocd-Application-Name"
	headerProject     = "Argocd-Project-Name"
	headerUsername    = "Argocd-Username"
	headerGroups      = "Argocd-User-Groups"

	// Kargo's own mapping from the groups of a person to a ServiceAccount (charts/team).
	annotationClaims = "rbac.kargo.akuity.io/claims"

	minTokenLength = 32
)

// The name of a team as docs/contracts.md defines it. It becomes a namespace and a part of the name
// that is impersonated, so nothing else may get through.
var teamName = regexp.MustCompile(`^[a-z][a-z0-9-]{1,18}[a-z0-9]$`)

// caller is what Argo CD verified: who asks, and an Application this person may see, with its project.
type caller struct {
	user        string
	groups      []string
	application string
	project     string
}

func readToken(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read the token shared with Argo CD: %w", err)
	}
	token := strings.TrimSpace(string(content))
	if len(token) < minTokenLength {
		return "", fmt.Errorf("the token in %s has %d characters, at least %d are needed", path, len(token), minTokenLength)
	}
	return token, nil
}

// fromArgoCD tells whether the request carries the token that only Argo CD adds.
func fromArgoCD(header http.Header, token string) bool {
	values := header.Values(headerToken)
	if len(values) != 1 {
		return false
	}
	got, want := sha256.Sum256([]byte(values[0])), sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(got[:], want[:]) == 1
}

func single(header http.Header, name string) (string, error) {
	values := header.Values(name)
	if len(values) != 1 || values[0] == "" {
		return "", fmt.Errorf("header %s: want exactly one value, got %d", name, len(values))
	}
	return values[0], nil
}

// callerFrom reads the identity from the headers Argo CD sets. Call it after fromArgoCD only.
func callerFrom(header http.Header) (caller, error) {
	project, err := single(header, headerProject)
	if err != nil {
		return caller{}, err
	}
	if !teamName.MatchString(project) {
		return caller{}, fmt.Errorf("header %s: %q is not the name of a team", headerProject, project)
	}
	qualified, err := single(header, headerApplication)
	if err != nil {
		return caller{}, err
	}
	_, application, found := strings.Cut(qualified, ":")
	if !found || application == "" {
		return caller{}, fmt.Errorf("header %s: %q is not <namespace>:<name>", headerApplication, qualified)
	}
	user, err := single(header, headerUsername)
	if err != nil {
		return caller{}, err
	}
	return caller{user: user, groups: groupsFrom(header), application: application, project: project}, nil
}

// groupsFrom splits what Argo CD joined with commas. A person without a group has no header.
func groupsFrom(header http.Header) []string {
	values := header.Values(headerGroups)
	if len(values) != 1 {
		return nil
	}
	return slices.DeleteFunc(strings.Split(values[0], ","), func(group string) bool { return group == "" })
}

// members are the groups of a team, by the role of who is in them.
type members struct {
	admins  []string
	viewers []string
}

// groupsOf reads the groups Kargo itself maps to a ServiceAccount.
func groupsOf(annotations map[string]string) ([]string, error) {
	var claims map[string][]string
	if err := json.Unmarshal([]byte(annotations[annotationClaims]), &claims); err != nil {
		return nil, fmt.Errorf("annotation %s: %w", annotationClaims, err)
	}
	return claims["groups"], nil
}

func (c caller) inOneOf(groups []string) bool {
	return slices.ContainsFunc(c.groups, func(group string) bool { return slices.Contains(groups, group) })
}

// mayAct tells whether the caller may change something in the project: admins of the team, and platform admins.
func mayAct(c caller, team members, platformAdmins []string) bool {
	return c.inOneOf(team.admins) || c.inOneOf(platformAdmins)
}

// maySee tells whether the caller may see everything of the project: who may change it, and viewers of the team.
// Everyone else that Argo CD lets through sees the pipeline of one Application.
func maySee(c caller, team members, platformAdmins []string) bool {
	return mayAct(c, team, platformAdmins) || c.inOneOf(team.viewers)
}
