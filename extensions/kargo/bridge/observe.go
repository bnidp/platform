package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxLines = 200
	// A line of a log can have 256 KiB. Nobody reads that in a table, and 200 of them would fill the bridge's memory.
	maxText   = 2000
	maxFields = 30
	// What a store may take for a query. The bridge gives up a little later.
	queryTimeout = 10 * time.Second
	// The answer to a fixed query has at most a handful of series with 170 points each.
	maxMetrics = 4 << 20
	// components/vmauth has the same number.
	maxQueriesPerTeam = 4
	// The lines of a chart that can still be told apart.
	maxPods = 10
	// The alerts of a team in the overview.
	maxAlerts = 50
)

// workload is what an Application deploys, as metrics and logs know it.
type workload struct {
	team      string
	env       string
	namespace string
	app       string
	// The name of its objects: the app's own, or <app>-pr-<n> for a preview (charts/app, app.name).
	instance string
}

// The names that the ApplicationSets of charts/team give. Teams cannot write Applications, and Argo CD has checked
// that this one exists, is in the project, and that the caller may see it. No name here has a character that means
// something in a query.
var (
	environment = regexp.MustCompile(`^([a-z][a-z0-9-]*[a-z0-9])-(staging|prod)$`)
	preview     = regexp.MustCompile(`^([a-z][a-z0-9-]*[a-z0-9])-preview-([0-9]+)$`)
)

func workloadOf(c caller) (workload, error) {
	if match := environment.FindStringSubmatch(c.application); match != nil {
		return workload{team: c.project, env: match[2], namespace: c.project + "-" + match[2], app: match[1], instance: match[1]}, nil
	}
	if match := preview.FindStringSubmatch(c.application); match != nil {
		return workload{team: c.project, env: "preview", namespace: c.project + "-preview", app: match[1], instance: match[1] + "-pr-" + match[2]}, nil
	}
	return workload{}, problem{http.StatusNotFound, "no-app", "This Application is no app with metrics and logs."}
}

// pods matches the pods of the workload's Rollout, Deployment, CronJob and hooks, as the dashboard Team does, and
// not those of an app whose name starts the same.
func (w workload) pods() string {
	return w.instance + "-[0-9a-z]+-[0-9a-z]{5}"
}

// period is a time range the UI offers, with the distance between two points.
type period struct {
	length time.Duration
	step   time.Duration
}

var invalidRequest = problem{http.StatusBadRequest, "invalid-request", "The request is not valid."}

var periods = map[string]period{
	"1h":  {time.Hour, 30 * time.Second},
	"6h":  {6 * time.Hour, 3 * time.Minute},
	"24h": {24 * time.Hour, 12 * time.Minute},
	"7d":  {7 * 24 * time.Hour, time.Hour},
}

// panel is one chart. Its query gives every series a label `series`, which is its name in the legend.
type panel struct {
	id    string
	title string
	unit  string
	query string
	// Which pods it is about: only those that may answer requests, or a line for each.
	requests bool
	perPod   bool
}

// panels are all the queries there are. WINDOW, REQUESTS, DRAWN, COST and STEP are filled in below.
var panels = []panel{
	{id: "requests", title: "Requests by status", unit: "per second", requests: true,
		query: `sum by (series) (label_replace(rate(http_requests_total{REQUESTS}[WINDOW]), "series", "${1}xx", "status", "(.).."))`},
	{id: "errors", title: "Share of errors (5xx)", unit: "percent", requests: true,
		query: `label_set(100 * (sum(rate(http_requests_total{REQUESTS,status=~"5.."}[WINDOW])) or vector(0)) / (sum(rate(http_requests_total{REQUESTS}[WINDOW])) > 0), "series", "5xx")`},
	{id: "duration", title: "Duration", unit: "seconds", requests: true,
		query: `label_map(histogram_quantiles("series", 0.5, 0.95, 0.99, sum by (le) (rate(http_request_duration_seconds_bucket{REQUESTS}[WINDOW]))), "series", "0.5", "50 %", "0.95", "95 %", "0.99", "99 %")`},
	{id: "cpu", title: "CPU by pod", unit: "cores", perPod: true,
		query: `union(sum by (series) (label_copy(rate(container_cpu_usage_seconds_total{DRAWN}[WINDOW]), "pod", "series")), label_set(max(sum by (pod) (kube_pod_container_resource_requests{DRAWN,resource="cpu"})), "series", "requested"))`},
	{id: "memory", title: "Memory by pod", unit: "bytes", perPod: true,
		query: `union(sum by (series) (label_copy(container_memory_working_set_bytes{DRAWN}, "pod", "series")), label_set(max(sum by (pod) (kube_pod_container_resource_limits{DRAWN,resource="memory"})), "series", "limit"))`},
	{id: "restarts", title: "Restarts by pod", unit: "count", perPod: true,
		query: `sum by (series) (label_copy(increase(kube_pod_container_status_restarts_total{DRAWN}[STEP]), "pod", "series"))`},
	{id: "received", title: "Network received by pod", unit: "bytes per second", perPod: true,
		query: `sum by (series) (label_copy(rate(container_network_receive_bytes_total{DRAWN}[WINDOW]), "pod", "series"))`},
	{id: "sent", title: "Network sent by pod", unit: "bytes per second", perPod: true,
		query: `sum by (series) (label_copy(rate(container_network_transmit_bytes_total{DRAWN}[WINDOW]), "pod", "series"))`},
	// By pod, because a preview has a cost of its own. A month has 730 hours.
	{id: "cost", title: "Cost, if it went on like this", unit: "EUR per month",
		query: `730 * sum by (series) (label_replace(cost:pod:hourly{COST}, "series", "$1", "resource", "(.+)"))`},
}

func seconds(d time.Duration) string { return strconv.Itoa(int(d.Seconds())) + "s" }

func (p panel) fill(s scope, drawn []string, step time.Duration) string {
	pods := func(pattern string) string { return fmt.Sprintf(`namespace=%q,pod=~%q`, s.namespace, pattern) }
	return strings.NewReplacer(
		// The kubelet's probes are requests as well.
		"REQUESTS", fmt.Sprintf(`job="tenants",app=%q,route!~"|/healthz|/readyz",%s`, s.app, pods(s.pods)),
		"DRAWN", pods(strings.Join(drawn, "|")),
		"COST", pods(s.costs),
		// Containers are measured every 30 s, and a rate needs a few points.
		"WINDOW", seconds(max(step, 2*time.Minute)),
		"STEP", seconds(step),
	).Replace(p.query)
}

type point struct {
	Time  int64   `json:"time"` // Unix seconds
	Value float64 `json:"value"`
}

type series struct {
	Name   string  `json:"name"`
	Points []point `json:"points"`
}

type chart struct {
	ID     string   `json:"id"`
	Title  string   `json:"title"`
	Unit   string   `json:"unit"`
	PerPod bool     `json:"perPod"`
	Series []series `json:"series"`
}

// image is a version of the app that runs, with what Trivy found in it (components/trivy).
type image struct {
	Image   string         `json:"image"`
	Scanned int64          `json:"scanned"` // Unix seconds, 0 when it was not yet
	Found   map[string]int `json:"found"`   // by severity, and with the suffix -fixable what of it has a fix
	Secrets int            `json:"secrets"` // all of them, Listed or not
}

type vulnerability struct {
	Image     string `json:"image"`
	ID        string `json:"id"`
	Severity  string `json:"severity"`
	Package   string `json:"package"`
	Installed string `json:"installed"`
	Fixed     string `json:"fixed"` // empty when there is no fix
	Title     string `json:"title"`
}

// secret is where Trivy found something that looks like a credential. What it found is in no store.
type secret struct {
	Image    string `json:"image"`
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	File     string `json:"file"`
}

type scanned struct {
	Images []image `json:"images"`
	// The most urgent ones first. Trivy's program lists some of an image, and Found counts all.
	Listed  []vulnerability `json:"listed"`
	Secrets []secret        `json:"secrets"`
}

type measured struct {
	Team  string `json:"team"`
	App   string `json:"app"`
	Env   string `json:"env"`
	Start int64  `json:"start"`
	End   int64  `json:"end"`
	Step  int64  `json:"step"`
	// The pods with a line of their own, the same in every chart, and how many there were.
	Pods     []string `json:"pods"`
	PodCount int      `json:"podCount"`
	Charts   []chart  `json:"charts"`
}

// line is one line of a log, or one event. All of it is text that a team's program wrote.
type line struct {
	Time    string            `json:"time"`
	Source  string            `json:"source"` // the pod, or the object of an event
	Level   string            `json:"level"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields"`
}

type lines struct {
	Lines []line `json:"lines"`
	Limit int    `json:"limit"`
}

// stores are VictoriaMetrics and VictoriaLogs. They know no users: what is asked here decides what is seen.
type stores struct {
	metricsURL string
	logsURL    string
	client     *http.Client
	turns      *turns
}

// turns lets each team have a few queries at a time, as vmauth does for Grafana: the stores work on a few, and one team
// must not take all of them.
type turns struct {
	mutex sync.Mutex
	teams map[string]chan struct{}
}

var busy = problem{http.StatusTooManyRequests, "busy", "Your team asks for too much at once. Try again in a moment."}

// take waits for a turn of the team, and returns how to give it back.
func (t *turns) take(ctx context.Context, team string) (func(), error) {
	t.mutex.Lock()
	places, found := t.teams[team]
	if !found {
		places = make(chan struct{}, maxQueriesPerTeam)
		t.teams[team] = places
	}
	t.mutex.Unlock()
	select {
	case places <- struct{}{}:
		return func() { <-places }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for a turn of team %s: %w", team, ctx.Err())
	case <-time.After(queryTimeout):
		return nil, errors.Join(busy, fmt.Errorf("no turn for team %s in %s", team, queryTimeout))
	}
}

func newStores(metricsURL, logsURL string) stores {
	return stores{metricsURL: metricsURL, logsURL: logsURL, turns: &turns{teams: map[string]chan struct{}{}}, client: &http.Client{
		Timeout:       queryTimeout + 2*time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// query asks a store for a team, and hands the answer to read.
func (s stores) query(ctx context.Context, team, base, path string, arguments url.Values, read func(io.Reader) error) error {
	giveBack, err := s.turns.take(ctx, team)
	if err != nil {
		return err
	}
	defer giveBack()
	arguments.Set("timeout", strconv.Itoa(int(queryTimeout.Seconds()))+"s")
	target, err := url.JoinPath(base, path)
	if err != nil {
		return fmt.Errorf("build the URL of %s%s: %w", base, path, err)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target+"?"+arguments.Encode(), nil)
	if err != nil {
		return fmt.Errorf("build the request to %s: %w", target, err)
	}
	response, err := s.client.Do(request)
	if err != nil {
		return fmt.Errorf("query %s: %w", target, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		body, err := io.ReadAll(io.LimitReader(response.Body, 2048))
		return errors.Join(fmt.Errorf("query %s?%s: status %d: %s", target, arguments.Encode(), response.StatusCode, body), err)
	}
	if err := read(response.Body); err != nil {
		return fmt.Errorf("read the answer to %s: %w", arguments.Get("query"), err)
	}
	return nil
}

// metricsAnswer is what VictoriaMetrics says to a query: Values over a time range, Value at one time.
type metricsAnswer struct {
	Data struct {
		Result []struct {
			Metric map[string]string `json:"metric"`
			Values [][2]any          `json:"values"`
			Value  [2]any            `json:"value"`
		} `json:"result"`
	} `json:"data"`
}

// labels are the filters of the workload's team and namespace.
func (w workload) labels() []string { return []string{"team=" + w.team, "namespace=" + w.namespace} }

func (s stores) metrics(ctx context.Context, team string, labels []string, path string, arguments url.Values) (metricsAnswer, error) {
	// The second barrier: the store adds these to every selector, whatever the query says.
	arguments["extra_label"] = labels
	var answer metricsAnswer
	err := s.query(ctx, team, s.metricsURL, path, arguments, func(body io.Reader) error {
		return json.NewDecoder(io.LimitReader(body, maxMetrics)).Decode(&answer)
	})
	return answer, err
}

func (s stores) measure(ctx context.Context, w workload, query string, start, end time.Time, step time.Duration) ([]series, error) {
	answer, err := s.metrics(ctx, w.team, w.labels(), "/api/v1/query_range", url.Values{
		"query": {query},
		"start": {strconv.FormatInt(start.Unix(), 10)},
		"end":   {strconv.FormatInt(end.Unix(), 10)},
		"step":  {strconv.Itoa(int(step.Seconds()))},
	})
	if err != nil {
		return nil, err
	}
	result := make([]series, 0, len(answer.Data.Result))
	for _, found := range answer.Data.Result {
		points, err := pointsOf(found.Values)
		if err != nil {
			return nil, fmt.Errorf("read the answer to %s: %w", query, err)
		}
		result = append(result, series{Name: found.Metric["series"], Points: points})
	}
	slices.SortFunc(result, func(a, b series) int { return cmp.Compare(a.Name, b.Name) })
	return result, nil
}

// pointsOf reads pairs of a time and a number in quotes. What is no number, like the duration of no request, is left out.
func pointsOf(values [][2]any) ([]point, error) {
	points := make([]point, 0, len(values))
	for _, pair := range values {
		at, isNumber := pair[0].(float64)
		text, isText := pair[1].(string)
		if !isNumber || !isText {
			return nil, fmt.Errorf("%v is not a time and a value", pair)
		}
		value, err := strconv.ParseFloat(text, 64)
		if err != nil {
			return nil, fmt.Errorf("value at %v: %w", at, err)
		}
		if !math.IsNaN(value) && !math.IsInf(value, 0) {
			points = append(points, point{Time: int64(at), Value: value})
		}
	}
	return points, nil
}

func (s stores) scanned(ctx context.Context, w workload) (scanned, error) {
	answer, err := s.metrics(ctx, w.team, w.labels(), "/api/v1/query", url.Values{
		"query": {fmt.Sprintf(`{__name__=~"trivy_(image_secrets|image_secret_info|image_vulnerabilities|medium_vulnerability_info|scan_failed|scan_timestamp_seconds|vulnerability_info)",namespace=%q,app=%q}`, w.namespace, w.app)},
	})
	if err != nil {
		return scanned{}, err
	}
	images := map[string]*image{}
	result := scanned{Images: []image{}, Listed: []vulnerability{}, Secrets: []secret{}}
	for _, found := range answer.Data.Result {
		points, err := pointsOf([][2]any{found.Value})
		if err != nil || len(points) != 1 {
			return scanned{}, fmt.Errorf("read what Trivy found, %v: %w", found, err)
		}
		labels, value := found.Metric, points[0].Value
		if images[labels["image"]] == nil {
			images[labels["image"]] = &image{Image: labels["image"], Found: map[string]int{}}
		}
		current := images[labels["image"]]
		switch labels["__name__"] {
		case "trivy_scan_timestamp_seconds":
			current.Scanned = int64(value)
		case "trivy_image_vulnerabilities":
			current.Found[labels["severity"]] += int(value)
			if labels["fixable"] == "true" {
				current.Found[labels["severity"]+"-fixable"] = int(value)
			}
		case "trivy_image_secrets":
			current.Secrets = int(value)
		case "trivy_image_secret_info":
			result.Secrets = append(result.Secrets, secret{Image: labels["image"], Rule: labels["rule"], Severity: labels["severity"], File: labels["file"]})
		case "trivy_vulnerability_info", "trivy_medium_vulnerability_info":
			result.Listed = append(result.Listed, vulnerability{Image: labels["image"], ID: labels["vulnerability"], Severity: labels["severity"],
				Package: labels["package"], Installed: labels["installed"], Fixed: labels["fixed"], Title: labels["title"]})
		}
	}
	for _, name := range slices.Sorted(maps.Keys(images)) {
		result.Images = append(result.Images, *images[name])
	}
	withoutFix := func(v vulnerability) int {
		if v.Fixed == "" {
			return 1
		}
		return 0
	}
	slices.SortFunc(result.Listed, func(a, b vulnerability) int {
		// CRITICAL, HIGH and MEDIUM are in this order in the alphabet too.
		return cmp.Or(cmp.Compare(a.Severity, b.Severity), cmp.Compare(withoutFix(a), withoutFix(b)), cmp.Compare(a.ID, b.ID),
			cmp.Compare(a.Package, b.Package), cmp.Compare(a.Installed, b.Installed), cmp.Compare(a.Image, b.Image))
	})
	slices.SortFunc(result.Secrets, func(a, b secret) int {
		return cmp.Or(cmp.Compare(a.Image, b.Image), cmp.Compare(a.File, b.File), cmp.Compare(a.Rule, b.Rule))
	})
	return result, nil
}

// quota is one resource of the team's quota in an environment.
type quota struct {
	Resource string  `json:"resource"`
	Used     float64 `json:"used"`
	Hard     float64 `json:"hard"`
}

type alert struct {
	Name     string `json:"name"`
	State    string `json:"state"` // firing or pending
	Severity string `json:"severity"`
	Env      string `json:"env"`
	Object   string `json:"object"` // what it is about, when the alert says so
}

type teamOverview struct {
	Team   string  `json:"team"`
	Env    string  `json:"env"`
	Quotas []quota `json:"quotas"`
	Alerts []alert `json:"alerts"`
	// All of them, also those that are left out of Alerts.
	AlertCount int `json:"alertCount"`
}

func (s stores) overview(ctx context.Context, w workload) (teamOverview, error) {
	result := teamOverview{Team: w.team, Env: w.env, Quotas: []quota{}, Alerts: []alert{}}
	found, err := s.metrics(ctx, w.team, w.labels(), "/api/v1/query", url.Values{
		"query": {fmt.Sprintf(`max by (resource, type) (kube_resourcequota{namespace=%q})`, w.namespace)},
	})
	if err != nil {
		return teamOverview{}, err
	}
	quotas := map[string]*quota{}
	for _, one := range found.Data.Result {
		points, err := pointsOf([][2]any{one.Value})
		if err != nil || len(points) != 1 {
			return teamOverview{}, fmt.Errorf("read the quota %v: %w", one, err)
		}
		name := one.Metric["resource"]
		if quotas[name] == nil {
			quotas[name] = &quota{Resource: name}
		}
		if one.Metric["type"] == "hard" {
			quotas[name].Hard = points[0].Value
		} else {
			quotas[name].Used = points[0].Value
		}
	}
	for _, name := range slices.Sorted(maps.Keys(quotas)) {
		result.Quotas = append(result.Quotas, *quotas[name])
	}
	// Of all environments, so by the team only: something that fails in staging is on its way to prod.
	found, err = s.metrics(ctx, w.team, []string{"team=" + w.team}, "/api/v1/query", url.Values{
		"query": {fmt.Sprintf(`ALERTS{team=%q,alertstate=~"firing|pending"}`, w.team)},
	})
	if err != nil {
		return teamOverview{}, err
	}
	for _, one := range found.Data.Result {
		labels := one.Metric
		result.Alerts = append(result.Alerts, alert{Name: labels["alertname"], State: labels["alertstate"], Severity: labels["severity"], Env: labels["env"],
			Object: cmp.Or(labels["pod"], labels["name"], labels["app"], labels["stage"], labels["namespace"])})
	}
	slices.SortFunc(result.Alerts, func(a, b alert) int {
		// firing and critical come first in the alphabet too.
		return cmp.Or(cmp.Compare(a.State, b.State), cmp.Compare(a.Severity, b.Severity), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Env, b.Env), cmp.Compare(a.Object, b.Object))
	})
	result.AlertCount = len(result.Alerts)
	result.Alerts = result.Alerts[:min(len(result.Alerts), maxAlerts)]
	return result, nil
}

// clip ends a text that is too long for a table.
func clip(text string) string {
	if len(text) <= maxText {
		return text
	}
	return strings.ToValidUTF8(text[:maxText], "") + " …"
}

// lineOf keeps what a person reads: not the names of the stream, nor where the line comes from a second time.
func lineOf(record map[string]string) line {
	result := line{
		Time:    record["_time"],
		Source:  cmp.Or(record["object"], record["k8s.pod.name"]),
		Level:   clip(cmp.Or(record["level"], record["type"])),
		Message: clip(record["_msg"]),
		Fields:  map[string]string{},
	}
	names := make([]string, 0, len(record))
	for name := range record {
		if !strings.HasPrefix(name, "_") && !strings.HasPrefix(name, "k8s.") && !slices.Contains([]string{"object", "level", "service.name", "source", "type"}, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for _, name := range names[:min(len(names), maxFields)] {
		result.Fields[clip(name)] = clip(record[name])
	}
	return result
}

func (s stores) read(ctx context.Context, w workload, query string, start, end time.Time) (lines, error) {
	result := lines{Lines: []line{}, Limit: maxLines}
	err := s.query(ctx, w.team, s.logsURL, "/select/logsql/query", url.Values{
		"query": {query},
		"start": {start.UTC().Format(time.RFC3339)},
		"end":   {end.UTC().Format(time.RFC3339)},
		// With a limit the newest lines come, in any order.
		"limit": {strconv.Itoa(maxLines)},
		// The second barrier, as for metrics.
		"extra_stream_filters": {fmt.Sprintf(`{k8s.namespace.name=%q}`, w.namespace)},
	}, func(body io.Reader) error {
		for decoder := json.NewDecoder(body); ; {
			var record map[string]string
			if err := decoder.Decode(&record); errors.Is(err, io.EOF) {
				return nil
			} else if err != nil {
				return err
			}
			result.Lines = append(result.Lines, lineOf(record))
		}
	})
	if err != nil {
		return lines{}, err
	}
	slices.SortStableFunc(result.Lines, func(a, b line) int { return cmp.Compare(b.Time, a.Time) })
	return result, nil
}

// observed is the workload that the caller may look into: metrics and logs are for the team and platform admins, also
// if Argo CD showed the Application to somebody else.
func (h handler) observed(r *http.Request, c caller, p project) (workload, error) {
	w, err := workloadOf(c)
	if err != nil {
		return workload{}, err
	}
	return w, h.authorize(r.Context(), c, p)
}

func metricsUnavailable(err error) error {
	return errors.Join(err, problem{http.StatusBadGateway, "metrics-unavailable", "The metrics are not available. Try again in a moment."})
}

// podsOf are the pods that had a container in this time, those that used the most CPU first.
func (s stores) podsOf(ctx context.Context, looked scope, length time.Duration, at time.Time) ([]string, error) {
	answer, err := s.metrics(ctx, looked.team, looked.labels(), "/api/v1/query", url.Values{
		"time": {strconv.FormatInt(at.Unix(), 10)},
		"query": {fmt.Sprintf(`sort_desc(sum by (pod) (increase(container_cpu_usage_seconds_total{namespace=%q,pod=~%q}[%s])))`,
			looked.namespace, looked.pods, seconds(length))},
	})
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(answer.Data.Result))
	for _, found := range answer.Data.Result {
		names = append(names, found.Metric["pod"])
	}
	return names, nil
}

func (h handler) appMetrics(r *http.Request, c caller, p project) (any, error) {
	ctx := r.Context()
	asked, err := questionFrom(r.URL.RawQuery, "range", "kind", "name")
	if err != nil {
		return nil, err
	}
	w, err := h.observed(r, c, p)
	if err != nil {
		return nil, err
	}
	// On whole steps, so that the same query gives the same points.
	step := asked.period.step
	end := time.Now().Truncate(step)
	start := end.Add(-asked.period.length)
	looked, err := h.stores.look(ctx, w, asked, end)
	if err != nil {
		return nil, err
	}
	pods, err := h.stores.podsOf(ctx, looked, asked.period.length, end)
	if err != nil {
		return nil, metricsUnavailable(err)
	}
	drawn := slices.Sorted(slices.Values(pods[:min(len(pods), maxPods)]))
	result := measured{Team: w.team, App: w.app, Env: w.env, Start: start.Unix(), End: end.Unix(), Step: int64(step.Seconds()),
		Pods: slices.Concat([]string{}, drawn), PodCount: len(pods), Charts: []chart{}}
	for _, panel := range panels {
		if panel.requests && !looked.serves {
			continue
		}
		found := []series{}
		if !panel.perPod || len(drawn) > 0 {
			if found, err = h.stores.measure(ctx, w, panel.fill(looked, drawn, step), start, end, step); err != nil {
				return nil, metricsUnavailable(err)
			}
		}
		result.Charts = append(result.Charts, chart{ID: panel.id, Title: panel.title, Unit: panel.unit, PerPod: panel.perPod, Series: found})
	}
	slog.Info("metrics read", "user", c.user, "project", c.project, "application", c.application, "kind", asked.kind, "name", asked.name)
	return result, nil
}

// aboutNow answers what is about this moment, so there is nothing to choose.
func aboutNow[T any](h handler, r *http.Request, c caller, p project, what string, find func(context.Context, workload) (T, error)) (any, error) {
	if r.URL.RawQuery != "" {
		return nil, errors.Join(invalidRequest, fmt.Errorf("query %q: want none", r.URL.RawQuery))
	}
	w, err := h.observed(r, c, p)
	if err != nil {
		return nil, err
	}
	found, err := find(r.Context(), w)
	if err != nil {
		return nil, metricsUnavailable(err)
	}
	slog.Info(what+" read", "user", c.user, "project", c.project, "application", c.application)
	return found, nil
}

func (h handler) appVulnerabilities(r *http.Request, c caller, p project) (any, error) {
	return aboutNow(h, r, c, p, "vulnerabilities", h.stores.scanned)
}

// appOverview is about the whole team, which every member may see in Grafana too.
func (h handler) appOverview(r *http.Request, c caller, p project) (any, error) {
	return aboutNow(h, r, c, p, "overview", h.stores.overview)
}

// loud are the levels of logs that somebody can ask for. Every program has its own words.
var loud = map[string]string{
	"warning": `(?i)^(warn|warning|err|error|crit|critical|fatal|panic|alert|emerg|emergency)$`,
	"error":   `(?i)^(err|error|crit|critical|fatal|panic|alert|emerg|emergency)$`,
}

func (h handler) appLogs(r *http.Request, c caller, p project) (any, error) {
	return h.lines(r, c, p, loud, func(looked scope, level string) string {
		// The name that the collector gives it, as in a trace.
		service := looked.app + "-" + looked.env
		app := fmt.Sprintf("service.name:=%q", service)
		if looked.unlabelled {
			app = fmt.Sprintf(`service.name:in(%q,"")`, service)
		}
		query := fmt.Sprintf(`{k8s.namespace.name=%q} %s k8s.pod.name:~%q`, looked.namespace, app, "^("+looked.logs+")$")
		if level != "" {
			query += fmt.Sprintf(` level:~%q`, level)
		}
		return query
	})
}

// appEvents finds events by the name of their object. Those of an app of the same team whose name continues with a
// hyphen are among them: an event has no label that says more.
func (h handler) appEvents(r *http.Request, c caller, p project) (any, error) {
	// Kubernetes knows no other type but Normal.
	return h.lines(r, c, p, map[string]string{"warning": "Warning"}, func(looked scope, level string) string {
		query := fmt.Sprintf(`{source="events",k8s.namespace.name=%q} object:~%q`, looked.namespace, "^("+looked.events+")$")
		if level != "" {
			query += fmt.Sprintf(` type:=%q`, level)
		}
		return query
	})
}

func (h handler) lines(r *http.Request, c caller, p project, levels map[string]string, query func(scope, string) string) (any, error) {
	asked, err := questionFrom(r.URL.RawQuery, "range", "kind", "name", "text", "level")
	if err != nil {
		return nil, err
	}
	level, found := levels[asked.level]
	if asked.level != "" && !found {
		return nil, errors.Join(invalidRequest, fmt.Errorf("level %q: want one of %v", asked.level, slices.Sorted(maps.Keys(levels))))
	}
	w, err := h.observed(r, c, p)
	if err != nil {
		return nil, err
	}
	end := time.Now()
	looked, err := h.stores.look(r.Context(), w, asked, end)
	if err != nil {
		return nil, err
	}
	filter := query(looked, level)
	if asked.text != "" {
		filter += contains(asked.text)
	}
	read, err := h.stores.read(r.Context(), w, filter, end.Add(-asked.period.length), end)
	if err != nil {
		return nil, errors.Join(err, problem{http.StatusBadGateway, "logs-unavailable", "The logs are not available. Try again in a moment, or ask for less time."})
	}
	slog.Info("logs read", "user", c.user, "project", c.project, "application", c.application, "path", r.URL.Path, "kind", asked.kind, "name", asked.name)
	return read, nil
}
