package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The longest text that somebody searches for, in characters.
const maxSearch = 200

// question is what a browser may choose. The namespace and the app are not in it: they come from the Application.
type question struct {
	period period
	kind   string // with name: one resource of the Application. Without: all of it.
	name   string
	text   string
	level  string
}

// questionFrom reads the parameters with these names. Anything else in the query is refused, so that nobody takes a
// filter for working that is not even read.
func questionFrom(raw string, allowed ...string) (question, error) {
	refuse := func(why string) (question, error) {
		return question{}, errors.Join(invalidRequest, fmt.Errorf("query %q: %s", raw, why))
	}
	query, err := url.ParseQuery(raw)
	if err != nil {
		return refuse(err.Error())
	}
	for name, values := range query {
		if !slices.Contains(allowed, name) || len(values) != 1 || values[0] == "" {
			return refuse(fmt.Sprintf("want each of %v at most once", allowed))
		}
	}
	q := question{kind: query.Get("kind"), name: query.Get("name"), text: query.Get("text"), level: query.Get("level")}
	var found bool
	if q.period, found = periods[query.Get("range")]; !found {
		return refuse("want a range, one of 1h, 6h, 24h, 7d")
	}
	if (q.kind == "") != (q.name == "") {
		return refuse("want kind and name together")
	}
	if !utf8.ValidString(q.text) || utf8.RuneCountInString(q.text) > maxSearch || strings.ContainsFunc(q.text, unicode.IsControl) {
		return refuse(fmt.Sprintf("want a text of one line with at most %d characters", maxSearch))
	}
	return q, nil
}

// kind says how the names of a resource and of its pods are made (charts/app and the controllers).
type kind struct {
	name string // what follows the instance in the name of the resource
	pods string // what follows the name of the resource in the names of its pods
	// Its pods may answer requests.
	serves bool
	// Another app of the team can have a resource whose name fits too: shop-api-migrate, of shop or of shop-api.
	loose bool
}

const (
	// Kubernetes makes these of letters and digits that form no word, which keeps the pods of a hook apart from those of
	// a Rollout: orders-migrate-x7k2p, orders-6677b677c5-x7k2p.
	hash   = "-[2456789bcdfghjklmnpqrstvwxz]+"
	random = "-[2456789bcdfghjklmnpqrstvwxz]{5}"
	suffix = "-[0-9a-z-]*[0-9a-z]"
)

var kinds = map[string]kind{
	"Rollout":     {name: "", pods: hash + random, serves: true},
	"Deployment":  {name: "", pods: hash + random, serves: true},
	"ReplicaSet":  {name: hash, pods: random, serves: true},
	"StatefulSet": {name: "", pods: "-[0-9]+", serves: true},
	"CronJob":     {name: "", pods: "-[0-9]+" + random},
	"Job":         {name: suffix, pods: random, loose: true},
	"Pod":         {name: suffix, pods: "", serves: true, loose: true},
	// CloudNativePG's
	"Cluster": {name: "-db", pods: "-[0-9]+"},
}

// scope is the part of a workload that somebody looks at. Its patterns match whole names.
type scope struct {
	workload
	pods   string // of the charts
	logs   string // the pods whose lines are read
	costs  string // the pods that are paid for
	events string // <kind>/<name> of the objects
	serves bool
	// The pods of a database have no label of the app, those of everything else do.
	unlabelled bool
}

func (w workload) whole() scope {
	return scope{workload: w, pods: w.pods(), logs: w.instance + "-.+", costs: w.pods() + "|" + w.instance + "-db-[0-9]+", events: ".+/" + w.instance + "(-.+)?", serves: true}
}

var unknownResource = problem{http.StatusNotFound, "no-resource", "No pod of this resource is known for this Application in this time."}

// resource narrows a workload to one of its resources. The name comes from the browser: it has to be one that a
// resource of this Application can have.
func (w workload) resource(kindName, name string) (scope, error) {
	k, found := kinds[kindName]
	if !found {
		return scope{}, errors.Join(unknownResource, fmt.Errorf("kind %q", kindName))
	}
	if !regexp.MustCompile("^" + w.instance + k.name + "$").MatchString(name) {
		return scope{}, errors.Join(unknownResource, fmt.Errorf("no %s of %s has the name %q", kindName, w.instance, name))
	}
	pods := name + k.pods
	return scope{workload: w, pods: pods, logs: pods, costs: pods, events: kindName + "/" + name + "|Pod/" + pods, serves: k.serves,
		unlabelled: strings.HasPrefix(name, w.instance+"-db")}, nil
}

// look finds the scope of a question. A resource is held against what the cluster said about its pods as well: that they
// have the label of this app, which only the platform sets.
func (s stores) look(ctx context.Context, w workload, q question, at time.Time) (scope, error) {
	if q.kind == "" {
		return w.whole(), nil
	}
	narrowed, err := w.resource(q.kind, q.name)
	if err != nil {
		return scope{}, err
	}
	answer, err := s.metrics(ctx, w.team, w.labels(), "/api/v1/query", url.Values{
		"time": {strconv.FormatInt(at.Unix(), 10)},
		"query": {fmt.Sprintf(`count by (label_platform_bnidp_io_app) (last_over_time(kube_pod_labels{namespace=%q,pod=~%q}[%s]))`,
			w.namespace, narrowed.pods, seconds(q.period.length))},
	})
	if err != nil {
		return scope{}, metricsUnavailable(err)
	}
	for _, found := range answer.Data.Result {
		app := found.Metric["label_platform_bnidp_io_app"]
		if app != w.app && (app != "" || !narrowed.unlabelled) {
			return scope{}, errors.Join(unknownResource, fmt.Errorf("%s %q has pods of app %q, not of %q", q.kind, q.name, app, w.app))
		}
	}
	if len(answer.Data.Result) == 0 && kinds[q.kind].loose {
		return scope{}, errors.Join(unknownResource, fmt.Errorf("%s %q has no pod in %s", q.kind, q.name, w.namespace))
	}
	return narrowed, nil
}

// contains is a filter of LogsQL: the text is somewhere in a line or its fields, in capitals or not. It is a quoted
// pattern in which every character stands for itself, so nothing in it is an operator, a pipe or a field.
func contains(text string) string {
	return fmt.Sprintf(` *:~%q`, "(?i)"+regexp.QuoteMeta(text))
}
