package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/ContainerSolutions/factory/internal/rules"
)

// factory rules fixture saves a stored event as a rule fixture: the event and its work item
// as the rules read it then (getEventFixture), as <catalog>/testdata/<case>/{event,workitem}.json,
// then runs `rules test --update` on that case alone, so its expected.json is what the current
// catalog decides. It exits 0, 1 when the dispatcher refuses (no such event, no recorded view)
// or the case fails as rules test fails it, and 2 on a usage or I/O error.

func rulesFixtureUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: factory rules fixture --event <id> --name <case> [--server URL] [--catalog catalog]")
}

func runRulesFixture(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("factory rules fixture", flag.ContinueOnError)
	fl.SetOutput(stderr)
	srvURL := fl.String("server", firstNonEmpty(getenv(envServer), defaultServer), "the dispatcher's base URL (env "+envServer+")")
	event := fl.String("event", "", "the stored event's id")
	name := fl.String("name", "", "the case: a directory under <catalog>/testdata, which must not exist yet")
	catalogDir := fl.String("catalog", "catalog", "catalog directory")
	fl.Usage = func() {
		rulesFixtureUsage(stderr)
		fmt.Fprintln(stderr, "\nFetches the event and its work item as the rules read it (with the CLI token from "+envCLIToken+"),")
		fmt.Fprintln(stderr, "writes <catalog>/testdata/<case>/event.json and workitem.json, then writes expected.json with")
		fmt.Fprintln(stderr, "the current catalog's decisions (rules test --update on that case).")
		fl.PrintDefaults()
	}
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitValid
		}
		return exitUsage
	}
	usageErr := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "factory rules fixture: "+format+"\n", a...)
		return exitUsage
	}
	switch {
	case fl.NArg() > 0:
		return usageErr("unexpected arguments %v", fl.Args())
	case *event == "":
		return usageErr("--event is required")
	case *name == "" || !filepath.IsLocal(*name):
		return usageErr("--name must be a relative path under %s/testdata, not %q", *catalogDir, *name)
	}
	dir := filepath.Join(*catalogDir, "testdata", filepath.FromSlash(*name))
	if _, err := os.Stat(dir); err == nil {
		return usageErr("%s already exists", dir)
	} else if !errors.Is(err, os.ErrNotExist) {
		return usageErr("%v", err)
	}
	c := cliClient("factory rules fixture", *srvURL, getenv, stderr)
	if c == nil {
		return exitUsage
	}
	res, err := c.GetEventFixtureWithResponse(ctx, *event)
	if err != nil {
		fmt.Fprintf(stderr, "factory rules fixture: %v\n", err)
		return 1
	}
	if res.JSON200 == nil {
		fmt.Fprintf(stderr, "factory rules fixture: %s\n", describeProblem(res.HTTPResponse, res.Body))
		return 1
	}
	ev := res.JSON200.Event
	ev.Data.Raw = nil // the provider payload: audit only, never read by the rules nor kept in fixtures
	// The view decodes as a fixture's workitem.json does: strictly.
	b, err := json.Marshal(res.JSON200.WorkItem)
	if err != nil {
		return usageErr("work item view: %v", err)
	}
	var wi rules.WorkItemView
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&wi); err != nil {
		return usageErr("work item view: %v", err)
	}
	// A case that fails half-way is removed, the directories it created with it, so a rerun
	// isn't refused with "already exists".
	created := firstMissing(dir)
	fail := func(code int) int {
		if err := os.RemoveAll(created); err != nil {
			fmt.Fprintf(stderr, "factory rules fixture: remove %s: %v\n", created, err)
		} else {
			fmt.Fprintf(stderr, "factory rules fixture: removed %s\n", created)
		}
		return code
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return fail(usageErr("%v", err))
	}
	for file, v := range map[string]any{rules.FixtureEvent: ev, rules.FixtureWorkItem: wi} {
		if err := writeFixtureJSON(filepath.Join(dir, file), v); err != nil {
			return fail(usageErr("%v", err))
		}
	}
	fmt.Fprintf(stdout, "wrote %s and %s in %s\n", rules.FixtureEvent, rules.FixtureWorkItem, dir)
	if code := runRulesTest(ctx, []string{"--catalog", *catalogDir, "--fixtures", dir, "--update"}, stdout, stderr); code != 0 {
		return fail(code)
	}
	return 0
}

// firstMissing is the outermost directory of dir's path that doesn't exist yet: what MkdirAll
// creates for it.
func firstMissing(dir string) string {
	for {
		parent := filepath.Dir(dir)
		if parent == dir {
			return dir
		}
		if _, err := os.Stat(parent); err == nil {
			return dir
		}
		dir = parent
	}
}

// writeFixtureJSON writes v as a fixture file: indented, HTML not escaped, a final newline.
func writeFixtureJSON(file string, v any) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	return os.WriteFile(file, b.Bytes(), 0o644) //nolint:gosec // fixtures are checked-in, world-readable files
}
