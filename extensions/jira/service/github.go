package main

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/bnidp/platform/extensions/jira/request"
)

const (
	workflowFile = "catalog.yaml"
	githubJSON   = "application/vnd.github+json"
	stepRelease  = "Release"
)

// github starts the workflow that changes the catalog, and looks how it goes. Its token can do nothing else.
type github struct {
	api        api
	repository string
}

// workflowRun is a run of the workflow for one order.
type workflowRun struct {
	ID         int64  `json:"id"`
	Title      string `json:"display_title"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	URL        string `json:"html_url"`
}

func (g github) workflow() string {
	return "/repos/" + g.repository + "/actions/workflows/" + workflowFile
}

func (g github) order(ctx context.Context, o request.Order, encoded, signature string) error {
	return g.api.call(ctx, "POST", g.workflow()+"/dispatches", githubJSON, map[string]any{
		"ref": "main", "inputs": map[string]string{"issue": o.Issue, "id": o.ID, "order": encoded, "signature": signature},
	}, nil)
}

// find returns the run of an order, by its name, and whether there is one.
func (g github) find(ctx context.Context, issue, id string, since time.Time) (workflowRun, bool, error) {
	const size = 100
	created := url.QueryEscape(">=" + since.Add(-5*time.Minute).UTC().Format("2006-01-02T15:04:05Z"))
	for page := 1; ; page++ {
		var runs struct {
			Runs []workflowRun `json:"workflow_runs"`
		}
		path := g.workflow() + "/runs?event=workflow_dispatch&per_page=" + strconv.Itoa(size) + "&created=" + created + "&page=" + strconv.Itoa(page)
		if err := g.api.call(ctx, "GET", path, githubJSON, nil, &runs); err != nil {
			return workflowRun{}, false, err
		}
		for _, candidate := range runs.Runs {
			if candidate.Title == issue+" "+id {
				return candidate, true, nil
			}
		}
		if len(runs.Runs) < size {
			return workflowRun{}, false, nil
		}
	}
}

// failedStep names the step at which a run ended.
func (g github) failedStep(ctx context.Context, id int64) (string, error) {
	var jobs struct {
		Jobs []struct {
			Steps []struct {
				Name       string `json:"name"`
				Conclusion string `json:"conclusion"`
			} `json:"steps"`
		} `json:"jobs"`
	}
	if err := g.api.call(ctx, "GET", "/repos/"+g.repository+"/actions/runs/"+strconv.FormatInt(id, 10)+"/jobs", githubJSON, nil, &jobs); err != nil {
		return "", err
	}
	for _, job := range jobs.Jobs {
		for _, step := range job.Steps {
			if step.Conclusion != "" && step.Conclusion != "success" && step.Conclusion != "skipped" {
				return step.Name, nil
			}
		}
	}
	return "", nil
}

// pullRequest returns the address of the pull request of an order, or nothing while there is none.
func (g github) pullRequest(ctx context.Context, issue, id string) (string, error) {
	owner, _, _ := strings.Cut(g.repository, "/")
	head := url.QueryEscape(owner + ":jira/" + strings.ToLower(issue) + "-" + id)
	var found []struct {
		URL string `json:"html_url"`
	}
	if err := g.api.call(ctx, "GET", "/repos/"+g.repository+"/pulls?state=all&head="+head, githubJSON, nil, &found); err != nil {
		return "", err
	}
	if len(found) == 0 {
		return "", nil
	}
	return found[0].URL, nil
}
