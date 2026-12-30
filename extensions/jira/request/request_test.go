package request

import (
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"
	"time"
)

const carol, dave, erin = "712020:0a1b2c3d-carol", "712020:0a1b2c3d-dave0", "712020:0a1b2c3d-erin0"

func catalog() []Team {
	return []Team{
		{Name: "payments", Members: []Member{{Name: "carol", DisplayName: "Carol", GitHub: "carol-gh", JiraAccount: carol}},
			Apps: []App{{Name: "ledger", Template: "go-app-template"}, {Name: "invoices", Repository: "tools", Path: "apps/invoices"}}},
		{Name: "shop", Members: []Member{{Name: "dave", DisplayName: "Dave", JiraAccount: dave}, {Name: "erin", DisplayName: "Erin", Role: Viewer, JiraAccount: erin}}},
	}
}

func newTeam(change func(*Request)) Request {
	r := Request{Action: NewTeam, Team: "search", Description: "Search team",
		Members: []Member{{Name: "frank", DisplayName: "Fränk Ünal", Role: Admin, GitHub: "frank-gh", JiraAccount: "712020:frank-frank"}},
		App:     &App{Name: "finder", Template: "go-app-template"}}
	change(&r)
	return r
}

func addApp(app App) Request { return Request{Action: AddApp, Team: "payments", App: &app} }

func TestCheck(t *testing.T) {
	person := func(m Member) Request { return Request{Action: AddPerson, Team: "payments", Members: []Member{m}} }
	role := func(name string, wanted Role) Request {
		return Request{Action: SetRole, Team: "shop", Name: name, Role: wanted}
	}
	for name, test := range map[string]struct {
		request Request
		field   string // empty: it is valid
	}{
		"a new team":                      {newTeam(func(*Request) {}), ""},
		"a new team without an app":       {newTeam(func(r *Request) { r.App = nil }), ""},
		"a team that exists":              {newTeam(func(r *Request) { r.Team = "shop" }), "Team"},
		"a reserved team":                 {newTeam(func(r *Request) { r.Team = "kube-system" }), "Team"},
		"a team like a namespace":         {newTeam(func(r *Request) { r.Team = "shop-prod" }), "Team"},
		"a path as a team":                {newTeam(func(r *Request) { r.Team = "../../x" }), "Team"},
		"a second line in the team":       {newTeam(func(r *Request) { r.Team = "search\nx: y" }), "Team"},
		"an expression in a description":  {newTeam(func(r *Request) { r.Description = "${{ github.token }}" }), "Description"},
		"a template in a description":     {newTeam(func(r *Request) { r.Description = "{{ .Values }}" }), "Description"},
		"no people":                       {newTeam(func(r *Request) { r.Members = nil }), "Members"},
		"too many people":                 {newTeam(func(r *Request) { r.Members = make([]Member, 21) }), "Members"},
		"a person of another team":        {newTeam(func(r *Request) { r.Members[0].Name = "carol" }), "Members"},
		"a Jira account of somebody else": {newTeam(func(r *Request) { r.Members[0].JiraAccount = carol }), "Members"},
		"markup in a display name":        {newTeam(func(r *Request) { r.Members[0].DisplayName = "<b>x</b>" }), "Members"},
		"a direction mark in a name":      {newTeam(func(r *Request) { r.Members[0].DisplayName = "x\u202ey" }), "Members"},
		"a line break in a name":          {newTeam(func(r *Request) { r.Members[0].DisplayName = "x\ny" }), "Members"},
		"a name that is no text in YAML":  {newTeam(func(r *Request) { r.Members[0].DisplayName = "No" }), "Members"},
		"the same person twice":           {newTeam(func(r *Request) { r.Members = append(r.Members, r.Members[0]) }), "Members"},
		"nobody but viewers":              {newTeam(func(r *Request) { r.Members[0].Role = Viewer }), "Members"},
		"a person without a role":         {newTeam(func(r *Request) { r.Members[0].Role = "" }), "Members"},
		"a role that does not exist":      {newTeam(func(r *Request) { r.Members[0].Role = "owner" }), "Members"},
		"a team like a group":             {newTeam(func(r *Request) { r.Team = "shop-viewers" }), "Team"},
		"a role that does not belong":     {newTeam(func(r *Request) { r.Role = Admin }), "Request"},
		"a name that does not belong":     {newTeam(func(r *Request) { r.Name = "x" }), "Request"},
		"an unknown action":               {Request{Action: "set-quota", Team: "shop"}, "Request"},

		"an app from a template":          {addApp(App{Name: "refunds", Template: "go-app-template"}), ""},
		"an app that exists elsewhere":    {addApp(App{Name: "refunds"}), ""},
		"an app in a folder":              {addApp(App{Name: "refunds", Repository: "tools", Path: "apps/refunds"}), ""},
		"an app of the same name":         {addApp(App{Name: "ledger", Template: "go-app-template"}), "App"},
		"a repository of the platform":    {addApp(App{Name: "gitops"}), "App"},
		"a template as an app":            {addApp(App{Name: "go-app-template"}), "App"},
		"the shared repository as an app": {addApp(App{Name: "tools"}), "App"},
		"an app's repository, shared":     {addApp(App{Name: "refunds", Repository: "ledger", Path: "refunds"}), "Folder"},
		"another template":                {addApp(App{Name: "refunds", Template: "evil/template"}), "Repository"},
		"a template and a folder":         {addApp(App{Name: "refunds", Template: "go-app-template", Repository: "tools", Path: "refunds"}), "Repository"},
		"a folder of another name":        {addApp(App{Name: "refunds", Repository: "tools", Path: "apps/other"}), "Folder"},
		"a way out of the folder":         {addApp(App{Name: "refunds", Repository: "tools", Path: "../refunds"}), "Folder"},
		"a repository without a folder":   {addApp(App{Name: "refunds", Repository: "tools"}), "Folder"},
		"no app":                          {Request{Action: AddApp, Team: "payments"}, "App"},
		"an app of no team":               {Request{Action: AddApp, Team: "nobody", App: &App{Name: "refunds"}}, "Team"},

		"a person":                      {person(Member{Name: "gina", DisplayName: "Gina", Role: Viewer}), ""},
		"a GitHub login of the team":    {person(Member{Name: "gina", DisplayName: "Gina", Role: Viewer, GitHub: "Carol-GH"}), "Members"},
		"a GitHub login with a slash":   {person(Member{Name: "gina", DisplayName: "Gina", Role: Viewer, GitHub: "a/b"}), "Members"},
		"remove the last person":        {Request{Action: RemovePerson, Team: "payments", Name: "carol"}, "Person"},
		"remove one of two":             {Request{Action: RemovePerson, Team: "shop", Name: "erin"}, ""},
		"remove the last admin":         {Request{Action: RemovePerson, Team: "shop", Name: "dave"}, "Person"},
		"a viewer becomes an admin":     {role("erin", Admin), ""},
		"a role twice":                  {role("erin", Viewer), "Role"},
		"an old entry is an admin":      {role("dave", Admin), "Role"},
		"the last admin as a viewer":    {role("dave", Viewer), "Person"},
		"a role of nobody":              {role("carol", Viewer), "Person"},
		"a role that is not known":      {role("erin", "owner"), "Role"},
		"remove somebody else's person": {Request{Action: RemovePerson, Team: "shop", Name: "carol"}, "Person"},
		"remove an app":                 {Request{Action: RemoveApp, Team: "payments", Name: "ledger"}, ""},
		"remove an app of another team": {Request{Action: RemoveApp, Team: "shop", Name: "ledger"}, "App"},
		"remove a team that has apps":   {Request{Action: RemoveTeam, Team: "payments"}, "Team"},
		"remove a team without apps":    {Request{Action: RemoveTeam, Team: "shop"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			err := Check(test.request, catalog())
			var problem Problem
			switch {
			case test.field == "" && err != nil:
				t.Errorf("refused: %v", err)
			case test.field != "" && (!errors.As(err, &problem) || problem.Field != test.field):
				t.Errorf("got %v, want a problem with %s", err, test.field)
			}
		})
	}
}

func TestNeedsApproval(t *testing.T) {
	template, folder := App{Name: "refunds", Template: "go-app-template"}, App{Name: "refunds", Repository: "tools", Path: "refunds"}
	big := catalog()
	big[0].Apps = make([]App, maxAppsWithoutApproval)
	for name, test := range map[string]struct {
		request Request
		catalog []Team
		account string
		want    bool
	}{
		"a member adds an app from a template":  {addApp(template), catalog(), carol, false},
		"a viewer does":                         {Request{Action: AddApp, Team: "shop", App: &template}, catalog(), erin, true},
		"an admin of the same team does":        {Request{Action: AddApp, Team: "shop", App: &template}, catalog(), dave, false},
		"an admin changes a role":               {Request{Action: SetRole, Team: "shop", Name: "erin", Role: Admin}, catalog(), dave, true},
		"a member of another team does":         {addApp(template), catalog(), dave, true},
		"a stranger does":                       {addApp(template), catalog(), "712020:stranger", true},
		"nobody does":                           {addApp(template), catalog(), "", true},
		"a member of a team with many apps":     {addApp(template), big, carol, true},
		"a member takes an existing repository": {addApp(App{Name: "refunds"}), catalog(), carol, true},
		"a member takes a shared folder":        {addApp(folder), catalog(), carol, true},
		"a member removes an app":               {Request{Action: RemoveApp, Team: "payments", Name: "ledger"}, catalog(), carol, false},
		"a member removes a shared one":         {Request{Action: RemoveApp, Team: "payments", Name: "invoices"}, catalog(), carol, true},
		"a member adds a person":                {Request{Action: AddPerson, Team: "payments", Members: []Member{{Name: "gina", DisplayName: "Gina"}}}, catalog(), carol, true},
		"a member removes a person":             {Request{Action: RemovePerson, Team: "shop", Name: "erin"}, catalog(), dave, true},
		"a member removes the team":             {Request{Action: RemoveTeam, Team: "shop"}, catalog(), dave, true},
	} {
		t.Run(name, func(t *testing.T) {
			if got := NeedsApproval(test.request, test.catalog, test.account); got != test.want {
				t.Errorf("got %v, want %v", got, test.want)
			}
		})
	}
}

func TestOpen(t *testing.T) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	_, stranger, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	order := func(approval Approval, r Request) Order {
		return Order{Issue: "IDP-1", ID: "0123456789ab", Issued: now.Add(-time.Minute), Approval: approval, Request: r}
	}
	template := addApp(App{Name: "refunds", Template: "go-app-template"})
	old := order(ByPlatformTeam, template)
	old.Issued = now.Add(-2 * time.Hour)
	elsewhere := order(ByPlatformTeam, template)
	elsewhere.Issue = "IDP-1; rm"
	for name, test := range map[string]struct {
		order Order
		key   ed25519.PrivateKey
		want  string // empty: it opens
	}{
		"approved by the platform team":        {order(ByPlatformTeam, newTeam(func(*Request) {})), private, ""},
		"a member's own app":                   {order(ByTeamMember, template), private, ""},
		"a member's order for more than that":  {order(ByTeamMember, newTeam(func(*Request) {})), private, "needs the approval"},
		"no approval":                          {order("", template), private, "no approval"},
		"signed by somebody else":              {order(ByPlatformTeam, template), stranger, "not signed"},
		"sent again later":                     {old, private, "within the last"},
		"not an issue":                         {elsewhere, private, "no Jira issue"},
		"no longer possible with this catalog": {order(ByPlatformTeam, addApp(App{Name: "ledger"})), private, "in the catalog"},
	} {
		t.Run(name, func(t *testing.T) {
			content, signature, err := Sign(test.order, test.key)
			if err != nil {
				t.Fatal(err)
			}
			_, err = Open(content, signature, public, now, catalog())
			if (test.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), test.want)) {
				t.Errorf("got %v, want %q", err, test.want)
			}
			if _, err := Open(content+"AAAA", signature, public, now, catalog()); err == nil {
				t.Error("a changed order was opened")
			}
		})
	}
}
