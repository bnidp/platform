package main

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"
)

// metrics are few enough to be written by hand. No label has a value from a ticket.
type metrics struct {
	mutex    sync.Mutex
	counters map[string]int
	lastPoll time.Time
	open     int
}

func newMetrics() *metrics { return &metrics{counters: map[string]int{}} }

func (m *metrics) add(series string) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.counters[series]++
}

func (m *metrics) answered(api string, status int) {
	m.add(fmt.Sprintf(`jira_service_http_requests_total{api=%q,status=%q}`, api, strconv.Itoa(status)))
}

func (m *metrics) outcome(action, outcome string) {
	m.add(fmt.Sprintf(`jira_service_requests_total{action=%q,outcome=%q}`, action, outcome))
}

func (m *metrics) failed(what string) {
	m.add(fmt.Sprintf(`jira_service_errors_total{during=%q}`, what))
}

func (m *metrics) polled(at time.Time, open int) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	m.lastPoll, m.open = at, open
}

func (m *metrics) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	m.mutex.Lock()
	defer m.mutex.Unlock()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	for _, series := range slices.Sorted(maps.Keys(m.counters)) {
		fmt.Fprintf(w, "%s %d\n", series, m.counters[series])
	}
	fmt.Fprintf(w, "jira_service_last_poll_timestamp_seconds %d\njira_service_open_tickets %d\n", max(m.lastPoll.Unix(), 0), m.open)
}
