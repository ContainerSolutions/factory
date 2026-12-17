package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRulesFixture: an event the dispatcher serves with its work item view becomes a case of
// the catalog, whose expected.json is the catalog's decisions: the same as the reference case
// it was recorded from.
func TestRulesFixture(t *testing.T) {
	ref := filepath.Join("..", "..", "catalog", "testdata", "epic-1-opened-maintainer")
	var ev, wi map[string]any
	for file, v := range map[string]*map[string]any{"event.json": &ev, "workitem.json": &wi} {
		b, err := os.ReadFile(filepath.Join(ref, file))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatal(err)
		}
	}
	ev["data"].(map[string]any)["raw"] = map[string]any{"action": "opened"} // never kept
	body, err := json.Marshal(map[string]any{"event": ev, "workItem": wi})
	if err != nil {
		t.Fatal(err)
	}
	var gotPath string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		if strings.Contains(r.URL.Path, "gh-old") {
			w.Header().Set("Content-Type", "application/problem+json")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"title":"Conflict","status":409,"code":"fixture-not-recorded","detail":"no recorded view"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(body)
	}))
	defer ts.Close()

	cat := t.TempDir()
	if err := os.CopyFS(cat, os.DirFS(filepath.Join("..", "..", "catalog"))); err != nil {
		t.Fatal(err)
	}
	env := func(k string) string { return map[string]string{envCLIToken: testCLIToken}[k] }
	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := runRulesFixture(t.Context(), append(args, "--server", ts.URL, "--catalog", cat), env, &out, &errOut)
		return code, out.String(), errOut.String()
	}

	code, out, errOut := run("--event", "gh-119/0", "--name", "recorded/epic-opened")
	if code != 0 || gotPath != "/api/v1/events/gh-119%2F0/fixture" || !strings.Contains(out, "updated .: created expected.json") {
		t.Fatalf("exit %d, path %s\nstdout:\n%s\nstderr:\n%s", code, gotPath, out, errOut)
	}
	dir := filepath.Join(cat, "testdata", "recorded", "epic-opened")
	for _, f := range []string{"expected.json", "workitem.json", "rendered/0-prompt-plan-epic.md"} {
		got, err := os.ReadFile(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(filepath.Join(ref, f))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s:\n%s\nwant:\n%s", f, got, want)
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "event.json")); err != nil || strings.Contains(string(b), `"raw"`) {
		t.Errorf("event.json keeps the raw payload (%v):\n%s", err, b)
	}

	for _, tc := range []struct {
		args   []string
		code   int
		stderr string
	}{
		{[]string{"--event", "gh-119/0", "--name", "recorded/epic-opened"}, exitUsage, "already exists"},
		{[]string{"--event", "gh-old/0", "--name", "old"}, 1, "409 Conflict: Conflict (fixture-not-recorded)"},
		{[]string{"--event", "gh-119/0", "--name", "../outside"}, exitUsage, "--name must be a relative path"},
		{[]string{"--name", "x"}, exitUsage, "--event is required"},
	} {
		if code, _, errOut := run(tc.args...); code != tc.code || !strings.Contains(errOut, tc.stderr) {
			t.Errorf("%v: exit %d: %s", tc.args, code, errOut)
		}
	}
	// The rules test step fails (the catalog doesn't load): the case and the directories made
	// for it are removed, so a rerun isn't refused.
	if err := os.WriteFile(filepath.Join(cat, "rules", "broken.yaml"), []byte("kind: Rule\nmetadata: { name: [\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := run("--event", "gh-119/0", "--name", "new/deep/case"); code == 0 || !strings.Contains(errOut, "removed ") {
		t.Errorf("a failing rules test: exit %d: %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(cat, "testdata", "new")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("testdata/new is left behind: %v", err)
	}
	// Under a directory that was there: only the case goes, its parent and siblings stay.
	if code, _, errOut := run("--event", "gh-119/0", "--name", "recorded/failed"); code == 0 || !strings.Contains(errOut, "removed ") {
		t.Errorf("a failing rules test: exit %d: %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(cat, "testdata", "recorded", "failed")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("testdata/recorded/failed is left behind: %v", err)
	}
	for _, kept := range []string{"testdata", "testdata/recorded", "testdata/recorded/epic-opened/expected.json", "testdata/epic-1-opened-maintainer/event.json"} {
		if _, err := os.Stat(filepath.Join(cat, filepath.FromSlash(kept))); err != nil {
			t.Errorf("the cleanup removed %s: %v", kept, err)
		}
	}
}
