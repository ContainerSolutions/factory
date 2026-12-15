package gateway

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ContainerSolutions/factory/internal/agent/harness"
	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
)

// planHeaders are the two windows of chatgpt.com's rate-limit headers
// (x-codex-<window>-used-percent, -window-minutes and -reset-at; codex-rs/codex-api/src/
// rate_limits.rs). This is the one place that reads them.
var planHeaders = []string{"x-codex-primary-", "x-codex-secondary-"}

// planReadings are the plan readings in a chatgpt.com response's headers: used-percent
// (0–100, more past the limit) as a 0–1 fraction, the window by its minutes (300 five_hour,
// 10080 seven_day; another length is skipped) and the reset time (Unix seconds). A window
// without a used-percent or a reset time is skipped.
func planReadings(h http.Header, log *slog.Logger) []harness.PlanReading {
	var out []harness.PlanReading
	for _, p := range planHeaders {
		used, err := strconv.ParseFloat(strings.TrimSpace(h.Get(p+"used-percent")), 64)
		if err != nil {
			continue
		}
		minutes, err1 := strconv.ParseInt(strings.TrimSpace(h.Get(p+"window-minutes")), 10, 64)
		reset, err2 := strconv.ParseInt(strings.TrimSpace(h.Get(p+"reset-at")), 10, 64)
		w, ok := harness.PlanWindowOf(minutes)
		if err1 != nil || err2 != nil || !ok {
			log.Debug("a plan window the gateway skips", "header", p, "minutes", minutes)
			continue
		}
		out = append(out, harness.PlanReading{Window: w, Utilization: used / 100, ResetsAt: time.Unix(reset, 0).UTC()})
	}
	return out
}

// threadUsagePath is codex's query for a thread's estimated cost (harness/codex usage.go). The
// gateway reads the answer itself: the VM's own estimatedCostUSD isn't trusted.
const threadUsagePath = "/backend-api/wham/usage/thread_usage/query"

// maxThreadUsage bounds the thread usage query and answer the gateway reads; a larger one
// passes through unread.
const maxThreadUsage = 1 << 20

// threadUsageAnswer is the query's answer: its rows' thread ids and estimated cost in
// millionths of a dollar (codex-rs/backend-client/src/client/thread_usage.rs).
type threadUsageAnswer struct {
	Threads []struct {
		ThreadID                string `json:"thread_id"`
		EstimatedUsageUSDMicros *int64 `json:"estimated_usage_usd_micros"`
	} `json:"threads"`
}

// planTransport records the plan readings of each chatgpt.com response, and the estimated cost
// of a thread usage query for exactly one thread.
type planTransport struct {
	next http.RoundTripper
	g    *Gateway
}

// RoundTrip implements http.RoundTripper.
func (t planTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var thread string
	if r.Method == http.MethodPost && r.URL.Path == threadUsagePath {
		var err error
		if r, thread, err = queriedThread(r); err != nil {
			return nil, err
		}
	}
	res, err := t.next.RoundTrip(r)
	if err != nil {
		return res, err
	}
	for _, p := range planReadings(res.Header, t.g.log) {
		t.g.plan.Add(p)
	}
	if thread != "" && res.StatusCode == http.StatusOK {
		t.g.readThreadCost(res, thread)
	}
	return res, nil
}

// queriedThread is the one thread id a thread usage query asks for ("" for none or several),
// with r's body read and put back.
func queriedThread(r *http.Request) (*http.Request, string, error) {
	if r.Body == nil || r.Body == http.NoBody {
		return r, "", nil
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, maxThreadUsage+1))
	if err != nil {
		return nil, "", err
	}
	out := r.Clone(r.Context())
	out.Body = readCloser{io.MultiReader(bytes.NewReader(b), r.Body), r.Body}
	var q struct {
		ThreadIDs []string `json:"thread_ids"`
	}
	if len(b) > maxThreadUsage || json.Unmarshal(b, &q) != nil || len(q.ThreadIDs) != 1 {
		return out, "", nil
	}
	return out, q.ThreadIDs[0], nil
}

// readThreadCost records thread's estimated cost from a thread usage answer, leaving res's body
// as the upstream sent it.
func (g *Gateway) readThreadCost(res *http.Response, thread string) {
	b, err := io.ReadAll(io.LimitReader(res.Body, maxThreadUsage+1))
	res.Body = readCloser{io.MultiReader(bytes.NewReader(b), res.Body), res.Body}
	if err != nil || len(b) > maxThreadUsage {
		return
	}
	var body io.Reader = bytes.NewReader(b)
	if strings.EqualFold(res.Header.Get("Content-Encoding"), "gzip") {
		zr, err := gzip.NewReader(body)
		if err != nil {
			return
		}
		body = io.LimitReader(zr, maxThreadUsage)
	}
	var a threadUsageAnswer
	if err := json.NewDecoder(body).Decode(&a); err != nil {
		g.log.Debug("a thread usage answer the gateway can't read", "err", err)
		return
	}
	for _, row := range a.Threads {
		if row.ThreadID == thread && row.EstimatedUsageUSDMicros != nil && *row.EstimatedUsageUSDMicros >= 0 {
			g.mu.Lock()
			if g.threadCost == nil {
				g.threadCost = map[string]float64{}
			}
			g.threadCost[thread] = float64(*row.EstimatedUsageUSDMicros) / 1e6
			g.mu.Unlock()
			return
		}
	}
}

// PlanUsage is the plan usage chatgpt.com reported to this workspace's requests: each
// window's first and last reading (a window with one reading is left out).
func (g *Gateway) PlanUsage() []v1alpha1.PlanUsage { return g.plan.Usage(g.log) }

// ThreadCostUSD is the estimated cost chatgpt.com answered this workspace's thread usage
// queries with: each thread's latest answer, summed. nil when it answered none.
func (g *Gateway) ThreadCostUSD() *float64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	if len(g.threadCost) == 0 {
		return nil
	}
	var sum float64
	for _, c := range g.threadCost {
		sum += c
	}
	return &sum
}
