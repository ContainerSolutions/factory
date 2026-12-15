package codex

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/ContainerSolutions/factory/internal/agent/harness"
	"github.com/ContainerSolutions/factory/internal/agent/harness/harnesstest"
)

const usageThread = "0199a213-81c0-7800-8aa1-bbab2a035a53"

// A ChatGPT run's estimated cost is its thread's estimated_usage_usd_micros (the recorded
// thread_usage answer in testdata/); anything else counts nothing.
func TestReportThreadUsage(t *testing.T) {
	recorded, err := os.ReadFile("testdata/thread-usage.json")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		auth   string
		thread string
		status int
		body   string
		want   *float64
	}{
		{"the recorded answer", AuthSubscription, usageThread, http.StatusOK, string(recorded), ptr(1.834)},
		{"another thread's row", AuthSubscription, "t-other", http.StatusOK, string(recorded), nil},
		{"no usd estimate", AuthSubscription, usageThread, http.StatusOK, `{"threads":[{"thread_id":"` + usageThread + `","estimated_usage_credits_micros":1,"estimated_usage_usd_micros":null}]}`, nil},
		{"a refusal", AuthSubscription, usageThread, http.StatusForbidden, `{"detail":"no"}`, nil},
		{"not json", AuthSubscription, usageThread, http.StatusOK, `<html>`, nil},
		{"an api key run", AuthAPIKey, usageThread, http.StatusOK, string(recorded), nil},
		{"no thread", AuthSubscription, "", http.StatusOK, string(recorded), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var asked []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				var req struct {
					ThreadIDs []string `json:"thread_ids"`
				}
				if err := json.Unmarshal(b, &req); err != nil || r.Method != http.MethodPost || r.URL.Path != "/backend-api"+threadUsagePath ||
					r.Header.Get("Authorization") != "Bearer "+harness.Placeholder || r.Header.Get("User-Agent") != "codex_exec/"+codexVersion ||
					r.Header.Get("Content-Type") != "application/json" {
					t.Errorf("request %s %s %q auth %q user agent %q content type %q", r.Method, r.URL.Path, b,
						r.Header.Get("Authorization"), r.Header.Get("User-Agent"), r.Header.Get("Content-Type"))
				}
				asked = append(asked, req.ThreadIDs...)
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}))
			defer srv.Close()
			a := New(Options{ChatGPTBase: srv.URL + "/backend-api"})
			sink := &harnesstest.Recorder{}
			a.reportThreadUsage(context.Background(), harness.Workspace{}, tt.auth, tt.thread, sink)
			var got *float64
			for _, u := range sink.Usages {
				got = u.EstimatedCostUSD
			}
			if (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
				t.Errorf("estimate = %v, want %v", deref(got), deref(tt.want))
			}
			if tt.auth == AuthAPIKey || tt.thread == "" {
				if len(asked) != 0 {
					t.Errorf("asked %v for a run without an estimate", asked)
				}
			} else if strings.Join(asked, ",") != tt.thread {
				t.Errorf("asked %v, want %s", asked, tt.thread)
			}
		})
	}
}

func ptr(f float64) *float64 { return &f }

func deref(f *float64) any {
	if f == nil {
		return nil
	}
	return *f
}

// TestCodexVersionMatchesBase checks codexVersion, which the thread usage query's User-Agent
// carries, is the release provision/base.sh installs.
func TestCodexVersionMatchesBase(t *testing.T) {
	b, err := os.ReadFile("../../host/provision/base.sh")
	if err != nil {
		t.Fatal(err)
	}
	if want := "\nCODEX_VERSION=rust-v" + codexVersion + "\n"; !strings.Contains(string(b), want) {
		t.Errorf("provision/base.sh doesn't pin CODEX_VERSION=rust-v%s", codexVersion)
	}
}
