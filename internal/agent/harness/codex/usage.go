package codex

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/ContainerSolutions/factory/internal/agent/harness"
)

// DefaultChatGPTBase is chatgpt.com's backend API, which the workspace gateway proxies with
// the owner's login.
const DefaultChatGPTBase = "https://chatgpt.com/backend-api"

// threadUsagePath is ChatGPT's estimated usage of a batch of codex threads
// (codex-rs/backend-client/src/client/thread_usage.rs). UNVERIFIED and internal: any failure
// or unexpected answer counts nothing.
const threadUsagePath = "/wham/usage/thread_usage/query"

// codexVersion is the codex release provision/base.sh pins (CODEX_VERSION without "rust-v");
// TestCodexVersionMatchesBase keeps them together.
const codexVersion = "0.177.4"

// threadUsageUserAgent is the User-Agent of codex's own thread usage query: its backend client
// (codex-rs/backend-client/src/client.rs, from_auth: get_codex_user_agent, whose form is
// <originator>/<version> (…), originator codex_exec for `codex exec`) sends it with the bearer
// and ChatGPT-Account-Id (both the gateway's), and no originator header. Go's default
// User-Agent was the one difference from codex's request, and chatgpt.com refused every query
// (403). UNVERIFIED: no run has sent it yet.
const threadUsageUserAgent = "codex_exec/" + codexVersion

// Bounds on the thread usage query.
const (
	threadUsageTimeout = 15 * time.Second
	maxThreadUsage     = 1 << 20
)

// threadUsageResponse is the query's answer: its rows' thread ids and estimated cost in
// millionths of a dollar.
type threadUsageResponse struct {
	Threads []struct {
		ThreadID                string `json:"thread_id"`
		EstimatedUsageUSDMicros *int64 `json:"estimated_usage_usd_micros"`
	} `json:"threads"`
}

// threadUsage asks ChatGPT what thread has cost so far, in USD, through the gateway the
// workspace's environment points at (HTTPS_PROXY, SSL_CERT_FILE); the gateway adds the login
// to the placeholder bearer. false: no estimate (an error, a refusal, or no row for thread).
func (a *Adapter) threadUsage(ctx context.Context, env []string, thread string) (float64, error) {
	client, err := envClient(env)
	if err != nil {
		return 0, err
	}
	body, err := json.Marshal(map[string][]string{"thread_ids": {thread}})
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, threadUsageTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(a.o.ChatGPTBase, "/")+threadUsagePath, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+harness.Placeholder)
	req.Header.Set("User-Agent", threadUsageUserAgent)
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxThreadUsage))
	if err != nil {
		return 0, err
	}
	if res.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("thread usage: HTTP %d", res.StatusCode)
	}
	var tu threadUsageResponse
	if err := json.Unmarshal(b, &tu); err != nil {
		return 0, fmt.Errorf("thread usage: %w", err)
	}
	for _, row := range tu.Threads {
		if row.ThreadID == thread && row.EstimatedUsageUSDMicros != nil && *row.EstimatedUsageUSDMicros >= 0 {
			return float64(*row.EstimatedUsageUSDMicros) / 1e6, nil
		}
	}
	return 0, errors.New("thread usage: no estimate for the thread")
}

// envClient is an HTTP client through env's HTTPS_PROXY (none without one), trusting the
// system roots and SSL_CERT_FILE's certificates (the gateway's CA in a workspace).
func envClient(env []string) (*http.Client, error) {
	get := func(k string) string {
		for _, kv := range env {
			if v, ok := strings.CutPrefix(kv, k+"="); ok {
				return v
			}
		}
		return ""
	}
	tr := &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}}
	if p := get("HTTPS_PROXY"); p != "" {
		u, err := url.Parse(p)
		if err != nil {
			return nil, fmt.Errorf("HTTPS_PROXY: %w", err)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	if f := get("SSL_CERT_FILE"); f != "" {
		pem, err := os.ReadFile(f) //nolint:gosec // the workspace's own CA bundle
		if err != nil {
			return nil, fmt.Errorf("SSL_CERT_FILE: %w", err)
		}
		roots, err := x509.SystemCertPool()
		if err != nil {
			roots = x509.NewCertPool()
		}
		roots.AppendCertsFromPEM(pem)
		tr.TLSClientConfig.RootCAs = roots
	}
	return &http.Client{Transport: tr}, nil
}

// reportThreadUsage sends a ChatGPT run's estimated cost (Usage.EstimatedCostUSD) once the
// thread has run. An API-key run, a run without a thread or a failed query count nothing (the
// failure is logged at debug).
func (a *Adapter) reportThreadUsage(ctx context.Context, ws harness.Workspace, auth, thread string, sink harness.EventSink) {
	if auth == AuthAPIKey || thread == "" || a.o.ChatGPTBase == "" {
		return
	}
	usd, err := a.threadUsage(context.WithoutCancel(ctx), ws.Env, thread)
	if err != nil {
		a.o.Logger.Debug("no estimated cost for the codex thread", "err", err)
		return
	}
	sink.Usage(harness.UsageDelta{EstimatedCostUSD: &usd})
}
