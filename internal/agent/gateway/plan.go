package gateway

import (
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

// planTransport records the plan readings of each chatgpt.com response.
type planTransport struct {
	next http.RoundTripper
	plan *harness.PlanTracker
	log  *slog.Logger
}

// RoundTrip implements http.RoundTripper.
func (t planTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	res, err := t.next.RoundTrip(r)
	if err == nil {
		for _, p := range planReadings(res.Header, t.log) {
			t.plan.Add(p)
		}
	}
	return res, err
}

// PlanUsage is the plan usage chatgpt.com reported to this workspace's requests: each
// window's first and last reading (a window with one reading is left out).
func (g *Gateway) PlanUsage() []v1alpha1.PlanUsage { return g.plan.Usage(g.log) }
