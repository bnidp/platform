package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	kargo "github.com/akuity/kargo/api/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/rest"
)

// fakeCluster is an API server with two teams that enforces what matters here: the impersonated
// ServiceAccount reaches its own namespace only. It is also Kargo's API and the stores of metrics and logs, and
// records every change and every query.
type fakeCluster struct {
	t       *testing.T
	changes []string
	queries []url.Values // what reached the stores of metrics and logs
	objects map[string]any
}

func newFakeCluster(t *testing.T) *fakeCluster {
	f := &fakeCluster{t: t, objects: map[string]any{}}
	for _, team := range []string{"team-a", "team-b"} {
		app := "shop-" + team
		core, apis := "/api/v1/namespaces/"+team, "/apis/kargo.akuity.io/v1alpha1/namespaces/"+team
		origin := kargo.FreightOrigin{Kind: kargo.FreightOriginKindWarehouse, Name: app}
		warehouse := kargo.Warehouse{ObjectMeta: metav1.ObjectMeta{Name: app, Namespace: team}}
		staging := kargo.Stage{ObjectMeta: metav1.ObjectMeta{Name: app + "-staging", Namespace: team},
			Spec: kargo.StageSpec{RequestedFreight: []kargo.FreightRequest{{Origin: origin, Sources: kargo.FreightSources{Direct: true}}}}}
		prod := kargo.Stage{ObjectMeta: metav1.ObjectMeta{Name: app + "-prod", Namespace: team},
			Spec: kargo.StageSpec{RequestedFreight: []kargo.FreightRequest{{Origin: origin, Sources: kargo.FreightSources{Stages: []string{app + "-staging"}}}}}}
		verified := kargo.Freight{ObjectMeta: metav1.ObjectMeta{Name: "verified", Namespace: team}, Origin: origin,
			Status: kargo.FreightStatus{VerifiedIn: map[string]kargo.VerifiedStage{app + "-staging": {}}}}
		fresh := kargo.Freight{ObjectMeta: metav1.ObjectMeta{Name: "fresh", Namespace: team}, Origin: origin}
		running := kargo.Promotion{ObjectMeta: metav1.ObjectMeta{Name: "running", Namespace: team},
			Spec: kargo.PromotionSpec{Stage: app + "-staging", Freight: "fresh"}, Status: kargo.PromotionStatus{Phase: kargo.PromotionPhaseRunning}}
		done := kargo.Promotion{ObjectMeta: metav1.ObjectMeta{Name: "done", Namespace: team},
			Spec: kargo.PromotionSpec{Stage: app + "-prod", Freight: "verified"}, Status: kargo.PromotionStatus{Phase: kargo.PromotionPhaseSucceeded}}

		f.objects[core+"/serviceaccounts/team"] = map[string]any{"metadata": map[string]any{
			"name": "team", "annotations": map[string]string{annotationClaims: `{"groups":["` + team + `@idm"]}`}}}
		f.objects[core+"/serviceaccounts/viewer"] = map[string]any{"metadata": map[string]any{
			"name": "viewer", "annotations": map[string]string{annotationClaims: `{"groups":["` + team + `-viewers@idm"]}`}}}
		f.objects[apis+"/warehouses"] = kargo.WarehouseList{Items: []kargo.Warehouse{warehouse}}
		f.objects[apis+"/warehouses/"+app] = warehouse
		f.objects[apis+"/stages"] = kargo.StageList{Items: []kargo.Stage{staging, prod}}
		f.objects[apis+"/stages/"+staging.Name] = staging
		f.objects[apis+"/stages/"+prod.Name] = prod
		f.objects[apis+"/freights"] = kargo.FreightList{Items: []kargo.Freight{verified, fresh}}
		f.objects[apis+"/freights/verified"] = verified
		f.objects[apis+"/freights/fresh"] = fresh
		f.objects[apis+"/promotions"] = kargo.PromotionList{Items: []kargo.Promotion{running, done}}
		f.objects[apis+"/promotions/running"] = running
		f.objects[apis+"/promotions/done"] = done
	}
	return f
}

func (f *fakeCluster) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	refuse := func(status int, reason metav1.StatusReason) {
		w.WriteHeader(status)
		f.encode(w, metav1.Status{Status: "Failure", Reason: reason, Code: int32(status), Message: "secret detail"})
	}
	if strings.HasPrefix(r.URL.Path, "/v1beta1/") {
		if r.Header.Get("Authorization") != "Bearer bridge" {
			refuse(http.StatusUnauthorized, metav1.StatusReasonUnauthorized)
			return
		}
		f.changes = append(f.changes, r.Method+" "+r.URL.Path)
		return
	}
	if answer, found := answerOf(r); found {
		f.queries = append(f.queries, r.URL.Query())
		if _, err := io.WriteString(w, answer); err != nil {
			f.t.Error(err)
		}
		return
	}
	namespace, _, _ := strings.Cut(strings.SplitN(r.URL.Path, "/namespaces/", 2)[1], "/")
	if r.Header.Get("Impersonate-User") != "system:serviceaccount:"+namespace+":team" {
		refuse(http.StatusForbidden, metav1.StatusReasonForbidden)
		return
	}
	if r.Method != http.MethodGet {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			f.t.Error(err)
		}
		f.changes = append(f.changes, fmt.Sprintf("%s %s %s", r.Method, r.URL.Path, body))
		f.encode(w, kargo.Promotion{ObjectMeta: metav1.ObjectMeta{Name: "created"}})
		return
	}
	object, found := f.objects[r.URL.Path]
	if !found {
		refuse(http.StatusNotFound, metav1.StatusReasonNotFound)
		return
	}
	f.encode(w, object)
}

func (f *fakeCluster) encode(w io.Writer, body any) {
	if err := json.NewEncoder(w).Encode(body); err != nil {
		f.t.Error(err)
	}
}

type testRequest struct {
	method, path, body string
	header             http.Header
}

func (f *fakeCluster) send(request testRequest) (int, string) {
	f.t.Helper()
	api := httptest.NewServer(f)
	defer api.Close()
	tokenFile := filepath.Join(f.t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte("bridge"), 0o600); err != nil {
		f.t.Fatal(err)
	}
	bridge := newHandler(testToken, []string{"platform@idm"}, cluster{kube: &rest.Config{Host: api.URL, BearerTokenFile: tokenFile}, kargoURL: api.URL}, newStores(api.URL, api.URL))
	r := httptest.NewRequest(request.method, request.path, strings.NewReader(request.body))
	r.Header = request.header
	w := httptest.NewRecorder()
	bridge.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

// as is what Argo CD sends for somebody on Application shop-team-a-staging of project team-a.
func as(group string) http.Header {
	return headers(headerToken, testToken, headerUsername, "alice", headerGroups, group,
		headerApplication, "argocd-system:shop-team-a-staging", headerProject, "team-a",
		"Content-Type", "application/json", "Sec-Fetch-Site", "same-origin")
}

func with(header http.Header, name, value string) http.Header {
	changed := header.Clone()
	changed.Set(name, value)
	return changed
}

func without(header http.Header, name string) http.Header {
	changed := header.Clone()
	changed.Del(name)
	return changed
}

func TestChanges(t *testing.T) {
	const member, promotions = "team-a@idm", "/apis/kargo.akuity.io/v1alpha1/namespaces/team-a/promotions"
	promote := `{"stage":"shop-team-a-prod","freight":"verified"}`
	for name, test := range map[string]struct {
		request testRequest
		status  int
		change  string // empty: nothing may change
	}{
		"an admin promotes": {testRequest{"POST", "/promotions", promote, as(member)}, 200,
			`POST ` + promotions + ` {"kind":"Promotion","apiVersion":"kargo.akuity.io/v1alpha1","metadata":{"generateName":"promo-","namespace":"team-a","annotations":{"platform.bnidp.io/requested-by":"alice"}},"spec":{"stage":"shop-team-a-prod","freight":"verified","steps":null}`},
		"a platform admin promotes": {testRequest{"POST", "/promotions", promote, as("platform@idm")}, 200, "POST " + promotions},
		"an admin aborts": {testRequest{"POST", "/promotions/abort", `{"promotion":"running"}`, as(member)}, 200,
			`PATCH ` + promotions + `/running {"metadata":{"annotations":{"kargo.akuity.io/abort":"{\"action\":\"terminate\"}","platform.bnidp.io/aborted-by":"alice"}}}`},
		"an admin refreshes": {testRequest{"POST", "/warehouses/refresh", `{"warehouse":"shop-team-a"}`, as(member)}, 200,
			"POST /v1beta1/projects/team-a/warehouses/shop-team-a/refresh"},

		"a viewer promotes":              {testRequest{"POST", "/promotions", promote, as("team-a-viewers@idm")}, 403, ""},
		"a viewer aborts":                {testRequest{"POST", "/promotions/abort", `{"promotion":"running"}`, as("team-a-viewers@idm")}, 403, ""},
		"a viewer refreshes":             {testRequest{"POST", "/warehouses/refresh", `{"warehouse":"shop-team-a"}`, as("team-a-viewers@idm")}, 403, ""},
		"a viewer reads metrics":         {testRequest{"GET", "/app/metrics?range=1h", "", as("team-a-viewers@idm")}, 200, ""},
		"somebody else promotes":         {testRequest{"POST", "/promotions", promote, as("everyone@idm")}, 403, ""},
		"the other team promotes":        {testRequest{"POST", "/promotions", promote, as("team-b@idm")}, 403, ""},
		"no groups at all":               {testRequest{"POST", "/promotions", promote, without(as(member), headerGroups)}, 403, ""},
		"a stage of the other team":      {testRequest{"POST", "/promotions", `{"stage":"shop-team-b-prod","freight":"verified"}`, as(member)}, 404, ""},
		"a warehouse of the other team":  {testRequest{"POST", "/warehouses/refresh", `{"warehouse":"shop-team-b"}`, as(member)}, 404, ""},
		"a path in a name":               {testRequest{"POST", "/warehouses/refresh", `{"warehouse":"../../team-b/warehouses/shop-team-b"}`, as(member)}, 400, ""},
		"a project in the body":          {testRequest{"POST", "/promotions", `{"project":"team-b","stage":"shop-team-b-prod","freight":"verified"}`, as(member)}, 400, ""},
		"a project in the query":         {testRequest{"POST", "/promotions?project=team-b", `{"stage":"shop-team-b-prod","freight":"verified"}`, as(member)}, 404, ""},
		"not verified in staging":        {testRequest{"POST", "/promotions", `{"stage":"shop-team-a-prod","freight":"fresh"}`, as(member)}, 409, ""},
		"a stage that is busy":           {testRequest{"POST", "/promotions", `{"stage":"shop-team-a-staging","freight":"verified"}`, as(member)}, 409, ""},
		"abort what is finished":         {testRequest{"POST", "/promotions/abort", `{"promotion":"done"}`, as(member)}, 409, ""},
		"no token":                       {testRequest{"POST", "/promotions", promote, without(as(member), headerToken)}, 401, ""},
		"a wrong token":                  {testRequest{"POST", "/promotions", promote, with(as(member), headerToken, "guess")}, 401, ""},
		"a form, as another site sends":  {testRequest{"POST", "/promotions", promote, with(as(member), "Content-Type", "text/plain")}, 415, ""},
		"from an app on the same domain": {testRequest{"POST", "/promotions", promote, with(as(member), "Sec-Fetch-Site", "same-site")}, 403, ""},
		"from something that is no page": {testRequest{"POST", "/promotions", promote, without(as(member), "Sec-Fetch-Site")}, 403, ""},
		"two origins at once": {testRequest{"POST", "/promotions", promote, func() http.Header {
			h := as(member)
			h.Add("Sec-Fetch-Site", "same-site")
			return h
		}()}, 403, ""},
		"with GET":                        {testRequest{"GET", "/promotions", promote, as(member)}, 405, ""},
		"with a body that is much larger": {testRequest{"POST", "/promotions", `{"stage":"` + strings.Repeat("a", maxBody) + `"}`, as(member)}, 400, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeCluster(t)
			status, body := f.send(test.request)
			if status != test.status {
				t.Errorf("got status %d, want %d: %s", status, test.status, body)
			}
			if strings.Contains(body, "secret detail") || strings.Contains(body, "serviceaccount") {
				t.Errorf("internal detail in the answer: %s", body)
			}
			switch {
			case test.change == "" && len(f.changes) > 0:
				t.Errorf("changed something: %v", f.changes)
			case test.change != "" && (len(f.changes) != 1 || !strings.HasPrefix(f.changes[0], test.change)):
				t.Errorf("got changes %v, want one that starts with %s", f.changes, test.change)
			}
		})
	}
}

func TestOverview(t *testing.T) {
	for name, test := range map[string]struct {
		header http.Header
		status int
		apps   int
		mayAct bool
	}{
		"an admin": {as("team-a@idm"), 200, 1, true},
		"a viewer sees the app of the Application": {as("team-a-viewers@idm"), 200, 1, false},
		"a viewer sees all of the team":            {with(as("team-a-viewers@idm"), headerApplication, "argocd-system:team-a-pipelines"), 200, 1, false},
		"somebody else sees the one app":           {as("everyone@idm"), 200, 1, false},
		"somebody else sees no neighbour":          {with(as("everyone@idm"), headerApplication, "argocd-system:other-staging"), 200, 0, false},
		"the project's own team, not the caller's": {with(as("team-a@idm"), headerProject, "team-b"), 200, 0, false},
		"a project without Kargo":                  {with(as("team-a@idm"), headerProject, "default"), 404, 0, false},
		"a project that is no team":                {with(as("team-a@idm"), headerProject, "team-a/../team-b"), 400, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeCluster(t)
			status, body := f.send(testRequest{"GET", "/pipelines", "", test.header})
			if status != test.status {
				t.Fatalf("got status %d, want %d: %s", status, test.status, body)
			}
			if status != http.StatusOK {
				return
			}
			var result overview
			if err := json.Unmarshal([]byte(body), &result); err != nil {
				t.Fatal(err)
			}
			if len(result.Pipelines) != test.apps || result.MayAct != test.mayAct {
				t.Errorf("got %d pipelines, mayAct %v: %s", len(result.Pipelines), result.MayAct, body)
			}
		})
	}
}
