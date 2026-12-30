package main

import (
	"context"
	"net/url"
	"slices"
	"strings"

	"github.com/bnidp/platform/extensions/jira/request"
)

const (
	crossplaneAPI = "/apis/team.github.m.upbound.io/v1alpha1/namespaces/crossplane-system/"
	filesAPI      = "/apis/repo.github.m.upbound.io/v1alpha1/namespaces/crossplane-system/repositoryfiles/"
	teamsAPI      = "/apis/platform.bnidp.io/v1alpha1/namespaces/crossplane-system/githubteams/"
	groupsAPI     = "/apis/kaniop.rs/v1beta1/namespaces/kanidm-system/kanidmgroups/"
	personsAPI    = "/apis/kaniop.rs/v1beta1/namespaces/kanidm-system/kanidmpersonaccounts/"
	applications  = "/apis/argoproj.io/v1alpha1/namespaces/argocd-system/applications"
	namespaces    = "/api/v1/namespaces/"
)

// cluster looks whether Flux and Crossplane have made, or taken away, what the catalog says.
type cluster struct{ api api }

// state returns whether an object exists and whether it is ready.
func (c cluster) state(ctx context.Context, path string) (exists, ready bool, err error) {
	var object struct {
		Metadata struct {
			DeletionTimestamp string `json:"deletionTimestamp"`
		} `json:"metadata"`
		Status struct {
			Ready      bool `json:"ready"`
			Conditions []struct {
				Type   string `json:"type"`
				Status string `json:"status"`
			} `json:"conditions"`
		} `json:"status"`
	}
	if err := c.api.call(ctx, "GET", path, "application/json", nil, &object); err != nil {
		if notFound(err) {
			return false, false, nil
		}
		return false, false, err
	}
	ready = object.Status.Ready
	for _, condition := range object.Status.Conditions {
		ready = ready || (condition.Type == "Ready" && condition.Status == "True")
	}
	return true, ready && object.Metadata.DeletionTimestamp == "", nil
}

func (c cluster) allReady(ctx context.Context, paths []string) (bool, error) {
	for _, path := range paths {
		if _, ready, err := c.state(ctx, path); err != nil || !ready {
			return false, err
		}
	}
	return true, nil
}

func (c cluster) allGone(ctx context.Context, paths []string) (bool, error) {
	for _, path := range paths {
		if exists, _, err := c.state(ctx, path); err != nil || exists {
			return false, err
		}
	}
	return true, nil
}

// inGroup tells whether a person is in a group of Kanidm, and whether Kanidm has the group as the catalog wants it.
func (c cluster) inGroup(ctx context.Context, group, person string) (member, settled bool, err error) {
	var object struct {
		Metadata struct {
			Generation int64 `json:"generation"`
		} `json:"metadata"`
		Spec struct {
			Members []string `json:"members"`
		} `json:"spec"`
		Status struct {
			Conditions []struct {
				Type               string `json:"type"`
				Status             string `json:"status"`
				ObservedGeneration int64  `json:"observedGeneration"`
			} `json:"conditions"`
		} `json:"status"`
	}
	if err := c.api.call(ctx, "GET", groupsAPI+group, "application/json", nil, &object); err != nil {
		return false, false, err
	}
	for _, condition := range object.Status.Conditions {
		if condition.Type == "MembersUpdated" && condition.Status == "True" && condition.ObservedGeneration == object.Metadata.Generation {
			settled = true
		}
	}
	return slices.Contains(object.Spec.Members, person), settled, nil
}

// hasRole looks at both groups of the team: who is in both is an admin.
func (c cluster) hasRole(ctx context.Context, team, person string, role request.Role) (bool, error) {
	admin, adminsSettled, err := c.inGroup(ctx, team, person)
	if err != nil {
		return false, err
	}
	viewer, viewersSettled, err := c.inGroup(ctx, team+"-viewers", person)
	if err != nil {
		return false, err
	}
	return adminsSettled && viewersSettled && admin == (role == request.Admin) && viewer == (role == request.Viewer), nil
}

func appObjects(team string, app request.App) []string {
	access := app.Name
	if app.Repository != "" {
		access = app.Repository + "." + team
	}
	paths := []string{crossplaneAPI + "teamrepositories/" + access}
	if app.Template != "" {
		paths = append(paths, filesAPI+app.Name+"-codeowners")
	}
	return paths
}

// done tells whether everything a request asked for is there, or gone.
func (c cluster) done(ctx context.Context, r request.Request) (bool, error) {
	switch r.Action {
	case request.NewTeam:
		paths := []string{teamsAPI + r.Team}
		for _, member := range r.Members {
			paths = append(paths, personsAPI+member.Name)
		}
		if r.App != nil {
			paths = append(paths, appObjects(r.Team, *r.App)...)
		}
		exists, _, err := c.state(ctx, namespaces+r.Team+"-prod")
		if err != nil || !exists {
			return false, err
		}
		return c.allReady(ctx, paths)
	case request.AddApp:
		return c.allReady(ctx, appObjects(r.Team, *r.App))
	case request.AddPerson:
		return c.allReady(ctx, []string{personsAPI + r.Members[0].Name})
	case request.SetRole:
		return c.hasRole(ctx, r.Team, r.Name, r.Role)
	case request.RemoveApp:
		return c.allGone(ctx, []string{applications + "/" + r.Name + "-staging", applications + "/" + r.Name + "-prod"})
	case request.RemovePerson:
		return c.allGone(ctx, []string{personsAPI + r.Name})
	default: // RemoveTeam: the others are above
		return c.allGone(ctx, []string{namespaces + r.Team + "-staging", namespaces + r.Team + "-prod", namespaces + r.Team + "-preview"})
	}
}

// hasApplications tells whether Argo CD still has something of the team to delete. It does that with the rights of
// the team, so the team must stay until then.
func (c cluster) hasApplications(ctx context.Context, team string) (bool, error) {
	next := ""
	for {
		var list struct {
			Metadata struct {
				Continue string `json:"continue"`
			} `json:"metadata"`
			Items []struct {
				Metadata struct {
					OwnerReferences []struct {
						Name string `json:"name"`
					} `json:"ownerReferences"`
				} `json:"metadata"`
			} `json:"items"`
		}
		path := applications + "?limit=200&continue=" + url.QueryEscape(next)
		// Without the bodies, which are large.
		if err := c.api.call(ctx, "GET", path, "application/json;as=PartialObjectMetadataList;g=meta.k8s.io;v=v1", nil, &list); err != nil {
			return false, err
		}
		for _, item := range list.Items {
			for _, owner := range item.Metadata.OwnerReferences {
				if env, found := strings.CutPrefix(owner.Name, team+"-"); found && (env == "staging" || env == "prod" || env == "preview") {
					return true, nil
				}
			}
		}
		if next = list.Metadata.Continue; next == "" {
			return false, nil
		}
	}
}
