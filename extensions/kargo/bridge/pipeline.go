package main

import (
	"cmp"
	"encoding/json"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	kargo "github.com/akuity/kargo/api/v1alpha1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// What the browser gets. Text from Kargo stays text: the UI never renders it as HTML.
type (
	overview struct {
		Project string `json:"project"`
		// The app of the Application the request came from; empty for the team's own Application.
		App       string     `json:"app"`
		MayAct    bool       `json:"mayAct"`
		Pipelines []pipeline `json:"pipelines"`
	}
	pipeline struct {
		App       string          `json:"app"`
		Warehouse warehouseStatus `json:"warehouse"`
		// Newest first.
		Versions []version       `json:"versions"`
		Stages   []stageStatus   `json:"stages"`
		History  []promotionView `json:"history"`
	}
	warehouseStatus struct {
		Name      string     `json:"name"`
		Ready     bool       `json:"ready"`
		Message   string     `json:"message"`
		CheckedAt *time.Time `json:"checkedAt"`
	}
	// version is one Freight.
	version struct {
		Freight      string     `json:"freight"`
		Label        string     `json:"label"`
		DiscoveredAt time.Time  `json:"discoveredAt"`
		Images       []imageRef `json:"images"`
		Commits      []commit   `json:"commits"`
		VerifiedIn   []string   `json:"verifiedIn"`
	}
	imageRef struct {
		Repo   string `json:"repo"`
		Tag    string `json:"tag"`
		Digest string `json:"digest"`
		URL    string `json:"url"`
	}
	commit struct {
		Repo       string `json:"repo"`
		ID         string `json:"id"`
		Tag        string `json:"tag"`
		Message    string `json:"message"`
		URL        string `json:"url"`
		ReleaseURL string `json:"releaseUrl"`
	}
	stageStatus struct {
		Name string `json:"name"`
		Env  string `json:"env"`
		// Whether Kargo promotes here by itself, and whether an older version chosen by hand stopped that.
		Automatic bool `json:"automatic"`
		Held      bool `json:"held"`
		// Whether a person has to merge a pull request.
		Approval bool     `json:"approval"`
		Upstream []string `json:"upstream"`
		Freight  string   `json:"freight"`
		Health   string   `json:"health"`
		Message  string   `json:"message"`
		// Freight that may be promoted here now.
		Available []string `json:"available"`
		// Not finished yet, the running one first.
		Active []promotionView `json:"active"`
	}
	promotionView struct {
		Name        string           `json:"name"`
		Stage       string           `json:"stage"`
		Env         string           `json:"env"`
		Freight     string           `json:"freight"`
		Label       string           `json:"label"`
		Phase       string           `json:"phase"`
		Message     string           `json:"message"`
		Actor       string           `json:"actor"`
		AbortedBy   string           `json:"abortedBy"`
		CreatedAt   time.Time        `json:"createdAt"`
		FinishedAt  *time.Time       `json:"finishedAt"`
		Steps       []stepView       `json:"steps"`
		PullRequest *pullRequestView `json:"pullRequest"`
	}
	stepView struct {
		Name       string     `json:"name"`
		Uses       string     `json:"uses"`
		Status     string     `json:"status"`
		Message    string     `json:"message"`
		StartedAt  *time.Time `json:"startedAt"`
		FinishedAt *time.Time `json:"finishedAt"`
	}
	pullRequestView struct {
		URL    string `json:"url"`
		Number int64  `json:"number"`
		// waiting (for a person), merging (by Kargo), merged, closed, or left: Kargo stopped before it was merged.
		State string `json:"state"`
	}
)

const (
	maxVersions = 20
	maxHistory  = 20
	maxMessage  = 2000

	stepOpenPR  = "git-open-pr"
	stepWaitPR  = "git-wait-for-pr"
	stepMergePR = "git-merge-pr"
	stepUnrun   = "Pending"

	// In place of the user in a kubeconfig, which reads like the name of a person.
	withKubectl = "administrator (kubectl)"
)

var previewSuffix = regexp.MustCompile(`^-preview-[0-9]+$`)

// appOf finds the app behind an Application named <app>-staging, <app>-prod or <app>-preview-<n>.
func appOf(application string, warehouses []kargo.Warehouse) string {
	for _, warehouse := range warehouses {
		suffix, found := strings.CutPrefix(application, warehouse.Name)
		if found && (suffix == "-staging" || suffix == "-prod" || previewSuffix.MatchString(suffix)) {
			return warehouse.Name
		}
	}
	return ""
}

// overviewFor builds the answer for one caller. Someone outside the team was only allowed to see one
// Application, so gets the pipeline of that app and not its neighbours.
func overviewFor(c caller, member, admin bool, s state) overview {
	app := appOf(c.application, s.warehouses.Items)
	result := overview{Project: c.project, App: app, MayAct: admin, Pipelines: []pipeline{}}
	for _, warehouse := range s.warehouses.Items {
		if member || app == warehouse.Name {
			result.Pipelines = append(result.Pipelines, pipelineOf(warehouse, s))
		}
	}
	slices.SortFunc(result.Pipelines, func(a, b pipeline) int { return cmp.Compare(a.App, b.App) })
	return result
}

func pipelineOf(warehouse kargo.Warehouse, s state) pipeline {
	freight := freightOf(warehouse.Name, s.freight.Items)
	labels := labelsOf(freight)
	result := pipeline{
		App:       warehouse.Name,
		Warehouse: warehouseOf(warehouse),
		Versions:  []version{},
		Stages:    []stageStatus{},
		History:   []promotionView{},
	}
	used := map[string]bool{}
	for _, stage := range s.stages.Items {
		if !requests(stage, warehouse.Name) {
			continue
		}
		promotions := promotionsOf(stage, warehouse.Name, s.promotions.Items, labels)
		status := stageOf(stage, warehouse.Name, freight, promotions)
		used[status.Freight] = true
		result.Stages = append(result.Stages, status)
		result.History = append(result.History, promotions...)
	}
	// Upstream first: staging, then prod.
	slices.SortStableFunc(result.Stages, func(a, b stageStatus) int {
		return cmp.Or(cmp.Compare(len(a.Upstream), len(b.Upstream)), cmp.Compare(a.Name, b.Name))
	})
	slices.SortFunc(result.History, func(a, b promotionView) int {
		return cmp.Or(b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.Name, a.Name))
	})
	result.History = result.History[:min(len(result.History), maxHistory)]
	for i, f := range freight {
		if i < maxVersions || used[f.Name] {
			result.Versions = append(result.Versions, versionOf(f, labels[f.Name]))
		}
	}
	return result
}

// freightOf is the Freight of one Warehouse, newest first.
func freightOf(warehouse string, all []kargo.Freight) []kargo.Freight {
	freight := slices.DeleteFunc(slices.Clone(all), func(f kargo.Freight) bool { return f.Origin.Name != warehouse })
	slices.SortFunc(freight, func(a, b kargo.Freight) int {
		return cmp.Or(b.EffectiveDiscoveredAt().Compare(a.EffectiveDiscoveredAt()), cmp.Compare(a.Name, b.Name))
	})
	return freight
}

func requests(stage kargo.Stage, warehouse string) bool {
	return slices.ContainsFunc(stage.Spec.RequestedFreight, func(r kargo.FreightRequest) bool {
		return r.Origin.Name == warehouse
	})
}

// labelOf is the version people know: the tag of the image, else of a commit, else the Freight's name.
func labelOf(images []kargo.Image, commits []kargo.GitCommit, name string) string {
	for _, image := range images {
		if image.Tag != "" {
			return image.Tag
		}
	}
	for _, c := range commits {
		if c.Tag != "" {
			return c.Tag
		}
	}
	return name[:min(len(name), 7)]
}

// labelsOf names every Freight. A new chart makes a new Freight of the same app version, so where a label
// comes twice, the commit of the chart, which has no version, tells them apart.
func labelsOf(freight []kargo.Freight) map[string]string {
	labels, count := map[string]string{}, map[string]int{}
	for _, f := range freight {
		labels[f.Name] = labelOf(f.Images, f.Commits, f.Name)
		count[labels[f.Name]]++
	}
	for _, f := range freight {
		if label := labels[f.Name]; count[label] > 1 {
			labels[f.Name] = label + " (" + distinction(f) + ")"
		}
	}
	return labels
}

func distinction(f kargo.Freight) string {
	for _, c := range f.Commits {
		if c.Tag == "" {
			return "app chart " + c.ID[:min(len(c.ID), 7)]
		}
	}
	return f.Name[:min(len(f.Name), 7)]
}

func warehouseOf(warehouse kargo.Warehouse) warehouseStatus {
	status := warehouseStatus{Name: warehouse.Name}
	if ready := meta.FindStatusCondition(warehouse.Status.Conditions, kargo.ConditionTypeReady); ready != nil {
		status.Ready = ready.Status == metav1.ConditionTrue
		status.Message = truncated(ready.Message)
	}
	if found := warehouse.Status.DiscoveredArtifacts; found != nil {
		status.CheckedAt = timeOf(&found.DiscoveredAt)
	}
	return status
}

func versionOf(f kargo.Freight, label string) version {
	result := version{
		Freight:      f.Name,
		Label:        label,
		DiscoveredAt: f.EffectiveDiscoveredAt(),
		Images:       []imageRef{},
		Commits:      []commit{},
		VerifiedIn:   []string{},
	}
	for _, image := range f.Images {
		result.Images = append(result.Images, imageRef{
			Repo: image.RepoURL, Tag: image.Tag, Digest: image.Digest, URL: trustedURL("https://" + image.RepoURL),
		})
	}
	for _, c := range f.Commits {
		repo := strings.TrimSuffix(c.RepoURL, ".git")
		view := commit{Repo: repo, ID: c.ID, Tag: c.Tag, Message: truncated(c.Message), URL: trustedURL(repo + "/commit/" + url.PathEscape(c.ID))}
		if c.Tag != "" {
			view.ReleaseURL = trustedURL(repo + "/releases/tag/" + url.PathEscape(c.Tag))
		}
		result.Commits = append(result.Commits, view)
	}
	for stage := range f.Status.VerifiedIn {
		result.VerifiedIn = append(result.VerifiedIn, stage)
	}
	slices.Sort(result.VerifiedIn)
	return result
}

func envOf(stage, warehouse string) string {
	if env, found := strings.CutPrefix(stage, warehouse+"-"); found {
		return env
	}
	return stage
}

func stageOf(stage kargo.Stage, warehouse string, freight []kargo.Freight, promotions []promotionView) stageStatus {
	origin := string(kargo.FreightOriginKindWarehouse) + "/" + warehouse
	_, held := stage.Status.EffectiveAutoPromotionHolds[origin]
	status := stageStatus{
		Name:      stage.Name,
		Env:       envOf(stage.Name, warehouse),
		Automatic: stage.Status.AutoPromotionEnabled,
		Held:      held,
		Upstream:  []string{},
		Health:    "Unknown",
		Available: []string{},
		Active:    []promotionView{},
	}
	for _, request := range stage.Spec.RequestedFreight {
		status.Upstream = append(status.Upstream, request.Sources.Stages...)
	}
	if template := stage.Spec.PromotionTemplate; template != nil {
		status.Approval = slices.ContainsFunc(template.Spec.Steps, func(s kargo.PromotionStep) bool { return s.Uses == stepWaitPR })
	}
	if len(stage.Status.FreightHistory) > 0 {
		status.Freight = stage.Status.FreightHistory[0].Freight[origin].Name
	}
	if health := stage.Status.Health; health != nil {
		status.Health = string(health.Status)
		status.Message = truncated(strings.Join(health.Issues, "\n"))
	}
	if ready := meta.FindStatusCondition(stage.Status.Conditions, kargo.ConditionTypeReady); status.Message == "" && ready != nil && ready.Status != metav1.ConditionTrue {
		status.Message = truncated(ready.Message)
	}
	for i := range freight {
		if stage.IsFreightAvailable(&freight[i]) {
			status.Available = append(status.Available, freight[i].Name)
		}
	}
	for _, promotion := range promotions {
		if !finished(promotion.Phase) {
			status.Active = append(status.Active, promotion)
		}
	}
	slices.SortStableFunc(status.Active, func(a, b promotionView) int {
		running := string(kargo.PromotionPhaseRunning)
		if a.Phase != b.Phase && (a.Phase == running || b.Phase == running) {
			return map[bool]int{true: -1, false: 1}[a.Phase == running]
		}
		return cmp.Compare(a.Name, b.Name)
	})
	return status
}

func finished(phase string) bool {
	p := kargo.PromotionPhase(phase)
	return p.IsTerminal()
}

func promotionsOf(stage kargo.Stage, warehouse string, all []kargo.Promotion, labels map[string]string) []promotionView {
	views := []promotionView{}
	for _, promotion := range all {
		if promotion.Spec.Stage == stage.Name {
			views = append(views, promotionOf(promotion, warehouse, labels))
		}
	}
	return views
}

func promotionOf(p kargo.Promotion, warehouse string, labels map[string]string) promotionView {
	label, known := labels[p.Spec.Freight]
	if !known { // the Freight is gone, but the Promotion remembers it
		label = labelOf(nil, nil, p.Spec.Freight)
		if f := p.Status.Freight; f != nil {
			label = labelOf(f.Images, f.Commits, p.Spec.Freight)
		}
	}
	phase := p.Status.Phase
	if phase == "" { // the controller has not seen it yet
		phase = kargo.PromotionPhasePending
	}
	return promotionView{
		Name:        p.Name,
		Stage:       p.Spec.Stage,
		Env:         envOf(p.Spec.Stage, warehouse),
		Freight:     p.Spec.Freight,
		Label:       label,
		Phase:       string(phase),
		Message:     truncated(p.Status.Message),
		Actor:       actorOf(p),
		AbortedBy:   p.Annotations[annotationAbortedBy],
		CreatedAt:   p.CreationTimestamp.Time,
		FinishedAt:  timeOf(p.Status.FinishedAt),
		Steps:       stepsOf(p),
		PullRequest: pullRequestOf(p),
	}
}

// actorOf names who asked for a Promotion. The bridge's annotation counts only on Promotions the bridge
// made: Kargo sets create-actor itself and keeps it, so nobody can sign with another name through Kargo.
func actorOf(p kargo.Promotion) string {
	actor := p.Annotations[kargo.AnnotationKeyCreateActor]
	if actor == kargo.EventActorKubernetesUserPrefix+teamUser(p.Namespace) {
		if user := p.Annotations[annotationRequestedBy]; user != "" {
			return user
		}
	}
	// Only administrators have a kubeconfig.
	if user, found := strings.CutPrefix(actor, kargo.EventActorKubernetesUserPrefix); found && !strings.HasPrefix(user, serviceAccountPrefix) {
		return withKubectl
	}
	if _, name, found := strings.Cut(actor, ":"); found {
		return name
	}
	return actor
}

func stepsOf(p kargo.Promotion) []stepView {
	steps := make([]stepView, len(p.Spec.Steps))
	for i, step := range p.Spec.Steps {
		steps[i] = stepView{Name: step.GetAlias(i), Uses: step.Uses, Status: stepUnrun}
		if i < len(p.Status.StepExecutionMetadata) {
			run := p.Status.StepExecutionMetadata[i]
			steps[i].Status = string(run.Status)
			steps[i].Message = truncated(run.Message)
			steps[i].StartedAt = timeOf(run.StartedAt)
			steps[i].FinishedAt = timeOf(run.FinishedAt)
		}
	}
	return steps
}

// prOutput is what Kargo's steps say about a pull request. Only the waiting step knows open and merged.
type prOutput struct {
	PR struct {
		ID     int64  `json:"id"`
		URL    string `json:"url"`
		Open   *bool  `json:"open"`
		Merged *bool  `json:"merged"`
	} `json:"pr"`
}

// pullRequestOf finds the pull request a Promotion opened. A person merges it (git-wait-for-pr) or Kargo
// itself (git-merge-pr).
func pullRequestOf(p kargo.Promotion) *pullRequestView {
	if p.Status.State == nil {
		return nil
	}
	var outputs map[string]json.RawMessage
	if err := json.Unmarshal(p.Status.State.Raw, &outputs); err != nil {
		return nil
	}
	steps := stepsOf(p)
	var opened, waited prOutput
	byKargo, mergedByKargo := false, false
	for _, step := range steps {
		output, target := outputs[step.Name], (*prOutput)(nil)
		switch step.Uses {
		case stepOpenPR:
			target = &opened
		case stepWaitPR:
			target = &waited
		case stepMergePR:
			byKargo = true
			mergedByKargo = step.Status == string(kargo.PromotionStepStatusSucceeded)
		}
		if target != nil && output != nil {
			if err := json.Unmarshal(output, target); err != nil {
				return nil
			}
		}
	}
	if opened.PR.URL == "" {
		return nil
	}
	view := pullRequestView{URL: trustedURL(opened.PR.URL), Number: opened.PR.ID}
	switch open, merged := waited.PR.Open, waited.PR.Merged; {
	case mergedByKargo || merged != nil && *merged:
		view.State = "merged"
	case open != nil && !*open:
		view.State = "closed"
	case p.Status.Phase.IsTerminal():
		view.State = "left"
	case byKargo:
		view.State = "merging"
	default:
		view.State = "waiting"
	}
	return &view
}

// trustedURL drops every link that does not lead to GitHub or its registry. The UI checks again.
func trustedURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || (parsed.Host != "github.com" && parsed.Host != "ghcr.io") {
		return ""
	}
	return parsed.String()
}

func truncated(text string) string {
	if len(text) <= maxMessage {
		return text
	}
	cut := maxMessage
	for !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "…"
}

func timeOf(t *metav1.Time) *time.Time {
	if t == nil || t.IsZero() {
		return nil
	}
	return &t.Time
}
