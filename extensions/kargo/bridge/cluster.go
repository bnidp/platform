package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	kargo "github.com/akuity/kargo/api/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/rest"
)

const (
	serviceAccountPrefix = "system:serviceaccount:"
	// The ServiceAccounts Kargo maps the admins and the viewers of a team to (charts/team).
	teamAccount   = "team"
	viewerAccount = "viewer"

	// The person behind a change. Kargo's own create-actor can only name the ServiceAccount.
	annotationRequestedBy = "platform.bnidp.io/requested-by"
	annotationAbortedBy   = "platform.bnidp.io/aborted-by"
)

var scheme = runtime.NewScheme()

func init() {
	utilruntime.Must(corev1.AddToScheme(scheme))
	utilruntime.Must(kargo.AddToScheme(scheme))
	metav1.AddToGroupVersion(scheme, corev1.SchemeGroupVersion)
}

// cluster is the only way to Kubernetes and Kargo.
type cluster struct {
	kube     *rest.Config
	kargoURL string
}

// project is one Kargo project, seen with the rights of its team. Another project is out of reach: the
// API server refuses this ServiceAccount there.
type project struct {
	name  string
	core  *rest.RESTClient
	kargo *rest.RESTClient
}

func teamUser(name string) string {
	return serviceAccountPrefix + name + ":" + teamAccount
}

func (c cluster) project(name string) (project, error) {
	client := func(path string, version schema.GroupVersion) (*rest.RESTClient, error) {
		cfg := rest.CopyConfig(c.kube)
		cfg.Impersonate = rest.ImpersonationConfig{UserName: teamUser(name)}
		cfg.APIPath = path
		cfg.GroupVersion = &version
		cfg.NegotiatedSerializer = serializer.NewCodecFactory(scheme).WithoutConversion()
		cfg.Timeout = 15 * time.Second
		return rest.RESTClientFor(cfg)
	}
	core, err := client("/api", corev1.SchemeGroupVersion)
	if err != nil {
		return project{}, fmt.Errorf("create the core client: %w", err)
	}
	kargoClient, err := client("/apis", kargo.GroupVersion)
	if err != nil {
		return project{}, fmt.Errorf("create the Kargo client: %w", err)
	}
	return project{name: name, core: core, kargo: kargoClient}, nil
}

func (p project) get(ctx context.Context, client *rest.RESTClient, resource, name string, into runtime.Object) error {
	return client.Get().Namespace(p.name).Resource(resource).Name(name).Do(ctx).Into(into)
}

func (p project) list(ctx context.Context, resource string, into runtime.Object) error {
	return p.kargo.Get().Namespace(p.name).Resource(resource).Do(ctx).Into(into)
}

func (p project) members(ctx context.Context) (members, error) {
	admins, err := p.groups(ctx, teamAccount)
	if err != nil {
		return members{}, err
	}
	viewers, err := p.groups(ctx, viewerAccount)
	if err != nil {
		return members{}, err
	}
	return members{admins: admins, viewers: viewers}, nil
}

func (p project) groups(ctx context.Context, name string) ([]string, error) {
	var account corev1.ServiceAccount
	if err := p.get(ctx, p.core, "serviceaccounts", name, &account); err != nil {
		return nil, err
	}
	groups, err := groupsOf(account.Annotations)
	if err != nil {
		return nil, fmt.Errorf("ServiceAccount %s/%s: %w", p.name, name, err)
	}
	return groups, nil
}

// state is everything the UI shows of a project.
type state struct {
	warehouses kargo.WarehouseList
	stages     kargo.StageList
	freight    kargo.FreightList
	promotions kargo.PromotionList
}

func (p project) state(ctx context.Context) (state, error) {
	var s state
	for resource, into := range map[string]runtime.Object{
		"warehouses": &s.warehouses, "stages": &s.stages, "freights": &s.freight, "promotions": &s.promotions,
	} {
		if err := p.list(ctx, resource, into); err != nil {
			return state{}, fmt.Errorf("list %s: %w", resource, err)
		}
	}
	return s, nil
}

// promote creates the smallest Promotion; Kargo's webhook fills in the rest and checks it again.
func (p project) promote(ctx context.Context, stage, freight, user string) (kargo.Promotion, error) {
	promotion := kargo.Promotion{
		TypeMeta: metav1.TypeMeta{APIVersion: kargo.GroupVersion.String(), Kind: "Promotion"},
		ObjectMeta: metav1.ObjectMeta{
			Namespace:    p.name,
			GenerateName: "promo-",
			Annotations:  map[string]string{annotationRequestedBy: user},
		},
		Spec: kargo.PromotionSpec{Stage: stage, Freight: freight},
	}
	var created kargo.Promotion
	err := p.kargo.Post().Namespace(p.name).Resource("promotions").Body(&promotion).Do(ctx).Into(&created)
	return created, err
}

func (p project) abort(ctx context.Context, promotion, user string) error {
	request, err := json.Marshal(kargo.AbortPromotionRequest{Action: kargo.AbortActionTerminate})
	if err != nil {
		return fmt.Errorf("encode the abort request: %w", err)
	}
	patch, err := json.Marshal(map[string]map[string]map[string]string{
		"metadata": {"annotations": {kargo.AnnotationKeyAbort: string(request), annotationAbortedBy: user}},
	})
	if err != nil {
		return fmt.Errorf("encode the abort patch: %w", err)
	}
	return p.kargo.Patch(types.MergePatchType).Namespace(p.name).Resource("promotions").Name(promotion).Body(patch).Do(ctx).Error()
}

// refresh asks Kargo's API to look for new versions now. Kargo lets everyone who can read a Warehouse do
// that and writes the annotation itself, so neither the team nor the bridge needs a right to change one.
// The API does not know impersonation: this one call is made as the bridge, after its caller was checked.
func (c cluster) refresh(ctx context.Context, projectName, warehouse string) error {
	token, err := os.ReadFile(c.kube.BearerTokenFile)
	if err != nil {
		return fmt.Errorf("read the bridge's own token: %w", err)
	}
	target, err := url.JoinPath(c.kargoURL, "v1beta1", "projects", projectName, "warehouses", warehouse, "refresh")
	if err != nil {
		return fmt.Errorf("build the refresh URL for %s/%s: %w", projectName, warehouse, err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, target, nil)
	if err != nil {
		return fmt.Errorf("build the refresh request for %s: %w", target, err)
	}
	request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(string(token)))
	client := http.Client{
		Timeout: 15 * time.Second,
		// A redirect could carry the token elsewhere.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("call Kargo's API: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		body, err := io.ReadAll(io.LimitReader(response.Body, 2048))
		if err != nil {
			return fmt.Errorf("refresh %s/%s: status %d, unreadable body: %w", projectName, warehouse, response.StatusCode, err)
		}
		return fmt.Errorf("refresh %s/%s: status %d: %s", projectName, warehouse, response.StatusCode, body)
	}
	return nil
}
