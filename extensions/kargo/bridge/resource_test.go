package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
)

// The team has the apps shop and shop-api. Everything here is asked through the Application shop-staging.
func TestAResourceNarrowsAndNeverWidens(t *testing.T) {
	header := with(as("team-a@idm"), headerApplication, "argocd-system:shop-staging")
	for name, test := range map[string]struct {
		kind, name string
		pods       string // empty: refused
		app        string
		charts     int
	}{
		"a Rollout":        {"Rollout", "shop", `shop-[2456789bcdfghjklmnpqrstvwxz]+-[2456789bcdfghjklmnpqrstvwxz]{5}`, `service.name:="shop-staging"`, 9},
		"a ReplicaSet":     {"ReplicaSet", "shop-6d5c", `shop-6d5c-[2456789bcdfghjklmnpqrstvwxz]{5}`, `service.name:="shop-staging"`, 9},
		"a StatefulSet":    {"StatefulSet", "shop", `shop-[0-9]+`, `service.name:="shop-staging"`, 9},
		"a CronJob":        {"CronJob", "shop", `shop-[0-9]+-[2456789bcdfghjklmnpqrstvwxz]{5}`, `service.name:="shop-staging"`, 6},
		"a Job of a hook":  {"Job", "shop-migrate", `shop-migrate-[2456789bcdfghjklmnpqrstvwxz]{5}`, `service.name:="shop-staging"`, 6},
		"a Pod":            {"Pod", "shop-6d5c-bcdfg", `shop-6d5c-bcdfg`, `service.name:="shop-staging"`, 9},
		"a database":       {"Cluster", "shop-db", `shop-db-[0-9]+`, `service.name:in("shop-staging","")`, 6},
		"a database's Pod": {"Pod", "shop-db-1", `shop-db-1`, `service.name:in("shop-staging","")`, 9},

		"the Rollout of the other app":         {"Rollout", "shop-api", "", "", 0},
		"its ReplicaSet":                       {"ReplicaSet", "shop-api-6d5c", "", "", 0},
		"its Job":                              {"Job", "shop-api-migrate", "", "", 0},
		"its Pod":                              {"Pod", "shop-api-6d5c-bcdfg", "", "", 0},
		"a Pod that nobody knows":              {"Pod", "shop-6d5c-zzzzz", "", "", 0},
		"a Pod of an app before it":            {"Pod", "ashop-6d5c-bcdfg", "", "", 0},
		"a ReplicaSet with the name of a hook": {"ReplicaSet", "shop-migrate", "", "", 0},
		"a pattern":                            {"Pod", "shop-.*", "", "", 0},
		"a choice":                             {"Pod", "shop-6d5c-bcdfg|orders-1", "", "", 0},
		"an end of the quotes":                 {"Pod", `shop-1"} or up{pod="x`, "", "", 0},
		"a second line":                        {"Pod", "shop-6d5c-bcdfg\nx", "", "", 0},
		"a kind that has no pods":              {"Secret", "shop", "", "", 0},
		"a kind in the name of the object":     {"Pod/x|Rollout", "shop", "", "", 0},
	} {
		t.Run(name, func(t *testing.T) {
			for path := range strings.FieldsSeq(appPaths) {
				f := newFakeCluster(t)
				asked := url.Values{"range": {"1h"}, "kind": {test.kind}, "name": {test.name}}
				status, body := f.send(testRequest{"GET", path + "?" + asked.Encode(), "", header})
				if test.pods == "" {
					if status != http.StatusNotFound || len(f.queries) > 1 {
						t.Errorf("%s: got status %d after %v", path, status, f.queries)
					}
					continue
				}
				if status != http.StatusOK {
					t.Fatalf("%s: got status %d: %s", path, status, body)
				}
				if got := f.queries[0].Get("query"); !strings.Contains(got, `kube_pod_labels{namespace="team-a-staging",pod=~"`+test.pods+`"}`) {
					t.Errorf("%s: verified by %s", path, got)
				}
				last := f.queries[len(f.queries)-1].Get("query")
				switch path {
				case "/app/metrics":
					var result measured
					if err := json.Unmarshal([]byte(body), &result); err != nil {
						t.Fatal(err)
					}
					if len(result.Charts) != test.charts {
						t.Errorf("got %d charts, want %d", len(result.Charts), test.charts)
					}
					if !strings.Contains(last, `cost:pod:hourly{namespace="team-a-staging",pod=~"`+test.pods+`"}`) {
						t.Errorf("got cost by %s", last)
					}
				case "/app/logs":
					if want := `{k8s.namespace.name="team-a-staging"} ` + test.app + ` k8s.pod.name:~"^(` + test.pods + `)$"`; last != want {
						t.Errorf("got %s, want %s", last, want)
					}
				case "/app/events":
					if want := `object:~"^(` + test.kind + "/" + test.name + "|Pod/" + test.pods + `)$"`; !strings.HasSuffix(last, want) {
						t.Errorf("got %s, want it to end with %s", last, want)
					}
				}
			}
		})
	}
}

func TestATextIsOnlyAText(t *testing.T) {
	for name, test := range map[string]struct {
		path, text, level string
		want              string // the end of the query, empty: refused
	}{
		"words":                     {"logs", "Order 17", "", ` *:~"(?i)Order 17"`},
		"an operator":               {"logs", "x or *", "", ` *:~"(?i)x or \\*"`},
		"a pipe":                    {"logs", `" | delete`, "", ` *:~"(?i)\" \\| delete"`},
		"a field and a subquery":    {"logs", `x" k8s.namespace.name:in({a="b"} | fields c)`, "", ` *:~"(?i)x\" k8s\\.namespace\\.name:in\\(\\{a=\"b\"\\} \\| fields c\\)"`},
		"a backslash before quotes": {"logs", `\" or *`, "", ` *:~"(?i)\\\\\" or \\*"`},
		"warnings":                  {"logs", "x", "warning", ` level:~"(?i)^(warn|warning|err|error|crit|critical|fatal|panic|alert|emerg|emergency)$" *:~"(?i)x"`},
		"warnings of Kubernetes":    {"events", "", "warning", ` type:="Warning"`},

		"errors of Kubernetes":            {"events", "", "error", ""},
		"a level that is a query":         {"logs", "", `error" or *`, ""},
		"a second line":                   {"logs", "a\nb", "", ""},
		"half a character":                {"logs", "\xc3", "", ""},
		"more than somebody searches for": {"logs", strings.Repeat("ä", maxSearch+1), "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			asked := url.Values{"range": {"7d"}}
			for key, value := range map[string]string{"text": test.text, "level": test.level} {
				if value != "" {
					asked.Set(key, value)
				}
			}
			f := newFakeCluster(t)
			status, body := f.send(testRequest{"GET", "/app/" + test.path + "?" + asked.Encode(), "", as("team-a@idm")})
			if test.want == "" {
				if status != http.StatusBadRequest || len(f.queries) > 0 {
					t.Errorf("got status %d after %v", status, f.queries)
				}
				return
			}
			if status != http.StatusOK {
				t.Fatalf("got status %d: %s", status, body)
			}
			if got := f.queries[0].Get("query"); !strings.HasSuffix(got, test.want) {
				t.Errorf("got %s, want it to end with %s", got, test.want)
			}
		})
	}
}

func TestPodsWithALine(t *testing.T) {
	_, body := newFakeCluster(t).send(testRequest{"GET", "/app/metrics?range=1h", "", as("team-a@idm")})
	var result measured
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		t.Fatal(err)
	}
	if result.PodCount != 12 || len(result.Pods) != maxPods || result.Pods[0] != "shop-6d5c-0000c" || !slices.IsSorted(result.Pods) {
		t.Errorf("got %d pods, drawn %v", result.PodCount, result.Pods)
	}
}

func TestOverviewIsAboutTheTeam(t *testing.T) {
	f := newFakeCluster(t)
	_, body := f.send(testRequest{"GET", "/app/overview", "", as("team-a@idm")})
	want := `{"team":"team-a","env":"staging","quotas":[{"resource":"pods","used":4,"hard":30}],"alerts":[` +
		`{"name":"AppDown","state":"firing","severity":"critical","env":"prod","object":"shop"},` +
		`{"name":"LogsDropped","state":"pending","severity":"warning","env":"staging","object":"team-a-staging"}],"alertCount":2}`
	if strings.TrimSpace(body) != want {
		t.Errorf("got %s", body)
	}
	for i, filters := range [][]string{{"team=team-a", "namespace=team-a-staging"}, {"team=team-a"}} {
		if got := f.queries[i]["extra_label"]; !slices.Equal(got, filters) {
			t.Errorf("got filters %v, want %v", got, filters)
		}
	}
	for _, refused := range []struct {
		path   string
		header http.Header
		status int
	}{{"/app/overview", as("team-b@idm"), 403}, {"/app/overview?team=team-b", as("team-a@idm"), 400}} {
		f := newFakeCluster(t)
		if status, _ := f.send(testRequest{"GET", refused.path, "", refused.header}); status != refused.status || len(f.queries) > 0 {
			t.Errorf("%s: got status %d after %v", refused.path, status, f.queries)
		}
	}
}
