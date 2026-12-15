package gateway

import (
	"bufio"
	"log/slog"
	"net/http"
	"os"
	"reflect"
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
	tr := planTransport{next: &next, plan: &g.plan, log: g.log}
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
