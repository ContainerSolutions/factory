# LLD — The supervisor: `factory-agent supervise` and the tart driver (AGT)

> Workstream: [AGT](../../definitions.md#agt-agent) · Tasks: P1 phase 5 · Packages: `internal/agent/workspace`, `internal/agent/workspace/tart`, `cmd/factory-agent` (`supervise`, `login`)
> Design: [P1 §1](../../../proposals/P1-agent-workspaces.md#1-factory-agent-supervise-replaces-worker), [§2](../../../proposals/P1-agent-workspaces.md#2-the-workspace-and-factory-agent-run), [§3](../../../proposals/P1-agent-workspaces.md#3-the-gateway-every-credential-outside-the-vm), [§5](../../../proposals/P1-agent-workspaces.md#5-credentials-injected-by-the-gateway-never-in-the-workspace) · Builds on: [workspace-host.md](workspace-host.md) (the warm base, Softnet, pf), [workspace-run.md](workspace-run.md#phase-5s-supervisor) (the bundle, `factory-agent run`, the trust model), [gateway.md](gateway.md) (`Config`, `Serve`, `Close`, `Sink`)

Phase 5 is the PoC's end-to-end run on the owner's Mac: a lease becomes a fresh VM cloned from the warm base, `factory-agent run` in it behind a gateway on the Mac, and the outcome back to the dispatcher. Deferred: sizing from `limits`, rebuilding the warm base and `host init` from `supervise`. Phase 10 removed the host `worker` command: supervise is the agent's only runtime, on [the worker loop](#the-worker-loop-internalagentworker-internalagentconfig-internalagentenroll) below. Phase 9 adds the kata driver (Linux hosts) and, with it, concurrency above 1: [workspace-kata.md](workspace-kata.md#supervise-pr-6); where this LLD says tart below, `--driver kata` does the same with the kata steps and driver unless that section says otherwise.

## Refinements of P1

- **Names are `ws-` and the task id** (`ws-tsk_…`, at most 64 of `[A-Za-z0-9_-]` after `tsk_`; `workspace.Name`). Every driver call refuses any other name and `List` returns only these, so Phase 0's VMs (`ws-1`, `ws-2`, `ws-gw`), the base and the warm base are never cloned into, stopped or deleted, the orphan cleanup included.
- **Cancel signals the remote process by pid.** `tart exec` forwards no signal (Tart 2.41.1's `Exec.swift` handles only SIGWINCH), so `Exec` runs `sh -c 'echo $$ > "$0" && exec "$@"' /tmp/factory-exec-<n>.pid argv…`, and a cancel runs another `tart exec` that sends `kill -s TERM` to the pid in that file (`sudo -n`), then `KILL` after the grace, and then stops the local `tart exec`. The grace defaults to 45 s: `factory-agent run`'s `down` gets at most 30 s after the first SIGTERM.
- **The gateway address comes from inside the VM:** `ip -4 route show default`'s `via` (Phase 0's `owner-checks.sh`), and the VM's own address is the `src` of `ip -4 route get <gateway>`. Both run at `Start`, before the bundle or any task code is in the VM. Each must be a unicast IPv4 address and they must differ; exactly one default route.

## `internal/agent/workspace` (PR 1)

`Driver`: `Create(ctx, name, Spec{CPU, MemoryMiB})` (zero fields default to 6 vCPUs and 8 GiB), `Start(ctx, name) (Network{VM, Gateway netip.Addr}, error)`, `Put(ctx, name, srcDir, dstDir)`, `Exec(ctx, name, argv, stdin, stdout, stderr) error` (a non-zero exit is `*ExitError{Code}`; a cancel returns ctx's error once the process has exited), `Get(ctx, name, srcDir, dstDir, files...)` (only the named files when given; a missing one is skipped), `Stop(ctx, name)` (`--keep-workspace`), `Destroy(ctx, name)` (a missing VM is no error), `List(ctx) ([]string, error)`.

## The tart driver: `internal/agent/workspace/tart` (PR 1)

`tart.New(Config{Bin, WarmBase, Path, Runner, Log, Boot, Poll, Grace, MaxGet})`. `Bin` is `host.Env.TartBin` (the tart `host check` accepts: the state dir's pin, else `PATH`'s); `WarmBase` defaults to `factory-agent-warm`. Every call goes through the injected `Runner` (`Run(ctx, Cmd)`, `Start(Cmd) (host.Process, error)`, with `Cmd{Name, Args, Env, Stdin, Stdout, Stderr}`); `ExecRunner` runs real programs, its `Start` through `host.StartCmd` (own process group; `Stop` is SIGTERM, then SIGKILL after 30 s), its `Run` with `sudocancel.Apply` (a cancelled `tart` gets SIGKILL; the kata driver's `sudo -n kata-helper` calls get SIGTERM, then SIGKILL after 30 s: [workspace-kata.md](workspace-kata.md)). Tests use a fake that records argv; nothing runs the real tart.

| Call | tart |
|---|---|
| `Create` | `tart clone <warm base> <name>`; `tart set <name> --cpu <n> --memory <MiB>` (a failed set deletes the clone) |
| `Start` | `PATH=/usr/local/libexec/factory-agent:$PATH tart run <name> --no-graphics --net-softnet-block=0.0.0.0/0 --net-softnet-allow=@host` in the background, so Tart runs host init's Softnet; poll `tart exec <name> true` every `Poll` until `Boot` (3 min; `tart run` exiting fails it); then the two `ip` reads. Any failure stops `tart run` |
| `Put` | `srcDir` as a tar stream (directories and regular files only, owned by root) into `tart exec -i <name> sudo -n sh -c '<script>' <dst>`: `rm -rf`, `mkdir -p`, `tar -xf - --no-same-owner`, `chown -R root:root`, `chmod -R a+rX,a-w`, so the bundle at `/var/lib/factory/run` is files 0444 and directories and executables 0555 (on the root disk: `/run` is a `noexec` tmpfs, and the skills' scripts execute from the bundle). `dst` must be a clean absolute path other than `/` |
| `Exec` | `tart exec [-i] <name> sh -c '<pid script>' <pid file> argv…`, stdout and stderr kept apart (stdout is `run`'s event stream) |
| `Get` | `tart exec <name> sudo -n tar -czf - -C <src> .`, or with names `… --ignore-failed-read -C <src> <names>` (plain names only; GNU tar makes a missing one a warning), into a temp file next to `dstDir`, capped at 64 MiB, then `host.Extract` into `dstDir` (made 0700; it must not exist): no absolute or `..` entries, no symlink out, no special files, 512 MiB in all. A failure removes `dstDir` |
| `Stop` | `tart stop <name>` ("is not running" is fine), then its `tart run` is reaped |
| `Destroy` | `tart list --format json`; `tart stop` if it isn't stopped; reap `tart run`; `tart delete` |
| `List` | `tart list --format json`: the local VMs with a workspace name, sorted |

Output a VM produces for the driver itself (the `ip` reads, stderr in errors) is capped (4 MiB, 8 KiB). The driver is safe for concurrent use on different workspaces.

## The workspace runner (PR 2)

- **`factory-agent login claude`** reads `claude setup-token`'s output on stdin, as pasted, and stores the one `sk-ant-oat…` token in it (none, or two different ones, is refused, naming neither). `claude setup-token` is interactive and prints prose around the token, so it runs on its own: copy its output, then `pbpaste | factory-agent login claude` on a Mac, or on Linux `factory-agent login claude`, paste, Enter and Ctrl-D (with a terminal on stdin it asks for the paste first; `xclip -o -selection clipboard |` or `wl-paste |` work where installed). The token stays out of argv and the shell history. **`factory-agent login codex [--auth-json <path>]`** (default `~/.codex/auth.json`) imports its tokens and account claims; codex must be logged in on the same machine (install the codex CLI, `codex login` with ChatGPT). Without the file the error names the path and says so, and not to copy another machine's `auth.json`: both machines' gateways would refresh the same login, and each refresh spends the other's refresh token (P1 §5). A host without a codex login runs without codex (supervise drops it with a warning, and exits when no configured harness has a login). **`factory-agent login opencode`** reads the model server's API key (vLLM's `--api-key`) on stdin as `login claude` reads its paste, trimmed, refusing an empty or unprintable one; the gateway sends it to the config's `harnesses.opencode.endpoint` ([gateway.md](gateway.md#the-model-endpoint)). Each goes to `<statedir>/logins/{claude,codex,opencode}.json`, 0600, in a 0700 directory.
- **The gateway CA** is `ca.LoadOrGenerate(<statedir>/gateway-ca)` at first use.
- **`workspace.Runner`** implements `runner.Runner`. Per lease: `PrepareBundle` into `<statedir>/runs/<task>/bundle` (the codex account from the login store) → `Create` (sized by the task: each of its `limits.cpus` and `limits.memory` that is set replaces `RunnerOptions.Spec`'s value, `workspace.size`, up to it, and is taken as given (the contract keeps `memory` at least 2Gi, `workspace.size.memory`'s minimum, so every driver can make it); `workspace.size` is a hard cap, with no budget or overcommit by design: a larger one gets it, with a warning in the agent's log and a progress message naming the requested and the granted size, and a task that needs more runs on an agent whose `workspace.size` is that big; invalid limits, such as a stored task's `memory` below 2Gi from before that minimum, fail the run before a VM exists) + `Start` → `gateway.New` + `Serve` on `<Gateway>:<workspace.gatewayPort>` (default 3128, the port host init's firewall opens; supervise passes it as `RunnerOptions.GatewayPort`) with `Clients: [VM]`, `Git` the job's credentials (heartbeat refreshes apply), `Dispatcher` and `DispatcherToken` the lease's `runToken` (the agent token when the lease has none, from a dispatcher before run tokens), the logins from the store, `Egress` the Task's `spec.environment.egress` (`mode` and `allow`; none is the zero `Egress`, `default`), and a `Sink` writing `factory.egress` lines into the run's transcript → `Put` the bundle at `/var/lib/factory/run` → `Exec factory-agent run --bundle /var/lib/factory/run --system-setup on --proxy http://<gateway>:<gatewayPort> --remaining <left>`, decoding its events into the `runner.Sink` (progress rebuilt on the host: a known kind else `message`, the message redacted and cut to `MaxSummary`, no `Data`; usage; `step` to the log) → `Get /work/out outcome.json transcript.jsonl.gz` (only what the host reads: out/ is the agent's `$FACTORY_OUT` too, and its scratch, such as docs-gif's recordings, stays in the VM, so no size of it fails the collect) → `runbundle.ReadOutcome` (throttle clamp), the transcript re-redacted with the real tokens and capped, uploaded as today → the outcome → `Destroy` (or `Stop` with `--keep-workspace`). A cancel is ctx → `Exec`'s SIGTERM, then `Destroy`. Exit 3 or 4 without an outcome is `failed{harness-error}`. Everything from the VM is untrusted ([trust model](workspace-run.md#trust-model)).
- **What PR 2's code adds** (`internal/agent/workspace/runner.go`, `internal/agent/login`):
  - A missing login for the task's harness fails the run `harness-error` before a VM exists; the login's tokens are redacted from everything the VM reports, as the job's are (`pipeline.Redact`, `Pipeline.StoreTranscript`, the two pipeline additions).
  - The Result is re-checked on the host: a throttled or cancelled outcome carries none; any other needs one for this task, with the outcome's status, valid against the bundle's schema and the task's outcomes (`pipeline.ValidateResult`), else `invalid-result`.
  - The VM's transcript is read from inside `out/` as a regular file, gunzipped up to 256 MiB, without lines over 1 MiB and without host-only lines (`factory.egress`, `factory.egress-dropped`, `factory.workspace-transcript`, under any case of the `type` key: only the gateway and the runner write those); each kept object line is stored re-marshalled from its decoded keys, so what was checked is what is stored; what was dropped, or why there is none, is a `factory.workspace-transcript` line. The gateway's records follow it (at most 50,000; then a `factory.egress-dropped` count).
  - The supervisor's own deadline is the task's wall clock plus 2 minutes (`failed{limit}` when it fires), and it waits at most `StackDownTimeout` + 30 s for `run` to exit after its `outcome` event, then stops it and collects `out/` anyway.
  - `runs/<task>/` is replaced at start and removed after (kept with `--keep-workspace`); a cancelled run is destroyed and reports nothing, as the worker loop reports nothing then.

## `factory-agent supervise` (PR 3)

```text
factory-agent supervise [--config <agent.yaml>] [--log-level info] [--log-format text] [--driver tart|kata] [--warm-base factory-agent-warm] [--keep-workspace] [--state-dir <dir>]
```

[The worker loop](#the-worker-loop-internalagentworker-internalagentconfig-internalagentenroll) (`cmd/factory-agent/agentloop.go`'s `runAgentLoop`: registration by enrollment and refresh token, the lease poll (long by default, or brief: [Polling](#polling)), heartbeats, lending and its SIGHUP reload, drain on the first SIGTERM, abort on the second) with the workspace runner. In order:

1. **The config and the probe.** The harnesses run in the VM, so the host has nothing of theirs to probe: a configured harness is offered when its login is in `<state-dir>/logins` (else it's dropped with "run `factory-agent login codex`", and with none left supervise exits 1), with `auth` `subscription`, or `selfHosted` for opencode. Labels are advertised as configured; there's no host tooling check.
2. **`host check`** (`internal/agent/host`, the config's `workspace` block; the driver is `--driver`, else `workspace.driver`, which defaults to tart on a Mac and kata on Linux). When a step isn't ok or skipped, supervise prints those steps and exits 1 with "run `factory-agent host init --driver <driver>`". It never runs init. `--warm-base` is tart's: a usage error with `--driver kata`, and a start error when the config's driver is kata.
3. **One supervisor per user:** an exclusive non-blocking flock on `<host state dir>/supervise.lock` (`~/Library/Application Support/factory-agent` on a Mac, `~/.local/state/factory-agent` on Linux, whatever `--state-dir` says, since the workspaces are the user's), held for the process's life; when another supervise holds it, exit 1 with "another factory-agent supervise is running", before the cleanup lists or destroys anything.
4. **The orphan cleanup:** the driver's `List`, then `Destroy` of each workspace name (`ws-tsk_…`; any other name is left alone, and so is kata's warm build workspace `ws-tsk_factory-warm-build`, host init's). Nothing runs at start, so each is a killed supervisor's. A failure stops the start.
5. **The runner:** `workspace.NewRunner` with the tart driver (`Bin` host check's tart, `WarmBase` the flag's, `Log` stderr at `--log-level debug`), the host pipeline (`WorkRoot`, the adapters, the skills cache; `GitAuthHelper`), `StateDir`, `Spec` `workspace.size` (`size.cpus`, `size.memory` in MiB: the size host init built the base VM with, and the most a task's limits get; tart's `Create` sets each task's size on its clone) and `--keep-workspace`. With kata: `kata.New` (`Image` from `katabase.json`, `DiskGiB` `workspace.size.disk`: limits have no disk, `Warm` when the `katawarm` step is ok) and `Spec` `workspace.size`.
6. **Registration** with `lending.maxConcurrent` forced to 1 for tart, at start and on SIGHUP; kata's is capped by its slots and the host's memory ([workspace-kata.md](workspace-kata.md#supervise-pr-6)).

`--state-dir` (default the host's state dir, `login`'s) holds `logins/`, `runs/` and `gateway-ca/`; host check always reads the default one.

## The worker loop (`internal/agent/worker`, `internal/agent/config`, `internal/agent/enroll`)

supervise's registration, lease loop, heartbeats, lending and drain (AGT-S1-T01, first built for the host `worker` command, which phase 10 removed). The protocol is [scheduler-and-pools.md](../../dispatcher-runtime/LLD/scheduler-and-pools.md)'s. `cmd/factory-agent/agentloop.go`'s `runAgentLoop` wires it: load the config, probe, build the Runner, register, serve leases.

### The local config

```yaml
# ~/.config/factory-agent/agent.yaml: never committed; not writable by group or others
dispatcher: https://factory.example.dev
pool: local
enrollmentTokenFile: ~/.config/factory-agent/enrollment-token   # `factory agent enroll`'s one-time token; 0600
# host: mymac                                # default: the short host name, lower-cased
# labels: [fast-disk]                        # advertised as configured
harnesses:
  codex:
    models: [gpt-5-codex]                    # what this owner's plan allows
    efforts: [low, medium, high]
    default: gpt-5-codex
  claude-code:
    models: [claude-sonnet-5-5, claude-opus-5-5]
    efforts: [low, medium, high, max]
    default: claude-sonnet-5-5
    # quota: { maxRunsPerDay: 10, maxTokensPerDay: 10000000, maxUSDPerDay: 10, maxWeeklyPlanShare: 0.10, maxConcurrent: 1 }
# harnessOrder: [codex, claude-code]          # the offer order; harnesses not listed follow by name
lending:
  unlimited: true                            # or: queues, ruleSets, harnesses, maxConcurrent, maxRunsPerDay, maxTokensPerDay, hours
workspace: { driver: tart }                  # supervise's and host's (above; workspace-kata.md)
# poll: { wait: 0s, interval: 30s }          # brief polling (below); default: the long poll, wait 30s, interval 0s
```

- **Decoding.** `--config` overrides the path. YAML 1.2, strictly, like v1alpha1 (YAML node → JSON → `DisallowUnknownFields`; v1alpha1's converter is unexported, so the package has its own copy): an unknown or misspelt key is an error. Paths take `~/`. `deploy/poc/agent.yaml.example` mentions every key, and `cmd/factory-agent/deploykit_test.go` loads it.
- **Validation.** `dispatcher` absolute http(s) without credentials, query or fragment, plain http only on loopback (the agent token travels on every call); `pool` required; `enrollmentTokenFile` absolute when set (it's needed only until the state dir has a refresh token, so a missing one is a registration error, not a config one); `joinTokenFile` and `githubURL` (the removed device flow's) are unknown keys, refused like any other; `host` reduced to the dispatcher's `^[a-z0-9][a-z0-9-]*$`; labels lower-case words joined by `-`, none twice; harnesses only `codex` and `claude-code` (their logins are `factory-agent login`'s, not config), at least one model, efforts from `minimal, low, medium, high, max`, `default` among the models; `harnessOrder` only configured harnesses, none twice; a harness's `quota` caps not negative, `maxWeeklyPlanShare` at most 1, on any harness; at startup the agent warns once per `maxUSDPerDay` or `maxWeeklyPlanShare` whose harness reports no source on its login (`probe.QuotaWarnings`: claude-code a cost on any login and plan readings on a subscription; codex both on a ChatGPT login only; opencode a cost unless self-hosted and plan readings on a ChatGPT login), since such a cap never moves; `lending` must lend something (`unlimited: true` or `queues`), and `unlimited` with lists or daily caps is refused rather than silently ignored (`maxConcurrent` still applies; default 1). `lending.hours` is left to the dispatcher's validation. `poll.wait` whole seconds from `0s` to `60s` (`500ms` and `1.5s` are refused), `poll.interval` a duration that isn't negative, both with a unit (a bare `0` is refused), and `wait: 0s` needs an interval of at least `1s` ([Polling](#polling)): the config parses the strings and checks them with the worker's `worker.Poll.Validate`, reporting under the key.
- **Permissions.** The config file must not be writable by group or others (whoever can write it can send the owner's login to another dispatcher; readable is only warned about), and the enrollment and refresh token files must not be accessible to group or others at all (0600 or stricter), checked when read. Errors never carry a token.

### Registration

- **Enrollment** (P1 §6) is the only way to register: no person logs in on the agent side, and the owner is the one the admin named in `factory agent enroll`. Supervise registers with `X-Factory-Agent-Refresh-Token` (the state dir's) or, without one, once with `X-Factory-Enrollment-Token` (the file's, read only then; `internal/agent/enroll`). Each `201` carries the next refresh token, which it writes atomically (temp file, fsync, rename) **before** it uses the new agent token, since the presented one is spent. A refused refresh token is removed from the state dir and is fatal, saying to mint a new enrollment (`factory agent enroll`) and put it in `enrollmentTokenFile`; a refused enrollment token (spent, expired, revoked, another pool or host) is fatal the same way. Neither token is logged. With neither a refresh token nor `enrollmentTokenFile`, registration fails, saying to enroll. (Phase 6 removed the device flow, `internal/agent/owner`, and the join token.)
- **The agent token lives in memory only**, so there is no `register` subcommand: supervise registers itself, and a restart registers again with the refresh token. Any agent call answered `401` registers again once (rotating the refresh token) and retries; a refused registration (no credential, a token file readable by others, `400`/`401`/`403`) is fatal: `Run` returns the error and later calls don't try again.
- **Deregister on exit:** after a drain or an abort the agent calls `DELETE /agents/{id}`. The token can never be used again anyway, so revoking it costs nothing, and the agent shows Offline at once instead of Draining for 24 h.

### Lease loop

```text
for !draining:
    if running < lending.maxConcurrent (supervise's cap: 1 for tart, kata's slots and memory):
        resp := GET /agents/{id}/lease?wait=<poll.wait>     // 30s by default
        if 204: sleep poll.interval; continue               // 0s by default: poll again at once
        go execute(resp)                      // the Runner: the workspace runner (above)
    else: wait for a slot
execute(lease):
    hb := ticker(lease.heartbeatEvery)        // POST /leases/{id}/heartbeat with progress batch + token deltas
    on hb response cancel=true → cancel run ctx
    on hb response refreshedGitCredential → swap Job.Git
    outcome := runner.Run(ctx, job, sink)
    switch:
      throttled  → POST abandon{reason: throttled, until, harness}; PATCH agent {phase: Throttled, until} once every harness is
      error      → POST complete{status: failed, reason}
      ok         → POST complete{result, transcriptRef}
```

- **The `Runner` seam** is `runner.Runner.Run(ctx, *Job, Sink) (Outcome, error)`. `Job.Lease` is the lease response passed through unchanged, `Job.Git` the current git credential, `Job.API` the dispatcher client already authenticated as the agent, and `Job.AgentToken` the agent token; the workspace runner hands `Git` and the lease's `runToken` (or, without one, `AgentToken`) to the task's gateway, never to the VM, and redacts the transcript with all of them. `Job.Git` is redacted in `String`, `Format`, `LogValue` and JSON. `Sink` takes progress and usage deltas.
- **Heartbeats.** The first one goes at once (the task turns Running and a lost lease shows up immediately), then every `lease.heartbeatEvery` on the injected clock. Progress and usage deltas are batched between beats (at most 200 events; the oldest are dropped with a note); a failed heartbeat keeps its batch for the next. Before reporting, a last heartbeat flushes what the run sent since the previous one. `cancel: true` cancels the run, which is then **abandoned with `agent-error`** ("cancelled by the dispatcher"): the run controller takes an abandon of a Cancelling task as the acknowledgement (Cancelled). `404`, `409` or `403` on a heartbeat means the lease is gone: the run is cancelled and nothing is reported.
- **Reports.** Throttled → `abandon {throttled, until, harness}` (the lease's resolved harness), `until` defaulting to now + 15 min. Only that harness is throttled (`fx/hb-3-agent`): the agent keeps leasing while any harness it offers isn't (the dispatcher skips the throttled ones), and once every one is it sends `PATCH {Throttled, until}` with the earliest reset and doesn't poll again before then. A run without a resolved harness throttles the whole agent, as before. A runner error or an Outcome without a Result → `complete` with `Result{status: failed, summary: "<reason>[: <error>]"}` (≤ 500 characters): the Result has no reason field. Otherwise `complete {result, transcriptRef}`, with `result.task` filled in. `complete` and `abandon` retry transient failures 5 times; registration and the lease poll back off exponentially (1 s doubling to 1 min, no jitter: a handful of agents per pool).

### Polling

`agent.yaml`'s `poll` block (P3 §Agents poll briefly) sets how the lease loop asks for tasks:

```yaml
poll:
  wait: 0s       # how long each LeaseTask asks the dispatcher to hold it: whole seconds, 0s–60s (default 30s)
  interval: 30s  # how long an idle agent sleeps after a 204 before asking again (default 0s)
```

- **The defaults keep the long poll** (`wait: 30s`, `interval: 0s`): one request is always open, and a task is leased the moment it is ready. Right for a dispatcher on a laptop or a VM.
- **Poll briefly** (`wait: 0s` and an interval such as `30s`) when the dispatcher runs where idle time must cost nothing: Cloud Run with CPU only during requests, or Lambda. Each poll is a short request (the dispatcher runs one matching pass and answers), and a task waits up to one interval before an agent sees it. On such a host the dispatcher's own work advances only while some request is in flight (P3 §Agents poll briefly).
- **`wait: 0s` needs an interval of at least `1s`**, or the agent would poll in a hot loop. The rules live once, in `worker.Poll.Validate`: `worker.New` calls it, and so does the config, under `poll.wait` / `poll.interval`.
- **Only a 204 sleeps the interval.** A poll that gets a task polls again at once, so free slots fill. Throttling and the failure backoff are unchanged, and so are heartbeats, completes and abandons.
- **A zero wait reaches the wire:** the worker's `Options.Poll` is a struct whose zero `Wait` means zero (`worker.DefaultPoll()` is the long poll, and the zero `Poll` is refused as a hot loop); the config fills `30s` only when `poll.wait` is absent.
- **Older agents refuse the key** (the config is strict), so rolling an agent back means removing the block; `deploy/poc/agent.yaml.example` shows it commented out. The dispatcher needs no change: `LeaseTask` already takes any `wait` from `0s` to `60s`.

### Drain and SIGHUP

- **Drain.** The first SIGTERM/SIGINT stops leasing at once: the parked long poll, or the interval's sleep, is cancelled (a lease that still arrives is abandoned with `shutdown`), then `PATCH {Draining}`. Each running task may finish until its start + `limits.maxWallClock` (1 h when the TaskSpec sets none); then it is cancelled and abandoned with `shutdown`. The second signal cancels every run at once (abandon `shutdown`). A run that produced its Result just as the shutdown hit is still completed.
- **SIGHUP** re-reads the config and re-sends only `lending` (`PATCH /agents/{id}`, through supervise's cap, for kata with the physical memory re-read too), with the local concurrency; other changes need a restart.

### `factory-agent probe`

`factory-agent probe [--config] [--state-dir] [--json]` prints what the host offers and never calls the dispatcher, the way supervise sees it: a configured harness is offered when its login is in `<state-dir>/logins` (`loginProbe`, as above), the labels as configured, and the base tooling: `git` on PATH, which fetches the skills for the run bundles. It exits 1 when no harness is offered or `git` is missing.

### The loop's tests

- `internal/agent/worker` against `factory-mock` built by the test (`go build ./cmd/factory-mock`, skipped with `-short`): the enrollment token from its file and the example's refresh token saved, register → lease the canned task → heartbeat → complete, drain, deregister. The same flow runs against the real dispatcher (`factory serve --dev-fake-providers` as a subprocess, an enrollment minted with the CLI token, the recorded webhook posted to `/hooks/github-public`, the plan-epic task checked through the API), also skipped with `-short`. Throttle, drain deadlines, heartbeat timing and backoff run on `clock.Fake`; every test that logs greps the logs for the enrollment, refresh, agent and git tokens.
- Brief polling: on `clock.Fake`, a 204 sleeps the interval and a lease polls again at once; `wait: 0s` sends `wait=0s` and the defaults `wait=30s`; against the real dispatcher, a task created while the agent sleeps is leased on its next poll; supervise passes the config's block through.
- `internal/agent/config`: the validation table (the poll block's included) and the permission checks.

## Tests

- PR 1: the full lifecycle against the fake tart (golden `testdata/lifecycle.golden`); the network reads and each failure (no or two default routes, IPv6, no `src`, `src` equal to the gateway, loopback, `tart run` exiting, the boot timeout), each leaving no `tart run`; names refused by every call before tart runs; `Put`'s entries, modes and owner, and its refusals; `Exec`'s exit code, stdin, and both cancel paths (TERM honoured; TERM ignored, then KILL and the local stop); hostile `Get` streams (traversal, absolute, symlink out, FIFO, not gzip, over the cap); `Stop` and `Destroy` on running, stopped and missing VMs. `ExecRunner` on `sh`.
- PR 2: a fake `Driver` (its `Exec` runs `vmrun.Main` against the bundle directory, or a scripted event stream), the gateway on loopback, a fake dispatcher: success, failure, cancel, throttled, a hostile outcome.
- PR 3: usage; the `host check` gate on the fake Mac (Softnet missing); a missing login; the orphan cleanup (only `ws-tsk_…`); one lease end to end: a dispatcher that registers and leases harnesstest's task, the real gateway on loopback, a fake driver whose `Exec` writes a done outcome, then the completion, the transcript upload, `maxConcurrent: 1` and a drain.

## The owner's run (manual)

From a release instead of a checkout, `deploy/install.sh` (attached to every release) does steps 1 to 3 with the release's binaries and installs supervise as the owner's launchd user agent (Mac) or systemd user service (Linux; supervise runs as the owner there too, root only through the kata helper): `curl -fsSL https://github.com/ContainerSolutions/factory/releases/latest/download/install.sh | bash`, `--dry-run` to print the plan. It writes the whole config from flags or environment variables, asking for the rest (or, with `--quiet`, taking every default; the dispatcher's URL and the enrollment token have none). [deploy/poc/README.md §8](../../../../deploy/poc/README.md#the-one-line-install-from-a-release) lists what it does and how to undo it.

On the Mac, from a checkout of this branch (the dispatcher up, and `~/.config/factory-agent/agent.yaml` pointing at it with `codex` and/or `claude-code` under `harnesses`):

1. `make tart-up` (builds `bin/factory-agent` and `bin/factory-agent-linux-arm64`, then `host init --driver tart`: one sudo prompt for Softnet and pf; the base and warm VMs take a while), then `bin/factory-agent host check`: every step ok (pf may be skipped).
2. Run `claude setup-token` on its own and copy the token it prints, then `pbpaste | bin/factory-agent login claude` (not a direct pipe); and `bin/factory-agent login codex` (reads `~/.codex/auth.json`; `--auth-json <path>` for another).
3. `bin/factory-agent supervise --log-level debug` (add `--keep-workspace` to keep the VM, stopped, and `runs/<task>/` for a look), with an enrollment token from `bin/factory agent enroll` in `enrollmentTokenFile`, then dispatch a task (`bin/factory dispatch --event event.json --server …`). Watch for the five items below; `tart list` shows `ws-tsk_<id>` while it runs and nothing after.

## UNVERIFIED (the one list, for the owner's Mac run)

1. `tart exec`'s exit status is the remote command's (`ExitError.Code`); Tart's `Exec.swift` throws its exit code as `ExecCustomExitCodeError`, mapped elsewhere.
2. `tart exec`'s stdout carries `Get`'s gzip stream byte for byte.
3. `ip -4 route get <gateway>` in the warm base prints `src <the VM's leased address>`, the address Softnet lets it send from (the gateway's client pin).
4. The pid-file cancel: the remote `kill -s TERM` reaches `factory-agent run` and it writes its outcome.
5. `tart exec` hands argv to the guest as it is (no shell joins it), so the `sh -c` scripts of `Put`, `Exec` and the cancel arrive intact.
