package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

const testToken = "0123456789abcdef0123456789abcdef"

func headers(pairs ...string) http.Header {
	h := http.Header{}
	for i := 0; i < len(pairs); i += 2 {
		h.Add(pairs[i], pairs[i+1])
	}
	return h
}

func TestFromArgoCD(t *testing.T) {
	for name, test := range map[string]struct {
		header http.Header
		want   bool
	}{
		"the token":           {headers(headerToken, testToken), true},
		"no token":            {headers(), false},
		"empty":               {headers(headerToken, ""), false},
		"wrong":               {headers(headerToken, strings.ToUpper(testToken)), false},
		"unresolved, literal": {headers(headerToken, "$kargo-bridge:token"), false},
		"sent twice":          {headers(headerToken, testToken, headerToken, testToken), false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := fromArgoCD(test.header, testToken); got != test.want {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestCallerFrom(t *testing.T) {
	c, err := callerFrom(headers(headerApplication, "argocd-system:shop-prod", headerProject, "team-a",
		headerUsername, "alice", headerGroups, "team-a@idm,everyone@idm"))
	if err != nil {
		t.Fatal(err)
	}
	if c.user != "alice" || c.project != "team-a" || c.application != "shop-prod" || !slices.Equal(c.groups, []string{"team-a@idm", "everyone@idm"}) {
		t.Errorf("got %+v", c)
	}

	for name, header := range map[string]http.Header{
		"no project":          headers(headerApplication, "ns:app", headerUsername, "alice"),
		"two projects":        headers(headerApplication, "ns:app", headerUsername, "alice", headerProject, "team-a", headerProject, "team-b"),
		"project with a path": headers(headerApplication, "ns:app", headerUsername, "alice", headerProject, "../team-b"),
		"project with an account": headers(headerApplication, "ns:app", headerUsername, "alice",
			headerProject, "team-b:team"),
		"project with a new line": headers(headerApplication, "ns:app", headerUsername, "alice", headerProject, "team-a\nteam-b"),
		"no user":                 headers(headerApplication, "ns:app", headerProject, "team-a"),
		"no application":          headers(headerUsername, "alice", headerProject, "team-a"),
		"unqualified application": headers(headerApplication, "app", headerUsername, "alice", headerProject, "team-a"),
	} {
		t.Run(name, func(t *testing.T) {
			if c, err := callerFrom(header); err == nil {
				t.Errorf("accepted as %+v", c)
			}
		})
	}
}

func TestMayAct(t *testing.T) {
	members, admins := []string{"team-a@idm"}, []string{"platform@idm"}
	for name, test := range map[string]struct {
		groups []string
		want   bool
	}{
		"member":          {[]string{"everyone@idm", "team-a@idm"}, true},
		"platform admin":  {[]string{"platform@idm"}, true},
		"other team":      {[]string{"team-b@idm"}, false},
		"similar name":    {[]string{"team-a", "team-a@idm.example", "xteam-a@idm"}, false},
		"no group":        {nil, false},
		"an empty string": {[]string{""}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := mayAct(caller{groups: test.groups}, members, admins); got != test.want {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestMemberGroups(t *testing.T) {
	members, err := memberGroups(map[string]string{annotationClaims: `{"groups":["team-a@idm"]}`})
	if err != nil || !slices.Equal(members, []string{"team-a@idm"}) {
		t.Errorf("got %v, %v", members, err)
	}
	for name, annotations := range map[string]map[string]string{
		"missing": nil, "not JSON": {annotationClaims: "team-a@idm"},
	} {
		t.Run(name, func(t *testing.T) {
			if members, err := memberGroups(annotations); err == nil {
				t.Errorf("accepted as %v", members)
			}
		})
	}
}
