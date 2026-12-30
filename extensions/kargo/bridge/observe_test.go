package main

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The second line of the log is older, and its message is markup that nobody may run.
var storeAnswers = map[string]string{
	"/api/v1/query": `{"data":{"result":[
		{"metric":{"__name__":"trivy_scan_timestamp_seconds","image":"shop:v1"},"value":[1798640000,"1798630000"]},
		{"metric":{"__name__":"trivy_image_vulnerabilities","image":"shop:v1","severity":"HIGH","fixable":"true"},"value":[1798640000,"2"]},
		{"metric":{"__name__":"trivy_image_vulnerabilities","image":"shop:v1","severity":"HIGH","fixable":"false"},"value":[1798640000,"3"]},
		{"metric":{"__name__":"trivy_vulnerability_info","image":"shop:v1","severity":"HIGH","vulnerability":"CVE-1","package":"zlib","installed":"1","fixed":"2","title":"zlib: overflow"},"value":[1798640000,"1"]},
		{"metric":{"__name__":"trivy_vulnerability_info","image":"shop:v1","severity":"HIGH","vulnerability":"CVE-0","package":"zlib","installed":"1"},"value":[1798640000,"1"]},
		{"metric":{"__name__":"trivy_vulnerability_info","image":"shop:v1","severity":"CRITICAL","vulnerability":"CVE-2","package":"musl","installed":"1","title":"<b>"},"value":[1798640000,"1"]},
		{"metric":{"__name__":"trivy_medium_vulnerability_info","image":"shop:v1","severity":"MEDIUM","vulnerability":"CVE-3","package":"zlib","installed":"1","fixed":"2","title":""},"value":[1798640000,"1"]},
		{"metric":{"__name__":"trivy_image_secrets","image":"shop:v1"},"value":[1798640000,"1"]},
		{"metric":{"__name__":"trivy_image_secret_info","image":"shop:v1","rule":"private-key","severity":"HIGH","file":"/app/key.pem"},"value":[1798640000,"1"]},
		{"metric":{"__name__":"trivy_scan_failed","image":"shop:v2"},"value":[1798640000,"0"]}]}}`,
	"/api/v1/query_range": `{"status":"success","data":{"resultType":"matrix","result":[{"metric":{"series":"2xx"},"values":[[1798640000,"1.5"],[1798640030,"NaN"]]}]}}`,
	"/select/logsql/query": `{"_time":"2026-12-30T14:00:00Z","_msg":"<script>alert(1)</script>","_stream":"{}","kubernetes.pod_name":"shop-1","level":"INFO","status":"200"}
{"_time":"2026-12-30T14:00:01Z","_msg":"` + strings.Repeat("ä", maxText) + `","object":"Pod/shop-1","type":"Warning"}
`,
}

// What VictoriaMetrics says at one time depends on the question, here on a part of it. The cluster knows a pod of
// `orders`, one of another app of the team whose name starts the same, and the database of `orders`.
var nowAnswers = map[string]func(query string) string{
	"kube_pod_labels": func(query string) string {
		pattern := regexp.MustCompile(`pod=~"([^"]+)"`).FindStringSubmatch(query)[1]
		apps := map[string]bool{}
		for pod, app := range map[string]string{"shop-6d5c-bcdfg": "shop", "shop-migrate-bcdfg": "shop", "shop-db-1": "", "shop-api-6d5c-bcdfg": "shop-api", "shop-api-migrate-bcdfg": "shop-api"} {
			if regexp.MustCompile("^(" + pattern + ")$").MatchString(pod) {
				apps[app] = true
			}
		}
		found := []string{}
		for app := range apps {
			found = append(found, `{"metric":{"label_platform_bnidp_io_app":"`+app+`"},"value":[1798640000,"1"]}`)
		}
		return `{"data":{"result":[` + strings.Join(found, ",") + `]}}`
	},
	"sort_desc": func(string) string {
		found := []string{}
		for _, letter := range strings.Split("lkjihgfedcba", "") {
			found = append(found, `{"metric":{"pod":"shop-6d5c-0000`+letter+`"},"value":[1798640000,"1"]}`)
		}
		return `{"data":{"result":[` + strings.Join(found, ",") + `]}}`
	},
	"kube_resourcequota": func(string) string {
		return `{"data":{"result":[{"metric":{"resource":"pods","type":"hard"},"value":[1798640000,"30"]},{"metric":{"resource":"pods","type":"used"},"value":[1798640000,"4"]}]}}`
	},
	"ALERTS{": func(string) string {
		return `{"data":{"result":[{"metric":{"alertname":"LogsDropped","alertstate":"pending","severity":"warning","env":"staging","namespace":"team-a-staging"},"value":[1798640000,"1"]},
			{"metric":{"alertname":"AppDown","alertstate":"firing","severity":"critical","env":"prod","name":"shop","namespace":"team-a-prod"},"value":[1798640000,"1"]}]}}`
	},
}

func answerOf(r *http.Request) (string, bool) {
	for part, answer := range nowAnswers {
		if query := r.URL.Query().Get("query"); r.URL.Path == "/api/v1/query" && strings.Contains(query, part) {
			return answer(query), true
		}
	}
	answer, found := storeAnswers[r.URL.Path]
	return answer, found
}

const appPaths = "/app/metrics /app/logs /app/events"

func TestAppIsForItsTeamOnly(t *testing.T) {
	const member = "team-a@idm"
	for name, test := range map[string]struct {
		query  string
		header http.Header
		status int
	}{
		"a member":         {"?range=1h", as(member), 200},
		"a platform admin": {"?range=7d", as("platform@idm"), 200},

		"a member of the other team":            {"?range=1h", as("team-b@idm"), 403},
		"somebody without a group":              {"?range=1h", without(as(member), headerGroups), 403},
		"a member, on a project of the other":   {"?range=1h", with(as(member), headerProject, "team-b"), 403},
		"without the token of Argo CD":          {"?range=1h", without(as(member), headerToken), 401},
		"with a token that is made up":          {"?range=1h", with(as(member), headerToken, "guess"), 401},
		"a second project next to the first":    {"?range=1h", adding(as(member), headerProject, "team-b"), 400},
		"an Application that is no app":         {"?range=1h", with(as(member), headerApplication, "argocd-system:team-a-pipelines"), 404},
		"a query in the name of an Application": {"?range=1h", with(as(member), headerApplication, `argocd-system:x"} or {team="team-b-prod`), 404},
		"no range":                              {"", as(member), 400},
		"a range that is not offered":           {"?range=365d", as(member), 400},
		"a query in the range":                  {`?range=1h"}[1h])%20or%20up`, as(member), 400},
		"a query of its own":                    {"?range=1h&query=up", as(member), 400},
		"a team of its own":                     {"?range=1h&extra_label=team%3Dteam-b", as(member), 400},
		"two ranges":                            {"?range=1h&range=6h", as(member), 400},
		"a part of the query that is no query":  {"?range=1h&extra_label=team%3Dteam-b;", as(member), 400},
		"a kind without a name":                 {"?range=1h&kind=Pod", as(member), 400},
	} {
		for path := range strings.FieldsSeq(appPaths) {
			t.Run(name+" "+path, func(t *testing.T) {
				f := newFakeCluster(t)
				status, body := f.send(testRequest{"GET", path + test.query, "", test.header})
				if status != test.status {
					t.Errorf("got status %d, want %d: %s", status, test.status, body)
				}
				if status != http.StatusOK && len(f.queries) > 0 {
					t.Errorf("refused, and asked the store all the same: %v", f.queries)
				}
			})
		}
	}
}

func adding(header http.Header, name, value string) http.Header {
	changed := header.Clone()
	changed.Add(name, value)
	return changed
}

func TestQueriesStayInTheNamespace(t *testing.T) {
	for application, want := range map[string]struct{ namespace, pods, app string }{
		"shop-staging":      {"team-a-staging", `shop-[0-9a-z]+-[0-9a-z]{5}`, "shop"},
		"shop-prod":         {"team-a-prod", `shop-[0-9a-z]+-[0-9a-z]{5}`, "shop"},
		"my-staging-prod":   {"team-a-prod", `my-staging-[0-9a-z]+-[0-9a-z]{5}`, "my-staging"},
		"shop-preview-12":   {"team-a-preview", `shop-pr-12-[0-9a-z]+-[0-9a-z]{5}`, "shop"},
		"x-preview-1-prod":  {"team-a-prod", `x-preview-1-[0-9a-z]+-[0-9a-z]{5}`, "x-preview-1"},
		"team-b-prod-stage": {},
	} {
		t.Run(application, func(t *testing.T) {
			header := with(as("team-a@idm"), headerApplication, "argocd-system:"+application)
			f := newFakeCluster(t)
			for path := range strings.FieldsSeq(appPaths) {
				status, body := f.send(testRequest{"GET", path + "?range=6h", "", header})
				if (status == http.StatusOK) != (want.app != "") {
					t.Fatalf("got status %d: %s", status, body)
				}
			}
			if want.app == "" {
				return
			}
			// One before the charts asks which pods there are.
			if len(f.queries) != len(panels)+3 {
				t.Fatalf("got %d queries, want %d", len(f.queries), len(panels)+3)
			}
			if got := f.queries[0].Get("query"); !strings.Contains(got, `{namespace="`+want.namespace+`",pod=~"`+want.pods+`"}`) {
				t.Errorf("got pods by %s", got)
			}
			for _, query := range f.queries[1 : len(panels)+1] {
				if !slices.Equal(query["extra_label"], []string{"team=team-a", "namespace=" + want.namespace}) {
					t.Errorf("got filters %v", query["extra_label"])
				}
				text := query.Get("query")
				drawn := `namespace="` + want.namespace + `",pod=~"shop-6d5c-0000c|`
				if strings.Count(text, "{") != strings.Count(text, `namespace="`+want.namespace+`",pod=~"`+want.pods)+strings.Count(text, drawn)+strings.Count(text, "{5}")+strings.Count(text, "${1}") {
					t.Errorf("a selector without its namespace and pods: %s", text)
				}
				for _, placeholder := range []string{"REQUESTS", "DRAWN", "WINDOW", "STEP", "COST"} {
					if strings.Contains(text, placeholder) {
						t.Errorf("%s is not filled in: %s", placeholder, text)
					}
				}
			}
			for _, query := range f.queries[len(panels)+1:] {
				if got := query.Get("extra_stream_filters"); got != `{kubernetes.pod_namespace="`+want.namespace+`"}` {
					t.Errorf("got filter %s", got)
				}
			}
		})
	}
}

func TestLinesAreNewestFirstAndShort(t *testing.T) {
	_, body := newFakeCluster(t).send(testRequest{"GET", "/app/logs?range=1h", "", as("team-a@idm")})
	var result lines
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Lines) != 2 || result.Lines[0].Source != "Pod/shop-1" || result.Lines[1].Source != "shop-1" {
		t.Fatalf("got %+v", result.Lines)
	}
	if got := len(result.Lines[0].Message); got > maxText+len(" …") {
		t.Errorf("a message of %d bytes", got)
	}
	if fields := result.Lines[1].Fields; len(fields) != 1 || fields["status"] != "200" {
		t.Errorf("got fields %v", fields)
	}
}

func TestATeamTakesOnlyItsTurns(t *testing.T) {
	waiting := &turns{teams: map[string]chan struct{}{}}
	for range maxQueriesPerTeam {
		if _, err := waiting.take(t.Context(), "team-a"); err != nil {
			t.Fatal(err)
		}
	}
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := waiting.take(gone, "team-a"); err == nil {
		t.Error("one more than its turns")
	}
	giveBack, err := waiting.take(t.Context(), "team-b")
	if err != nil {
		t.Fatalf("the other team has to wait: %v", err)
	}
	giveBack()
}

func TestVulnerabilities(t *testing.T) {
	const member = "team-a@idm"
	for name, test := range map[string]struct {
		path   string
		header http.Header
		status int
	}{
		"a member":                   {"/app/vulnerabilities", as(member), 200},
		"a member of the other team": {"/app/vulnerabilities", as("team-b@idm"), 403},
		"a query":                    {"/app/vulnerabilities?team=team-b", as(member), 400},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeCluster(t)
			status, body := f.send(testRequest{"GET", test.path, "", test.header})
			if status != test.status {
				t.Fatalf("got status %d, want %d: %s", status, test.status, body)
			}
			if status != http.StatusOK {
				if len(f.queries) > 0 {
					t.Errorf("refused, and asked the store all the same: %v", f.queries)
				}
				return
			}
			want := `{"images":[{"image":"shop:v1","scanned":1798630000,"found":{"HIGH":5,"HIGH-fixable":2},"secrets":1},{"image":"shop:v2","scanned":0,"found":{},"secrets":0}],` +
				`"listed":[{"image":"shop:v1","id":"CVE-2","severity":"CRITICAL","package":"musl","installed":"1","fixed":"","title":"\u003cb\u003e"},` +
				`{"image":"shop:v1","id":"CVE-1","severity":"HIGH","package":"zlib","installed":"1","fixed":"2","title":"zlib: overflow"},` +
				`{"image":"shop:v1","id":"CVE-0","severity":"HIGH","package":"zlib","installed":"1","fixed":"","title":""},` +
				`{"image":"shop:v1","id":"CVE-3","severity":"MEDIUM","package":"zlib","installed":"1","fixed":"2","title":""}],` +
				`"secrets":[{"image":"shop:v1","rule":"private-key","severity":"HIGH","file":"/app/key.pem"}]}`
			if strings.TrimSpace(body) != want {
				t.Errorf("got %s", body)
			}
			if got := f.queries[0]["extra_label"]; !slices.Equal(got, []string{"team=team-a", "namespace=team-a-staging"}) {
				t.Errorf("got filters %v", got)
			}
		})
	}
}
