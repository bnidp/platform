package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"strings"

	kargo "github.com/akuity/kargo/api/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/util/validation"
)

const maxBody = 4 << 10

var notJSON = problem{http.StatusUnsupportedMediaType, "not-json", "The request must be application/json."}

// problem is an error the caller may read. Everything else is logged and answered without its text.
type problem struct {
	status  int
	code    string
	message string
}

func (p problem) Error() string { return p.message }

type failure struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	Reference string `json:"reference"`
}

type handler struct {
	token   string
	admins  []string
	cluster cluster
	stores  stores
}

func newHandler(token string, admins []string, c cluster, s stores) http.Handler {
	h := handler{token: token, admins: admins, cluster: c, stores: s}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.Handle("GET /pipelines", h.route(h.overview))
	mux.Handle("GET /app/metrics", h.route(h.appMetrics))
	mux.Handle("GET /app/logs", h.route(h.appLogs))
	mux.Handle("GET /app/events", h.route(h.appEvents))
	mux.Handle("GET /app/vulnerabilities", h.route(h.appVulnerabilities))
	mux.Handle("GET /app/overview", h.route(h.appOverview))
	mux.Handle("POST /promotions", h.route(h.promote))
	mux.Handle("POST /promotions/abort", h.route(h.abort))
	mux.Handle("POST /warehouses/refresh", h.route(h.refresh))
	return mux
}

type action func(r *http.Request, c caller, p project) (any, error)

// route is the only way to an action: it proves that Argo CD sent the request, takes the identity and
// the project from Argo CD's headers and hides what went wrong inside.
func (h handler) route(do action) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result, err := h.answer(w, r, do)
		if err == nil {
			respond(w, http.StatusOK, result)
			return
		}
		reference := rand.Text()[:8]
		slog.Warn("request failed", "reference", reference, "method", r.Method, "path", r.URL.Path,
			"user", r.Header.Values(headerUsername), "project", r.Header.Values(headerProject), "error", err)
		shown := visible(err)
		respond(w, shown.status, failure{Code: shown.code, Message: shown.message, Reference: reference})
	})
}

func (h handler) answer(w http.ResponseWriter, r *http.Request, do action) (any, error) {
	if !fromArgoCD(r.Header, h.token) {
		return nil, problem{http.StatusUnauthorized, "not-argocd", "Only Argo CD may call this service."}
	}
	if r.Method != http.MethodGet {
		if err := fromOurPage(r.Header); err != nil {
			return nil, err
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	}
	c, err := callerFrom(r.Header)
	if err != nil {
		return nil, errors.Join(problem{http.StatusBadRequest, "no-pipelines", "This Application does not belong to a team with Kargo pipelines."}, err)
	}
	p, err := h.cluster.project(c.project)
	if err != nil {
		return nil, err
	}
	return do(r, c, p)
}

// fromOurPage refuses a change that another site could trigger with the user's Argo CD cookie. That cookie
// is SameSite=Lax, which does not help against the teams' own apps: they are on the same site
// (lab.localhost). JSON and Argo CD's required headers already need a CORS preflight that nobody answers;
// Sec-Fetch-Site is set by the browser and cannot be set by a page.
func fromOurPage(header http.Header) error {
	contentType, err := single(header, "Content-Type")
	if err != nil {
		return notJSON
	}
	if mediaType, _, err := mime.ParseMediaType(contentType); err != nil || mediaType != "application/json" {
		return notJSON
	}
	if site, err := single(header, "Sec-Fetch-Site"); err != nil || site != "same-origin" {
		return problem{http.StatusForbidden, "cross-site", "Changes are accepted from the Argo CD page only."}
	}
	return nil
}

func (h handler) overview(r *http.Request, c caller, p project) (any, error) {
	team, err := p.members(r.Context())
	if err != nil {
		return nil, notAProject(err)
	}
	s, err := p.state(r.Context())
	if err != nil {
		return nil, err
	}
	return overviewFor(c, maySee(c, team, h.admins), mayAct(c, team, h.admins), s), nil
}

// notAProject: without a Kargo project there is no ServiceAccount `team`, and the API server says forbidden.
func notAProject(err error) error {
	if apierrors.IsForbidden(err) || apierrors.IsNotFound(err) {
		return errors.Join(problem{http.StatusNotFound, "no-pipelines", "Kargo has no pipelines for this Argo CD project."}, err)
	}
	return err
}

// authorize lets only members of the project's team and platform admins read metrics and logs.
func (h handler) authorize(ctx context.Context, c caller, p project) error {
	team, err := p.members(ctx)
	if err != nil {
		return notAProject(err)
	}
	if !maySee(c, team, h.admins) {
		return problem{http.StatusForbidden, "not-a-member", "Only members of the team may see this."}
	}
	return nil
}

// authorizeChange lets only admins of the project's team and platform admins change something.
func (h handler) authorizeChange(ctx context.Context, c caller, p project) error {
	team, err := p.members(ctx)
	if err != nil {
		return notAProject(err)
	}
	if !mayAct(c, team, h.admins) {
		return problem{http.StatusForbidden, "not-an-admin", "Only admins of the team may do this."}
	}
	return nil
}

func (h handler) promote(r *http.Request, c caller, p project) (any, error) {
	ctx := r.Context()
	var body struct {
		Stage   string `json:"stage"`
		Freight string `json:"freight"`
	}
	if err := decode(r, &body, &body.Stage, &body.Freight); err != nil {
		return nil, err
	}
	if err := h.authorizeChange(ctx, c, p); err != nil {
		return nil, err
	}
	var stage kargo.Stage
	if err := p.get(ctx, p.kargo, "stages", body.Stage, &stage); err != nil {
		return nil, err
	}
	var freight kargo.Freight
	if err := p.get(ctx, p.kargo, "freights", body.Freight, &freight); err != nil {
		return nil, err
	}
	if !stage.IsFreightAvailable(&freight) {
		return nil, problem{http.StatusConflict, "not-available", "This version is not verified in the stage before, so it cannot be promoted here yet."}
	}
	var promotions kargo.PromotionList
	if err := p.list(ctx, "promotions", &promotions); err != nil {
		return nil, err
	}
	for _, other := range promotions.Items {
		if other.Spec.Stage == stage.Name && !other.Status.Phase.IsTerminal() {
			return nil, problem{http.StatusConflict, "busy", "Another promotion to this stage is not finished. Wait for it, or abort it first."}
		}
	}
	created, err := p.promote(ctx, stage.Name, freight.Name, c.user)
	if err != nil {
		return nil, err
	}
	slog.Info("promotion created", "user", c.user, "project", c.project, "stage", stage.Name, "freight", freight.Name, "promotion", created.Name)
	return map[string]string{"promotion": created.Name}, nil
}

func (h handler) abort(r *http.Request, c caller, p project) (any, error) {
	ctx := r.Context()
	var body struct {
		Promotion string `json:"promotion"`
	}
	if err := decode(r, &body, &body.Promotion); err != nil {
		return nil, err
	}
	if err := h.authorizeChange(ctx, c, p); err != nil {
		return nil, err
	}
	var promotion kargo.Promotion
	if err := p.get(ctx, p.kargo, "promotions", body.Promotion, &promotion); err != nil {
		return nil, err
	}
	if promotion.Status.Phase.IsTerminal() {
		return nil, problem{http.StatusConflict, "finished", "This promotion is already finished."}
	}
	if err := p.abort(ctx, promotion.Name, c.user); err != nil {
		return nil, err
	}
	slog.Info("promotion aborted", "user", c.user, "project", c.project, "promotion", promotion.Name)
	return map[string]string{"promotion": promotion.Name}, nil
}

func (h handler) refresh(r *http.Request, c caller, p project) (any, error) {
	ctx := r.Context()
	var body struct {
		Warehouse string `json:"warehouse"`
	}
	if err := decode(r, &body, &body.Warehouse); err != nil {
		return nil, err
	}
	if err := h.authorizeChange(ctx, c, p); err != nil {
		return nil, err
	}
	// As the team: proves that the Warehouse is in this project before the bridge uses its own token.
	var warehouse kargo.Warehouse
	if err := p.get(ctx, p.kargo, "warehouses", body.Warehouse, &warehouse); err != nil {
		return nil, err
	}
	if err := h.cluster.refresh(ctx, c.project, warehouse.Name); err != nil {
		return nil, err
	}
	slog.Info("warehouse refreshed", "user", c.user, "project", c.project, "warehouse", warehouse.Name)
	return map[string]string{"warehouse": warehouse.Name}, nil
}

// decode reads a small JSON object with exactly these fields, each the name of a Kubernetes object.
func decode(r *http.Request, into any, names ...*string) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return errors.Join(problem{http.StatusBadRequest, "invalid-request", "The request is not valid."}, err)
	}
	for _, name := range names {
		if errs := validation.IsDNS1123Subdomain(*name); len(errs) > 0 {
			return errors.Join(problem{http.StatusBadRequest, "invalid-request", "The request is not valid."},
				fmt.Errorf("name %q: %s", *name, strings.Join(errs, "; ")))
		}
	}
	return nil
}

// visible picks what the browser may know about an error.
func visible(err error) problem {
	var known problem
	switch {
	case errors.As(err, &known):
		return known
	case apierrors.IsNotFound(err):
		return problem{http.StatusNotFound, "not-found", "This no longer exists in Kargo. Reload to see the current state."}
	case apierrors.IsForbidden(err):
		return problem{http.StatusForbidden, "forbidden", "Kargo does not allow the team to do this."}
	case apierrors.IsInvalid(err), apierrors.IsBadRequest(err), apierrors.IsConflict(err):
		return problem{http.StatusConflict, "refused", "Kargo refused this. Reload to see the current state."}
	default:
		return problem{http.StatusBadGateway, "unavailable", "Kargo did not answer as expected. Try again in a moment."}
	}
}

func respond(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		slog.Warn("response not written", "error", err)
	}
}
