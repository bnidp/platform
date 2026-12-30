package main

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bnidp/platform/extensions/jira/jira"
	"github.com/bnidp/platform/extensions/jira/request"
)

const (
	bot      = "712020:service-000"
	carol    = "712020:carol-0000" // member of payments
	dave     = "712020:dave-00000" // member of shop
	gina     = "712020:gina-00000" // of no team
	approver = "712020:approver-0"
	app      = "712020:some-app-0" // an app in the group of approvers
)

type fakeIssue struct {
	id, key, issueType, status string
	creator, assignee, level   string
	form                       form
	property                   json.RawMessage
	comments                   []comment
	updates                    int
}

// world is Jira, GitHub, Kanidm and the cluster, as far as the service sees them.
type world struct {
	t        *testing.T
	issues   []*fakeIssue
	number   int64
	posted   []string // the texts of new comments: what a mail has
	runs     []workflowRun
	orders   []map[string]string
	failStep string
	outsider string // an account that may not use the project
	ready    bool
	apps     bool // Argo CD still has Applications of the team
	password string
	catalog  []request.Team
	now      time.Time
	key      ed25519.PrivateKey
	self     bool // approval of the own request
	engine   engine
}

func newWorld(t *testing.T) *world {
	public, key, err := ed25519.GenerateKey(nil)
	if err != nil || public == nil {
		t.Fatal(err)
	}
	w := &world{t: t, key: key, number: 100, now: time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC), catalog: []request.Team{
		{Name: "payments", Members: []request.Member{{Name: "carol", DisplayName: "Carol", JiraAccount: carol}}, Apps: []request.App{{Name: "ledger", Template: "go-app-template"}}},
		{Name: "shop", Members: []request.Member{{Name: "dave", DisplayName: "Dave", JiraAccount: dave}}},
	}}
	mux := http.NewServeMux()
	mux.HandleFunc("/rest/api/3/", w.jira)
	mux.HandleFunc("/repos/", w.github)
	mux.HandleFunc("/v1/person/", w.kanidm)
	mux.HandleFunc("/apis/", w.kubernetes)
	mux.HandleFunc("/api/v1/", w.kubernetes)
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	client := jira.NewClient(server.URL, "Basic x", func(int) {}, func(context.Context, time.Duration) error { return nil })
	known, err := openTickets(t.Context(), client, jira.Settings{Project: "IDP", ApproverGroup: "platform"})
	if err != nil {
		t.Fatal(err)
	}
	m := newMetrics()
	w.engine = engine{tickets: known, key: key, metrics: m, now: func() time.Time { return w.now },
		config:  config{repository: "bnidp/platform", baseDomain: "lab.localhost"},
		github:  github{api: newAPI("github", server.URL, token, nil, m), repository: "bnidp/platform"},
		kanidm:  kanidm{api: newAPI("kanidm", server.URL, token, nil, m), signInURL: "https://idm.lab.localhost"},
		cluster: cluster{api: newAPI("kubernetes", server.URL, token, nil, m)}}
	return w
}

func (w *world) answer(rw http.ResponseWriter, body any) {
	if err := json.NewEncoder(rw).Encode(body); err != nil {
		w.t.Error(err)
	}
}

func (w *world) open(creator, issueType string, f form) *fakeIssue {
	f.Type = issueType
	w.number++
	issue := &fakeIssue{id: strconv.FormatInt(w.number, 10), key: fmt.Sprintf("IDP-%d", len(w.issues)+1), issueType: issueType,
		status: jira.StatusNew, creator: creator, form: f}
	w.issues = append(w.issues, issue)
	return issue
}

func (w *world) comment(on *fakeIssue, author string, body jira.Node) *comment {
	w.number++
	kind := "atlassian"
	if author == app {
		kind = "app"
	}
	on.updates++
	on.comments = append(on.comments, comment{ID: strconv.FormatInt(w.number, 10), Author: user{author, kind}, UpdateAuthor: user{author, kind}, Body: body})
	return &on.comments[len(on.comments)-1]
}

func (w *world) write(on *fakeIssue, author, text string) *comment {
	return w.comment(on, author, jira.Document(jira.Paragraph(jira.Text(text))))
}

// step is one poll of a service that has just started.
func (w *world) step(on *fakeIssue) {
	w.t.Helper()
	w.engine.config.selfApproval = w.self
	if _, _, err := w.engine.handle(w.t.Context(), on.key, w.catalog); err != nil {
		w.t.Fatalf("%s: %v", on.key, err)
	}
}

func text(body jira.Node) string {
	content, err := json.Marshal(body)
	if err != nil {
		return err.Error()
	}
	return string(content)
}

func (w *world) last(on *fakeIssue) string {
	if len(on.comments) == 0 {
		return ""
	}
	return text(on.comments[len(on.comments)-1].Body)
}

func (w *world) find(key string) *fakeIssue {
	i := slices.IndexFunc(w.issues, func(i *fakeIssue) bool { return i.key == key })
	if i < 0 {
		return nil
	}
	return w.issues[i]
}

func (w *world) fields(i *fakeIssue) map[string]any {
	fields := map[string]any{
		"status": map[string]string{"name": i.status}, "issuetype": map[string]string{"name": i.issueType},
		"creator": user{i.creator, "atlassian"}, "updated": strconv.Itoa(i.updates),
		"f0": i.form.Team, "f1": i.form.Description, "f2": i.form.Members, "f3": i.form.App, "f5": i.form.Folder, "security": nil, "assignee": nil,
	}
	if i.form.Repository != "" {
		fields["f4"] = map[string]string{"value": i.form.Repository}
	}
	if i.level != "" {
		fields["security"] = map[string]string{"name": i.level}
	}
	if i.assignee != "" {
		fields["assignee"] = user{i.assignee, "atlassian"}
	}
	return fields
}

func (w *world) jira(rw http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/rest/api/3/")
	switch path {
	case "myself":
		w.answer(rw, user{bot, "atlassian"})
		return
	case "field":
		var fields []map[string]string
		for i, name := range []string{jira.FieldTeam, jira.FieldDescription, jira.FieldMembers, jira.FieldApp, jira.FieldRepository, jira.FieldFolder} {
			fields = append(fields, map[string]string{"id": "f" + strconv.Itoa(i), "name": name})
		}
		w.answer(rw, fields)
		return
	case "group/bulk":
		w.answer(rw, map[string]any{"values": []map[string]string{{"groupId": "g"}}})
		return
	case "user/groups":
		groups := []map[string]string{{"groupId": "users"}}
		if account := r.URL.Query().Get("accountId"); account == approver || account == app {
			groups = append(groups, map[string]string{"groupId": "g"})
		}
		w.answer(rw, groups)
		return
	case "search/jql":
		w.search(rw, r.URL.Query().Get("jql"))
		return
	case "issue":
		w.create(rw, r)
		return
	}
	parts := strings.Split(path, "/")
	issue := w.find(parts[1])
	if issue == nil {
		http.Error(rw, "{}", http.StatusNotFound)
		return
	}
	switch strings.Join(append([]string{r.Method}, parts[2:min(len(parts), 3)]...), " ") {
	case "GET":
		properties := map[string]any{}
		if issue.property != nil {
			properties[propertyKey] = issue.property
		}
		w.answer(rw, map[string]any{"id": issue.id, "key": issue.key, "fields": w.fields(issue), "properties": properties})
	case "PUT properties":
		content, err := io.ReadAll(r.Body)
		if err != nil {
			w.t.Error(err)
		}
		issue.property = content
	case "GET comment":
		newest := slices.Clone(issue.comments)
		slices.Reverse(newest)
		w.answer(rw, map[string]any{"total": len(newest), "comments": newest})
	case "POST comment", "PUT comment":
		var body struct {
			Body jira.Node `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.t.Error(err)
		}
		if r.Method == "POST" {
			w.posted = append(w.posted, text(body.Body))
			w.answer(rw, w.comment(issue, bot, body.Body))
			return
		}
		for i := range issue.comments {
			if issue.comments[i].ID == parts[3] {
				issue.comments[i].Body = body.Body
			}
		}
	case "GET transitions":
		var all []map[string]any
		for _, status := range []string{jira.StatusNew, jira.StatusWaiting, jira.StatusFix, jira.StatusProgress, jira.StatusDone, jira.StatusRejected} {
			all = append(all, map[string]any{"id": status, "to": map[string]string{"name": status}})
		}
		w.answer(rw, map[string]any{"transitions": all})
	case "POST transitions":
		var body struct {
			Transition struct {
				ID string `json:"id"`
			} `json:"transition"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			w.t.Error(err)
		}
		issue.status = body.Transition.ID
	default:
		w.t.Errorf("unexpected call of Jira: %s %s", r.Method, path)
	}
}

func (w *world) search(rw http.ResponseWriter, jql string) {
	assignee := regexp.MustCompile(`assignee = "([^"]+)"`).FindStringSubmatch(jql)
	var found []map[string]any
	for _, issue := range w.issues {
		if assignee == nil || (issue.issueType == jira.TypeLogin && issue.assignee == assignee[1]) {
			found = append(found, map[string]any{"key": issue.key, "fields": map[string]string{"updated": strconv.Itoa(issue.updates)}})
		}
	}
	w.answer(rw, map[string]any{"issues": found})
}

func (w *world) create(rw http.ResponseWriter, r *http.Request) {
	var body struct {
		Fields struct {
			IssueType struct {
				Name string `json:"name"`
			} `json:"issuetype"`
			Assignee user `json:"assignee"`
			Security struct {
				Name string `json:"name"`
			} `json:"security"`
		} `json:"fields"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.t.Error(err)
	}
	if body.Fields.Assignee.AccountID == w.outsider {
		http.Error(rw, `{"errors":{"assignee":"cannot be assigned"}}`, http.StatusBadRequest)
		return
	}
	issue := w.open(bot, body.Fields.IssueType.Name, form{})
	issue.assignee, issue.level = body.Fields.Assignee.AccountID, body.Fields.Security.Name
	w.answer(rw, map[string]string{"key": issue.key})
}

// github runs an order at once: the catalog changes, or the run fails at failStep.
func (w *world) github(rw http.ResponseWriter, r *http.Request) {
	switch path := strings.TrimPrefix(r.URL.Path, "/repos/bnidp/platform/"); {
	case path == "actions/workflows/catalog.yaml/dispatches":
		var body struct {
			Ref    string            `json:"ref"`
			Inputs map[string]string `json:"inputs"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Ref != "main" {
			w.t.Errorf("order for %q: %v", body.Ref, err)
		}
		w.orders = append(w.orders, body.Inputs)
		result := workflowRun{ID: int64(len(w.orders)), Title: body.Inputs["issue"] + " " + body.Inputs["id"], Status: "completed", Conclusion: "success", URL: "https://github.com/run"}
		if w.failStep != "" {
			result.Conclusion = "failure"
		} else {
			w.apply(body.Inputs)
		}
		w.runs = append(w.runs, result)
		rw.WriteHeader(http.StatusNoContent)
	case path == "actions/workflows/catalog.yaml/runs":
		w.answer(rw, map[string]any{"workflow_runs": w.runs})
	case strings.HasSuffix(path, "/jobs"):
		w.answer(rw, map[string]any{"jobs": []any{map[string]any{"steps": []any{map[string]string{"name": w.failStep, "conclusion": "failure"}}}}})
	case path == "pulls":
		w.answer(rw, []map[string]string{{"html_url": "https://github.com/bnidp/platform/pull/1"}})
	default:
		w.t.Errorf("unexpected call of GitHub: %s", path)
	}
}

// apply opens the order as the workflow does.
func (w *world) apply(inputs map[string]string) {
	order, err := request.Open(inputs["order"], inputs["signature"], w.key.Public().(ed25519.PublicKey), w.now, w.catalog)
	if err != nil {
		w.t.Errorf("the workflow would refuse the order: %v", err)
		return
	}
	if order.Request.Action == request.NewTeam {
		w.catalog = append(w.catalog, request.Team{Name: order.Request.Team, Members: order.Request.Members})
		return
	}
	for i := range w.catalog {
		if w.catalog[i].Name != order.Request.Team {
			continue
		}
		if order.Request.App != nil {
			w.catalog[i].Apps = append(w.catalog[i].Apps, *order.Request.App)
		}
		w.catalog[i].Members = append(w.catalog[i].Members, order.Request.Members...)
		for j := range w.catalog[i].Members {
			if order.Request.Action == request.SetRole && w.catalog[i].Members[j].Name == order.Request.Name {
				w.catalog[i].Members[j].Role = order.Request.Role
			}
		}
		w.catalog[i].Apps = slices.DeleteFunc(w.catalog[i].Apps, func(a request.App) bool { return a.Name == order.Request.Name })
	}
}

const secretLink = "aaaa-bbbb-cccc"

func (w *world) kanidm(rw http.ResponseWriter, r *http.Request) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/_credential/_update_intent/3600"):
		w.answer(rw, map[string]string{"token": secretLink})
	case strings.HasSuffix(r.URL.Path, "/_credential/_status"):
		w.answer(rw, map[string]any{"creds": []map[string]string{{"uuid": w.password}}})
	default:
		w.answer(rw, map[string]any{"attrs": map[string][]string{}})
	}
}

func (w *world) kubernetes(rw http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == applications:
		items := []any{}
		if w.apps {
			items = append(items, map[string]any{"metadata": map[string]any{"ownerReferences": []map[string]string{{"name": "shop-prod"}}}})
		}
		w.answer(rw, map[string]any{"items": items})
	// Kaniop has settled the groups of the team when the world is ready.
	case strings.HasPrefix(r.URL.Path, groupsAPI):
		team, viewers := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, groupsAPI), "-viewers")
		members := []string{}
		for _, m := range w.catalog[slices.IndexFunc(w.catalog, func(t request.Team) bool { return t.Name == team })].Members {
			if (m.Role == request.Viewer) == viewers {
				members = append(members, m.Name)
			}
		}
		status := "False"
		if w.ready {
			status = "True"
		}
		w.answer(rw, map[string]any{"metadata": map[string]any{"generation": 2}, "spec": map[string]any{"members": members},
			"status": map[string]any{"ready": true, "conditions": []any{map[string]any{"type": "MembersUpdated", "status": status, "observedGeneration": 2}}}})
	case strings.HasPrefix(r.URL.Path, applications):
		http.Error(rw, "{}", http.StatusNotFound)
	default:
		w.answer(rw, map[string]any{"status": map[string]any{"ready": w.ready}})
	}
}

// opened is the request of the last order.
func (w *world) opened() request.Order {
	w.t.Helper()
	if len(w.orders) == 0 {
		w.t.Fatal("nothing was ordered")
	}
	content, err := base64.StdEncoding.DecodeString(w.orders[len(w.orders)-1]["order"])
	if err != nil {
		w.t.Fatal(err)
	}
	var order request.Order
	if err := json.Unmarshal(content, &order); err != nil {
		w.t.Fatal(err)
	}
	return order
}
