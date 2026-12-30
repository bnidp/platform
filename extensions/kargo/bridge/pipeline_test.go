package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	kargo "github.com/akuity/kargo/api/v1alpha1"
	apiextensionsv1 "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The files are Promotions that Kargo 1.12.10 ran, without the people in them.
func promotionFile(t *testing.T, name string) kargo.Promotion {
	t.Helper()
	content, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var promotion kargo.Promotion
	if err := json.Unmarshal(content, &promotion); err != nil {
		t.Fatal(err)
	}
	return promotion
}

func TestMergedPromotion(t *testing.T) {
	view := promotionOf(promotionFile(t, "promotion-merged.json"), "notes-api", nil)
	if view.Phase != "Succeeded" || view.Label != "v0.4.0" || view.Env != "prod" || view.Actor != "administrator (kubectl)" {
		t.Errorf("got %+v", view)
	}
	if pr := view.PullRequest; pr == nil || pr.State != "merged" || pr.Number != 5 || pr.URL != "https://github.com/bnidp/gitops/pull/5" {
		t.Errorf("got pull request %+v", pr)
	}
	if len(view.Steps) != 8 || view.Steps[7].Uses != "argocd-update" || view.Steps[7].Status != "Succeeded" {
		t.Errorf("got steps %+v", view.Steps)
	}
}

func TestErroredPromotion(t *testing.T) {
	view := promotionOf(promotionFile(t, "promotion-errored.json"), "notes-api", nil)
	last := view.Steps[len(view.Steps)-1]
	if view.Phase != "Errored" || view.Message == "" || last.Status != "Errored" || last.Message == "" {
		t.Errorf("got phase %s, message %q, last step %+v", view.Phase, view.Message, last)
	}
}

func TestPullRequestState(t *testing.T) {
	const opened = `"open":{"pr":{"id":7,"url":"https://github.com/bnidp/gitops/pull/7"}}`
	waited := func(open, merged bool) string {
		return fmt.Sprintf(`{%s,"next":{"pr":{"id":7,"open":%v,"merged":%v}}}`, opened, open, merged)
	}
	for name, test := range map[string]struct {
		phase  kargo.PromotionPhase
		next   string
		status kargo.PromotionStepStatus
		state  string
		want   string
	}{
		"just opened":              {kargo.PromotionPhaseRunning, stepWaitPR, "Running", "{" + opened + "}", "waiting"},
		"waiting":                  {kargo.PromotionPhaseRunning, stepWaitPR, "Running", waited(true, false), "waiting"},
		"merged":                   {kargo.PromotionPhaseRunning, stepWaitPR, "Succeeded", waited(false, true), "merged"},
		"merged, then failed":      {kargo.PromotionPhaseErrored, stepWaitPR, "Succeeded", waited(false, true), "merged"},
		"closed without a merge":   {kargo.PromotionPhaseFailed, stepWaitPR, "Failed", waited(false, false), "closed"},
		"aborted while it is open": {kargo.PromotionPhaseAborted, stepWaitPR, "Aborted", waited(true, false), "left"},
		"Kargo will merge it":      {kargo.PromotionPhaseRunning, stepMergePR, "Running", "{" + opened + "}", "merging"},
		"Kargo merged it":          {kargo.PromotionPhaseRunning, stepMergePR, "Succeeded", "{" + opened + `,"next":{"commit":"abc"}}`, "merged"},
		"Kargo could not merge it": {kargo.PromotionPhaseFailed, stepMergePR, "Failed", "{" + opened + "}", "left"},
	} {
		t.Run(name, func(t *testing.T) {
			view := pullRequestOf(kargo.Promotion{
				Spec: kargo.PromotionSpec{Steps: []kargo.PromotionStep{{As: "open", Uses: stepOpenPR}, {As: "next", Uses: test.next}}},
				Status: kargo.PromotionStatus{
					Phase:                 test.phase,
					State:                 &apiextensionsv1.JSON{Raw: []byte(test.state)},
					StepExecutionMetadata: kargo.StepExecutionMetadataList{{Status: "Succeeded"}, {Status: test.status}},
				},
			})
			if view == nil || view.State != test.want {
				t.Errorf("got %+v, want %s", view, test.want)
			}
		})
	}
}

func TestStagingMergesItsOwnPullRequest(t *testing.T) {
	view := promotionOf(promotionFile(t, "promotion-staging.json"), "notes-api", nil)
	if pr := view.PullRequest; pr == nil || pr.State != "merged" || pr.Number != 9 {
		t.Errorf("got pull request %+v", pr)
	}
}

func TestActorCannotBeForged(t *testing.T) {
	promotion := func(createActor string) kargo.Promotion {
		return kargo.Promotion{ObjectMeta: metav1.ObjectMeta{Namespace: "team-a", Annotations: map[string]string{
			kargo.AnnotationKeyCreateActor: createActor, annotationRequestedBy: "alice",
		}}}
	}
	for createActor, want := range map[string]string{
		"kubernetes:system:serviceaccount:team-a:team": "alice",
		"kubernetes:system:serviceaccount:team-b:team": "system:serviceaccount:team-b:team",
		"kubernetes:kubernetes-admin":                  "administrator (kubectl)",
		"kubernetes:alice":                             "administrator (kubectl)",
		"email:alice@idm.lab.localhost":                "alice@idm.lab.localhost",
		"preferred_username:mallory":                   "mallory",
		"":                                             "",
	} {
		if got := actorOf(promotion(createActor)); got != want {
			t.Errorf("create-actor %q: got %q, want %q", createActor, got, want)
		}
	}
}

func TestTrustedURL(t *testing.T) {
	for raw, want := range map[string]string{
		"https://github.com/bnidp/gitops/pull/5": "https://github.com/bnidp/gitops/pull/5",
		"https://ghcr.io/bnidp/notes-api":        "https://ghcr.io/bnidp/notes-api",
		"http://github.com/x":                    "",
		"javascript:alert(1)":                    "",
		"https://github.com.evil.example/x":      "",
		"https://github.com@evil.example/x":      "",
		"https://user@github.com/x":              "",
		"git@github.com:bnidp/x":                 "",
	} {
		if got := trustedURL(raw); got != want {
			t.Errorf("%s: got %q, want %q", raw, got, want)
		}
	}
}

func TestAppOf(t *testing.T) {
	warehouses := []kargo.Warehouse{{ObjectMeta: metav1.ObjectMeta{Name: "shop"}}, {ObjectMeta: metav1.ObjectMeta{Name: "shop-api"}}}
	for application, want := range map[string]string{
		"shop-staging": "shop", "shop-api-prod": "shop-api", "shop-api-preview-12": "shop-api",
		"shop-api": "", "team-a-pipelines": "", "shop-preview-x": "",
	} {
		if got := appOf(application, warehouses); got != want {
			t.Errorf("%s: got %q, want %q", application, got, want)
		}
	}
}

func TestLongMessagesAreCut(t *testing.T) {
	promotion := promotionFile(t, "promotion-errored.json")
	promotion.Status.Message = strings.Repeat("é", maxMessage)
	promotion.Status.State = &apiextensionsv1.JSON{Raw: []byte("not JSON")}
	view := promotionOf(promotion, "notes-api", nil)
	if len(view.Message) > maxMessage+len("…") || strings.ContainsRune(view.Message, '�') || view.PullRequest != nil {
		t.Errorf("got %d bytes, pull request %+v", len(view.Message), view.PullRequest)
	}
}

func TestSameVersionWithAnotherChart(t *testing.T) {
	freight := func(name, tag, chart string) kargo.Freight {
		return kargo.Freight{
			ObjectMeta: metav1.ObjectMeta{Name: name},
			Images:     []kargo.Image{{Tag: tag}},
			Commits:    []kargo.GitCommit{{RepoURL: "https://github.com/bnidp/shop.git", ID: "1111111aa", Tag: tag}, {RepoURL: "https://github.com/bnidp/platform.git", ID: chart}},
		}
	}
	labels := labelsOf([]kargo.Freight{freight("a", "v2", "aaaaaaaaa"), freight("b", "v1", "bbbbbbbbb"), freight("c", "v1", "ccccccccc")})
	for name, want := range map[string]string{"a": "v2", "b": "v1 (app chart bbbbbbb)", "c": "v1 (app chart ccccccc)"} {
		if labels[name] != want {
			t.Errorf("%s: got %q, want %q", name, labels[name], want)
		}
	}
}
