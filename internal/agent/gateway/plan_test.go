package gateway

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/ContainerSolutions/factory/internal/agent/harness"
	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
)

// recorded is a chatgpt.com response's rate-limit headers (testdata/), as the gateway sees them.
func recorded(t *testing.T) http.Header {
	t.Helper()
	f, err := os.Open("testdata/chatgpt-ratelimit-headers.http")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	res, err := http.ReadResponse(bufio.NewReader(f), nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return res.Header
}

func TestPlanReadings(t *testing.T) {
	five, week := time.Unix(1792416600, 0).UTC(), time.Unix(1792843200, 0).UTC()
	tests := []struct {
		name string
		edit func(http.Header)
		want []harness.PlanReading
	}{
		{"both windows", nil, []harness.PlanReading{
			{Window: v1alpha1.PlanFiveHour, Utilization: 0.125, ResetsAt: five},
			{Window: v1alpha1.PlanSevenDay, Utilization: 0.41, ResetsAt: week},
		}},
		{"over the limit", func(h http.Header) { h.Set("X-Codex-Secondary-Used-Percent", "104") }, []harness.PlanReading{
			{Window: v1alpha1.PlanFiveHour, Utilization: 0.125, ResetsAt: five},
			{Window: v1alpha1.PlanSevenDay, Utilization: 1.04, ResetsAt: week},
		}},
		{"another window length", func(h http.Header) { h.Set("X-Codex-Primary-Window-Minutes", "60") }, []harness.PlanReading{
			{Window: v1alpha1.PlanSevenDay, Utilization: 0.41, ResetsAt: week},
		}},
		{"no reset time", func(h http.Header) { h.Del("X-Codex-Secondary-Reset-At") }, []harness.PlanReading{
			{Window: v1alpha1.PlanFiveHour, Utilization: 0.125, ResetsAt: five},
		}},
		{"no headers", func(h http.Header) {
			for k := range h {
				delete(h, k)
			}
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := recorded(t)
			if tt.edit != nil {
				tt.edit(h)
			}
			if got := planReadings(h, slog.New(slog.DiscardHandler)); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("planReadings = %+v, want %+v", got, tt.want)
			}
		})
	}
}

type headerTrip []http.Header

func (h *headerTrip) RoundTrip(*http.Request) (*http.Response, error) {
	res := &http.Response{StatusCode: http.StatusOK, Header: (*h)[0], Body: http.NoBody}
	*h = (*h)[1:]
	return res, nil
}

// The gateway keeps each window's first and last reading across the workspace's chatgpt.com
// responses.
func TestPlanTransport(t *testing.T) {
	first, last := recorded(t), recorded(t)
	last.Set("X-Codex-Secondary-Used-Percent", "43")
	g := &Gateway{log: slog.New(slog.DiscardHandler)}
	next := headerTrip{first, http.Header{}, last}
	tr := planTransport{next: &next, g: g}
	for range 3 {
		req, _ := http.NewRequest(http.MethodPost, "https://chatgpt.com/backend-api/codex/responses", nil)
		res, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
	}
	want := []v1alpha1.PlanUsage{
		{Window: v1alpha1.PlanFiveHour, First: 0.125, Last: 0.125, ResetsAt: time.Unix(1792416600, 0).UTC()},
		{Window: v1alpha1.PlanSevenDay, First: 0.41, Last: 0.43, ResetsAt: time.Unix(1792843200, 0).UTC()},
	}
	if got := g.PlanUsage(); !reflect.DeepEqual(got, want) {
		t.Errorf("PlanUsage = %+v, want %+v", got, want)
	}
}

// answerTrip answers every request with status and body, gzipped when gz is set, and keeps the
// bodies it was sent.
type answerTrip struct {
	status int
	body   string
	gz     bool
	sent   []string
}

func (a *answerTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	a.sent = append(a.sent, string(b))
	h := http.Header{}
	body := []byte(a.body)
	if a.gz {
		var buf bytes.Buffer
		zw := gzip.NewWriter(&buf)
		_, _ = zw.Write(body)
		_ = zw.Close()
		body = buf.Bytes()
		h.Set("Content-Encoding", "gzip")
	}
	return &http.Response{StatusCode: a.status, Header: h, Body: io.NopCloser(bytes.NewReader(body))}, nil
}

// The gateway reads a thread usage query's answer for exactly one thread itself: each thread's
// latest estimate, summed, with the request and the answer passed on unchanged.
func TestThreadCost(t *testing.T) {
	answer := func(rows ...string) string { return `{"threads":[` + strings.Join(rows, ",") + `]}` }
	row := func(id string, micros int64) string {
		return fmt.Sprintf(`{"thread_id":%q,"estimated_usage_usd_micros":%d}`, id, micros)
	}
	query := func(ids ...string) string {
		b, _ := json.Marshal(map[string][]string{"thread_ids": ids})
		return string(b)
	}
	type call struct {
		path, query string
		next        answerTrip
	}
	tests := []struct {
		name  string
		calls []call
		want  float64 // -1: none
	}{
		{"one thread", []call{{threadUsagePath, query("th_1"), answerTrip{status: 200, body: answer(row("th_1", 1_234_567))}}}, 1.234567},
		{"gzipped", []call{{threadUsagePath, query("th_1"), answerTrip{status: 200, body: answer(row("th_1", 500_000)), gz: true}}}, 0.5},
		{"the latest per thread, summed", []call{
			{threadUsagePath, query("th_1"), answerTrip{status: 200, body: answer(row("th_1", 1_000_000))}},
			{threadUsagePath, query("th_1"), answerTrip{status: 200, body: answer(row("th_1", 2_000_000))}},
			{threadUsagePath, query("th_2"), answerTrip{status: 200, body: answer(row("th_2", 250_000))}},
		}, 2.25},
		{"two threads asked", []call{{threadUsagePath, query("th_1", "th_2"), answerTrip{status: 200, body: answer(row("th_1", 1), row("th_2", 1))}}}, -1},
		{"another thread answered", []call{{threadUsagePath, query("th_1"), answerTrip{status: 200, body: answer(row("th_9", 1_000_000))}}}, -1},
		{"a negative estimate", []call{{threadUsagePath, query("th_1"), answerTrip{status: 200, body: answer(row("th_1", -5))}}}, -1},
		{"an error status", []call{{threadUsagePath, query("th_1"), answerTrip{status: 500, body: answer(row("th_1", 1_000_000))}}}, -1},
		{"another path", []call{{"/backend-api/codex/responses", query("th_1"), answerTrip{status: 200, body: answer(row("th_1", 1_000_000))}}}, -1},
		{"not json", []call{{threadUsagePath, query("th_1"), answerTrip{status: 200, body: "<html>"}}}, -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := &Gateway{log: slog.New(slog.DiscardHandler)}
			for _, c := range tt.calls {
				next := c.next
				req, _ := http.NewRequest(http.MethodPost, "https://chatgpt.com"+c.path, strings.NewReader(c.query))
				res, err := planTransport{next: &next, g: g}.RoundTrip(req)
				if err != nil {
					t.Fatal(err)
				}
				got, _ := io.ReadAll(res.Body)
				_ = res.Body.Close()
				if len(next.sent) != 1 || next.sent[0] != c.query {
					t.Errorf("upstream got %q, want %q", next.sent, c.query)
				}
				if res.Header.Get("Content-Encoding") == "" && string(got) != c.next.body {
					t.Errorf("client got %q, want the upstream's %q", got, c.next.body)
				}
			}
			got := -1.0
			if c := g.ThreadCostUSD(); c != nil {
				got = *c
			}
			if math.Abs(got-tt.want) > 1e-9 {
				t.Fatalf("ThreadCostUSD = %v, want %v (-1: none)", got, tt.want)
			}
		})
	}
}
