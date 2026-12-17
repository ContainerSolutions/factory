package config

import (
	"encoding/pem"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const validYAML = `# the LLD's example
dispatcher: https://factory.example.dev
pool: local
enrollmentTokenFile: ~/.config/factory-agent/enrollment-token
labels: [fast-disk, arm64]
harnesses:
  codex:
    models: [gpt-5-codex]
    efforts: [low, medium, high]
    default: gpt-5-codex
  claude-code:
    models: [claude-sonnet-5-5, claude-opus-5-5]
    efforts: [low, medium, high, max]
    default: claude-sonnet-5-5
workRoot: ~/.factory-agent/work
lending:
  unlimited: true
`

func opts() Options {
	return Options{
		Home:     func() (string, error) { return "/home/owner", nil },
		Hostname: func() (string, error) { return "Gus-MBP.local", nil },
	}
}

func TestParseValid(t *testing.T) {
	c, err := Parse([]byte(validYAML), opts())
	if err != nil {
		t.Fatal(err)
	}
	if c.Dispatcher != "https://factory.example.dev" || c.Pool != "local" || c.Host != "gus-mbp" ||
		c.EnrollmentTokenFile != "/home/owner/.config/factory-agent/enrollment-token" ||
		c.WorkRoot != "/home/owner/.factory-agent/work" || !c.Lending.Unlimited || c.MaxConcurrent() != 1 {
		t.Errorf("config %+v", c)
	}
	if h := c.Harnesses[HarnessCodex]; h.Default != "gpt-5-codex" {
		t.Errorf("codex %+v", h)
	}
	if h := c.Harnesses[HarnessClaudeCode]; len(h.Efforts) != 4 {
		t.Errorf("claude-code %+v", h)
	}
}

// harnessOrder orders the offers; the harnesses it leaves out follow by name. A quota parses
// on any harness.
func TestHarnessOrderAndQuota(t *testing.T) {
	tests := []struct {
		name  string
		extra string
		want  []string
	}{
		{"no order: by name", "", []string{"claude-code", "codex"}},
		{"the order", "harnessOrder: [codex, claude-code]\n", []string{"codex", "claude-code"}},
		{"a partial order", "harnessOrder: [codex]\n", []string{"codex", "claude-code"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := Parse([]byte(validYAML+tt.extra), opts())
			if err != nil {
				t.Fatal(err)
			}
			if got := c.HarnessNames(); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("HarnessNames() = %v, want %v", got, tt.want)
			}
		})
	}
	y := strings.Replace(validYAML, "    default: claude-sonnet-5-5\n",
		"    default: claude-sonnet-5-5\n    quota: {maxRunsPerDay: 10, maxTokensPerDay: 10000000, maxUSDPerDay: 10, maxWeeklyPlanShare: 0.1, maxConcurrent: 2}\n", 1)
	c, err := Parse([]byte(y), opts())
	if err != nil {
		t.Fatal(err)
	}
	if q := c.Harnesses[HarnessClaudeCode].Quota; q == nil || q.MaxRunsPerDay != 10 || q.MaxTokensPerDay != 10_000_000 || q.MaxUSDPerDay != 10 || q.MaxWeeklyPlanShare != 0.1 || q.MaxConcurrent != 2 {
		t.Errorf("claude-code quota = %+v", q)
	}
}

func TestParseDefaults(t *testing.T) {
	c, err := Parse([]byte(`
dispatcher: http://127.0.0.1:8081/
pool: local
enrollmentTokenFile: /etc/factory/enrollment
host: e2e
harnesses: {codex: {models: [gpt-5-codex]}}
lending: {queues: [poc], maxConcurrent: 2}
`), opts())
	if err != nil {
		t.Fatal(err)
	}
	if c.Dispatcher != "http://127.0.0.1:8081" || c.Host != "e2e" || c.WorkRoot != "/home/owner/.factory-agent/work" || c.MaxConcurrent() != 2 {
		t.Errorf("config %+v", c)
	}
	// No poll block: the long poll (wait 30s, poll again at once after a 204).
	if c.Poll != (Poll{Wait: "30s", Interval: "0s"}) || c.Poll.WaitDuration() != 30*time.Second || c.Poll.IntervalDuration() != 0 {
		t.Errorf("poll %+v, want the long poll's defaults", c.Poll)
	}
}

// The poll block (P3 §Agents poll briefly): each key defaults on its own, and a zero wait
// stays zero.
func TestParsePoll(t *testing.T) {
	tests := []struct {
		name           string
		block          string
		wait, interval time.Duration
	}{
		{"absent: the long poll", "", 30 * time.Second, 0},
		{"empty block", "poll: {}\n", 30 * time.Second, 0},
		{"a brief poll", "poll: {wait: 0s, interval: 30s}\n", 0, 30 * time.Second},
		{"only an interval: the long poll's wait", "poll: {interval: 5s}\n", 30 * time.Second, 5 * time.Second},
		{"only a wait", "poll: {wait: 10s}\n", 10 * time.Second, 0},
		{"the dispatcher's longest wait", "poll: {wait: 60s}\n", 60 * time.Second, 0},
		{"a wait in minutes", "poll: {wait: 1m}\n", time.Minute, 0},
		{"the shortest interval for a zero wait", "poll:\n  wait: 0s\n  interval: 1s\n", 0, time.Second},
		{"a sub-second interval with a long poll", "poll: {wait: 5s, interval: 500ms}\n", 5 * time.Second, 500 * time.Millisecond},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := Parse([]byte(validYAML+tt.block), opts())
			if err != nil {
				t.Fatal(err)
			}
			if c.Poll.WaitDuration() != tt.wait || c.Poll.IntervalDuration() != tt.interval {
				t.Errorf("poll %+v: wait %s interval %s, want %s and %s", c.Poll, c.Poll.WaitDuration(), c.Poll.IntervalDuration(), tt.wait, tt.interval)
			}
		})
	}
}

// An opencode block: the endpoint's limits default, and its CA file is read.
func TestParseOpenCode(t *testing.T) {
	srv := httptest.NewTLSServer(nil)
	srv.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Parse([]byte(strings.Replace(validYAML, "workRoot:", "  opencode:\n    models: [qwen3-coder-next]\n    endpoint: {url: https://spark.example.ts.net:8000, caFile: "+ca+"}\nworkRoot:", 1)), opts())
	if err != nil {
		t.Fatal(err)
	}
	e := c.Harnesses[HarnessOpenCode].Endpoint
	if e == nil || *e != (Endpoint{URL: "https://spark.example.ts.net:8000", CAFile: ca, ContextWindow: DefaultContextWindow, MaxOutput: DefaultMaxOutput}) {
		t.Fatalf("endpoint %+v", e)
	}
	if pool, err := e.RootCAs(); err != nil || pool == nil {
		t.Errorf("RootCAs = %v, %v", pool, err)
	}
}

func TestParseInvalid(t *testing.T) {
	base := func(repl ...string) string {
		return strings.NewReplacer(repl...).Replace(validYAML)
	}
	oc := func(endpoint string) string {
		return base("workRoot:", "  opencode:\n    models: [q]\n    endpoint: {"+endpoint+"}\nworkRoot:")
	}
	tests := []struct {
		name string
		yaml string
		want []string
	}{
		{"unknown key", validYAML + "extra: 1\n", []string{`unknown field "extra"`}},
		{"unknown nested key", base("    default: gpt-5-codex\n", "    default: gpt-5-codex\n    sandbox: off\n"), []string{`unknown field "sandbox"`}},
		{"duplicate key", validYAML + "pool: other\n", []string{`key "pool" already defined`}},
		{"non-string key", validYAML + "1: x\n", []string{"is not a string"}},
		{"merge key", "a: &a {pool: x}\n<<: *a\n", []string{"merge keys"}},
		{"two documents", validYAML + "---\npool: x\n", []string{"exactly one YAML document"}},
		{"empty", "", []string{"empty config"}},
		{"not a mapping", "- a\n", []string{"must be a mapping"}},
		{"yaml 1.2 strings", base("lending:\n  unlimited: true\n", "lending:\n  unlimited: yes\n"), []string{"cannot unmarshal string"}},
		{"missing everything", "lending: {unlimited: true}\nharnesses: {}\n", []string{"dispatcher: required", "pool: required", "harnesses: at least one"}},
		{"relative enrollment token", base("~/.config/factory-agent/enrollment-token", "enrollment-token"), []string{"enrollmentTokenFile: \"enrollment-token\" must be absolute"}},
		// Removed with the device flow (P1 phase 6): an old config is refused, naming the key.
		{"a join token file", validYAML + "joinTokenFile: ~/.config/factory-agent/join-token\n", []string{`unknown field "joinTokenFile"`}},
		{"a github url", validYAML + "githubURL: https://github.com\n", []string{`unknown field "githubURL"`}},
		{"http on a public host", base("https://factory.example.dev", "http://factory.example.dev"), []string{"plain http is only allowed on a loopback host"}},
		{"dispatcher with credentials", base("https://factory.example.dev", "https://u:p@factory.example.dev"), []string{"must not carry credentials"}},
		{"dispatcher with query", base("https://factory.example.dev", "https://factory.example.dev/?x=1"), []string{"must not carry credentials, a query"}},
		{"relative dispatcher", base("https://factory.example.dev", "factory.example.dev"), []string{"absolute http(s) URL"}},
		{"bad host", base("lending:", "host: Gus_MBP\nlending:"), []string{"host: \"Gus_MBP\" must match"}},
		{"bad label", base("[fast-disk, arm64]", "[Fast_Disk]"), []string{"labels[0]"}},
		{"duplicate label", base("[fast-disk, arm64]", "[arm64, arm64]"), []string{"labels[1]: \"arm64\" is listed twice"}},
		{"unknown harness", base("  claude-code:", "  aider:\n    models: [x]\n  claude-code:"), []string{"harnesses.aider.unknown harness"}},
		{"no models", base("    models: [gpt-5-codex]\n", "    models: []\n"), []string{"harnesses.codex.models: at least one model", "default: \"gpt-5-codex\" is not one of models"}},
		{"duplicate model", base("[gpt-5-codex]", "[gpt-5-codex, gpt-5-codex]"), []string{"models[1]"}},
		{"bad effort", base("[low, medium, high]", "[low, extreme]"), []string{"harnesses.codex.efforts[1]: \"extreme\""}},
		{"default not a model", base("    default: claude-sonnet-5-5", "    default: claude-haiku"), []string{"default: \"claude-haiku\" is not one of models"}},
		{"opencode without an endpoint", base("workRoot:", "  opencode: {models: [q]}\nworkRoot:"), []string{"harnesses.opencode.endpoint: required"}},
		{"harness order: not configured", validYAML + "harnessOrder: [opencode, codex]\n", []string{`harnessOrder[0]: "opencode" is not a configured harness`}},
		{"harness order: twice", validYAML + "harnessOrder: [codex, claude-code, codex]\n", []string{`harnessOrder[2]: "codex" is not a configured harness, or is listed twice`}},
		{"quota: negative", base("    default: gpt-5-codex\n", "    default: gpt-5-codex\n    quota: {maxRunsPerDay: -1}\n"), []string{"harnesses.codex.quota: a cap must not be negative"}},
		{"quota: negative maxConcurrent", base("    default: gpt-5-codex\n", "    default: gpt-5-codex\n    quota: {maxConcurrent: -1}\n"), []string{"harnesses.codex.quota: a cap must not be negative"}},
		{"quota: share over 1", base("    default: claude-sonnet-5-5", "    default: claude-sonnet-5-5\n    quota: {maxWeeklyPlanShare: 10}"), []string{"harnesses.claude-code.quota.maxWeeklyPlanShare: 10 is a share of the week"}},
		{"an endpoint on codex", base("    default: gpt-5-codex\n", "    default: gpt-5-codex\n    endpoint: {url: http://s.example:8000}\n"), []string{"harnesses.codex.endpoint: only opencode"}},
		{"an endpoint ending in /v1", oc("url: http://spark.example.ts.net:8000/v1/"), []string{"harnesses.opencode.endpoint.url: drop the /v1"}},
		{"a relative endpoint", oc("url: spark.example.ts.net"), []string{"endpoint.url: must be an absolute http(s) URL"}},
		{"an endpoint with user info", oc("url: 'http://u:p@spark:8000'"), []string{"endpoint.url: must not carry user info"}},
		{"a missing CA file", oc("url: https://spark:8000, caFile: /nonexistent/ca.pem"), []string{"endpoint.caFile: not a readable file"}},
		{"a negative context window", oc("url: http://spark:8000, contextWindow: -1"), []string{"endpoint: contextWindow and maxOutput must not be negative"}},
		{"lends nothing", base("  unlimited: true\n", "  maxConcurrent: 1\n"), []string{"lending: set unlimited: true or list the queues"}},
		{"unlimited with lists", base("  unlimited: true\n", "  unlimited: true\n  queues: [poc]\n  hours: 09:00-17:00\n"), []string{"lending: unlimited lends everything; drop queues, hours"}},
		{"negative concurrency", base("  unlimited: true\n", "  unlimited: true\n  maxConcurrent: -1\n"), []string{"lending.maxConcurrent: must not be negative"}},
		{"unknown lending harness", base("  unlimited: true\n", "  queues: [poc]\n  harnesses: [aider]\n"), []string{"lending.harnesses[0]: \"aider\""}},
		{"poll wait over 60s", validYAML + "poll: {wait: 61s}\n", []string{`poll.wait: "61s" must be whole seconds from 0s to 60s`}},
		{"poll wait negative", validYAML + "poll: {wait: -1s}\n", []string{`poll.wait: "-1s" must be whole seconds`}},
		{"poll wait in milliseconds", validYAML + "poll: {wait: 500ms, interval: 1s}\n", []string{`poll.wait: "500ms" must be whole seconds`}},
		{"poll wait not whole seconds", validYAML + "poll: {wait: 1.5s}\n", []string{`poll.wait: "1.5s" must be whole seconds`}},
		{"poll wait not a duration", validYAML + "poll: {wait: soon}\n", []string{`poll.wait: "soon" is not a duration with a unit`}},
		{"poll wait a number", validYAML + "poll: {wait: 30}\n", []string{"cannot unmarshal number"}},
		{"poll wait without a unit", validYAML + "poll: {wait: \"0\", interval: 30s}\n", []string{`poll.wait: "0" is not a duration with a unit`}},
		{"poll interval without a unit", validYAML + "poll: {interval: \"0\"}\n", []string{`poll.interval: "0" is not a duration with a unit`}},
		{"poll both without a unit", validYAML + "poll: {wait: \"0\", interval: \"0\"}\n", []string{`poll.wait: "0" is not`, `poll.interval: "0" is not`}},
		{"poll interval negative", validYAML + "poll: {interval: -5s}\n", []string{`poll.interval: "-5s" must not be negative`}},
		{"poll interval not a duration", validYAML + "poll: {interval: often}\n", []string{`poll.interval: "often" is not a duration with a unit`}},
		{"poll zero wait, no interval", validYAML + "poll: {wait: 0s}\n", []string{`poll.interval: "0s" must be at least 1s with a wait of 0s`}},
		{"poll zero wait, a short interval", validYAML + "poll: {wait: 0s, interval: 500ms}\n", []string{`poll.interval: "500ms" must be at least 1s with a wait of 0s`}},
		{"unknown poll key", validYAML + "poll: {wait: 0s, interval: 30s, jitter: 5s}\n", []string{`unknown field "jitter"`}},
		{"unknown lending key", base("  unlimited: true\n", "  unlimited: true\n  forever: true\n"), []string{`unknown field "forever"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.yaml), opts())
			if err == nil {
				t.Fatalf("no error, want %q", tt.want)
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("err = %v\nwant %q", err, w)
				}
			}
		})
	}
}

func TestHostFrom(t *testing.T) {
	for in, want := range map[string]string{
		"Gus-MBP.local": "gus-mbp", "build_box_01": "build-box-01", "-x": "x", "": "agent", "...": "agent", "ünï": "n-",
	} {
		if got := HostFrom(in); got != want || !hostRE.MatchString(got) {
			t.Errorf("HostFrom(%q) = %q, want %q", in, got, want)
		}
	}
}

func writeFile(t *testing.T, dir, name, content string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil { // umask may have narrowed it
		t.Fatal(err)
	}
	return p
}

func TestLoadPermissions(t *testing.T) {
	dir := t.TempDir()
	o := opts()
	var warnings []string
	o.Warn = func(s string) { warnings = append(warnings, s) }

	p := writeFile(t, dir, "ok.yaml", validYAML, 0o600)
	c, err := Load(p, o)
	if err != nil || c.Path != p || len(warnings) != 0 {
		t.Fatalf("Load 0600: %v %v", err, warnings)
	}

	p = writeFile(t, dir, "readable.yaml", validYAML, 0o644)
	if _, err := Load(p, o); err != nil || len(warnings) != 1 || !strings.Contains(warnings[0], "readable by group or others") {
		t.Fatalf("Load 0644: %v %v", err, warnings)
	}

	p = writeFile(t, dir, "writable.yaml", validYAML, 0o666)
	if _, err := Load(p, o); err == nil || !strings.Contains(err.Error(), "writable by group or others") {
		t.Fatalf("Load 0666: %v", err)
	}

	bad := writeFile(t, dir, "bad.yaml", "pool: local\n", 0o600)
	if _, err := Load(bad, o); err == nil || !strings.Contains(err.Error(), bad) {
		t.Fatalf("Load invalid: %v, want the path in the error", err)
	}
	if _, err := Load(filepath.Join(dir, "missing.yaml"), o); err == nil {
		t.Fatal("Load missing: no error")
	}
	if _, err := Load(dir, o); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("Load dir: %v", err)
	}
}

func TestReadSecretFile(t *testing.T) {
	dir := t.TempDir()
	const secret = "join-secret-value"
	tests := []struct {
		name    string
		content string
		mode    os.FileMode
		want    string
		wantErr string
	}{
		{"0600", secret + "\n", 0o600, secret, ""},
		{"0400", secret, 0o400, secret, ""},
		{"group readable", secret, 0o640, "", "accessible to group or others"},
		{"world readable", secret, 0o604, "", "accessible to group or others"},
		{"empty", "  \n", 0o600, "", "is empty"},
		{"two lines", secret + "\nmore", 0o600, "", "single line"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := writeFile(t, dir, strings.ReplaceAll(tt.name, " ", "-"), tt.content, tt.mode)
			got, err := ReadSecretFile(p)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				if strings.Contains(err.Error(), secret) {
					t.Errorf("the error carries the secret: %v", err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("ReadSecretFile = %q, %v", got, err)
			}
		})
	}
	if _, err := ReadSecretFile(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("missing file: no error")
	}
}

func TestExpandPath(t *testing.T) {
	home := func() (string, error) { return "/h", nil }
	for in, want := range map[string]string{"~": "/h", "~/a/b": "/h/a/b", "/abs": "/abs", "rel": "rel", "~other/x": "~other/x"} {
		if got, err := ExpandPath(in, home); err != nil || got != want {
			t.Errorf("ExpandPath(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestWorkspace(t *testing.T) {
	long := strings.Repeat("a", 201)
	many := "[" + strings.TrimSuffix(strings.Repeat("x,", 101), ",") + "]"
	tests := []struct {
		name string
		yaml string
		goos string
		want Workspace // checked when no problems are wanted
		errs []string
	}{
		{"defaults on darwin", "{}", "darwin", Workspace{Driver: DriverTart, Size: WorkspaceSize{CPUs: 6, Memory: "8Gi", Disk: "60Gi"}, GatewayPort: 3128}, nil},
		{"defaults on linux", "{}", "linux", Workspace{Driver: DriverKata, Size: WorkspaceSize{CPUs: 6, Memory: "8Gi", Disk: "60Gi"}, GatewayPort: 3128}, nil},
		{"set", "{driver: kata, size: {cpus: 16, memory: 64Gi, disk: 20Gi}, gatewayPort: 1024, warm: {images: [postgres:17.5], kindImages: [ghcr.io/x/agent:0.7.1]}}", "darwin",
			Workspace{Driver: DriverKata, Size: WorkspaceSize{CPUs: 16, Memory: "64Gi", Disk: "20Gi"}, GatewayPort: 1024, Warm: WarmImages{Images: []string{"postgres:17.5"}, KindImages: []string{"ghcr.io/x/agent:0.7.1"}}}, nil},
		{"bad driver", "{driver: docker}", "darwin", Workspace{}, []string{`workspace.driver: "docker"`}},
		{"cpus", "{size: {cpus: 17}}", "darwin", Workspace{}, []string{"workspace.size.cpus: 17"}},
		{"memory too small", "{size: {memory: 1Gi}}", "darwin", Workspace{}, []string{`workspace.size.memory: "1Gi"`}},
		{"memory not Gi", "{size: {memory: 8G}}", "darwin", Workspace{}, []string{`workspace.size.memory: "8G"`}},
		{"memory leading zero", "{size: {memory: 08Gi}}", "darwin", Workspace{}, []string{`workspace.size.memory: "08Gi"`}},
		{"disk", "{size: {disk: 501Gi}}", "darwin", Workspace{}, []string{`workspace.size.disk: "501Gi"`}},
		{"port", "{gatewayPort: 80}", "darwin", Workspace{}, []string{"workspace.gatewayPort: 80"}},
		{"images", "{warm: {images: ['', 'a b', " + long + "], kindImages: " + many + "}}", "darwin", Workspace{},
			[]string{"workspace.warm.images[0]", "workspace.warm.images[1]", "workspace.warm.images[2]", "workspace.warm.kindImages: 101 images"}},
		{"image flag", "{warm: {kindImages: ['--help']}}", "darwin", Workspace{}, []string{`workspace.warm.kindImages[0]: "--help"`}},
		{"image characters", "{warm: {images: ['postgres;id', 'ghcr.io/x/$(id)', 'x\\u00e9']}}", "darwin", Workspace{},
			[]string{`workspace.warm.images[0]: "postgres;id" must be an image reference`, "workspace.warm.images[1]", "workspace.warm.images[2]"}},
		{"kind digest without a tag", "{warm: {images: ['postgres@sha256:ab'], kindImages: ['ghcr.io/x/agent:0.7.1@sha256:ab', 'localhost:5000/agent@sha256:ab']}}", "darwin", Workspace{},
			[]string{`workspace.warm.kindImages[1]: "localhost:5000/agent@sha256:ab" has a digest but no tag`}},
		{"unknown key", "{size: {gpus: 1}}", "darwin", Workspace{}, []string{`unknown field "gpus"`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := opts()
			o.GOOS = tt.goos
			dir := t.TempDir()
			// host's view: a file with only the workspace block, no worker keys.
			p := writeFile(t, dir, "agent.yaml", "workspace: "+tt.yaml+"\n", 0o600)
			w, err := LoadWorkspace(p, false, o)
			// the worker's view: the same block in a full config.
			_, perr := Parse([]byte(validYAML+"workspace: "+tt.yaml+"\n"), o)
			if tt.errs == nil {
				if err != nil || perr != nil {
					t.Fatalf("LoadWorkspace: %v; Parse: %v", err, perr)
				}
				if !reflect.DeepEqual(w, tt.want) {
					t.Errorf("workspace %+v\nwant %+v", w, tt.want)
				}
				return
			}
			for _, e := range []error{err, perr} {
				for _, want := range tt.errs {
					if e == nil || !strings.Contains(e.Error(), want) {
						t.Errorf("err = %v\nwant %q", e, want)
					}
				}
			}
		})
	}
}

func TestKindImageTag(t *testing.T) {
	for _, tt := range []struct {
		ref, want string
		ok        bool
	}{
		{"kindest/node:v1.33.1", "kindest/node:v1.33.1", true},
		{"postgres", "postgres", true},
		{"ghcr.io/x/agent:0.7.1@sha256:ab", "ghcr.io/x/agent:0.7.1", true},
		{"localhost:5000/agent:1@sha256:ab", "localhost:5000/agent:1", true},
		{"localhost:5000/agent@sha256:ab", "", false},
		{"agent@sha256:ab", "", false},
	} {
		if got, ok := KindImageTag(tt.ref); got != tt.want || ok != tt.ok {
			t.Errorf("KindImageTag(%q) = %q, %v; want %q, %v", tt.ref, got, ok, tt.want, tt.ok)
		}
	}
}

func TestLoadWorkspaceFile(t *testing.T) {
	o := opts()
	o.GOOS = "darwin"
	missing := filepath.Join(t.TempDir(), "agent.yaml")
	if w, err := LoadWorkspace(missing, true, o); err != nil || w.Driver != DriverTart {
		t.Fatalf("missing, missingOK: %+v %v", w, err)
	}
	if _, err := LoadWorkspace(missing, false, o); err == nil {
		t.Fatal("missing: no error")
	}
	p := writeFile(t, t.TempDir(), "agent.yaml", "workspace: {}\n", 0o666)
	if _, err := LoadWorkspace(p, true, o); err == nil || !strings.Contains(err.Error(), "writable by group or others") {
		t.Fatalf("0666: %v", err)
	}
	full := writeFile(t, t.TempDir(), "agent.yaml", validYAML, 0o600)
	if w, err := LoadWorkspace(full, false, o); err != nil || w.GatewayPort != 3128 {
		t.Fatalf("a worker config without workspace: %+v %v", w, err)
	}
}

// GiB parses workspace.size and a task's limits.memory alike: what the contract's
// LimitsMemoryPattern accepts, and 0 for anything else.
func TestGiB(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		v    string
		want int
	}{
		{"1Gi", 1}, {"8Gi", 8}, {"64Gi", 64}, {"999999Gi", 999999},
		{"", 0}, {"0Gi", 0}, {"08Gi", 0}, {"4G", 0}, {"4GiB", 0}, {"4", 0}, {"1000000Gi", 0}, {" 4Gi", 0}, {"-4Gi", 0},
	} {
		if got := GiB(tt.v); got != tt.want {
			t.Errorf("GiB(%q) = %d, want %d", tt.v, got, tt.want)
		}
	}
}
