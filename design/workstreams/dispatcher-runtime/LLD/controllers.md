# LLD — Controllers (RT)

> Workstream: [RT](../../definitions.md#rt-dispatcher-runtime) · Tasks: RT-S1-T02, RT-S2-T01 · Package: `internal/controllers`
> Architecture: [02 §Controllers](../../../02-architecture.md#controllers)

## Controller runtime

```go
type Reconciler interface { Reconcile(ctx context.Context, key string) (Result, error) }
type Result struct { RequeueAfter time.Duration }

type Controller struct {
    Name   string
    Queue  workqueue                 // dedupes keys; rate-limited retries (5ms→5m exp backoff, jitter)
    Rec    Reconciler
    Workers int                      // default 2
}
func (c *Controller) Watch(ctx context.Context, s store.Store, kind string, keyFn func(store.Object) []string)
func (c *Controller) Run(ctx context.Context) error
```

- A key is processed by at most one worker at a time.
- `Reconcile` must be **idempotent**: it re-reads state, never trusts the triggering event alone (P4).
- Panics in `Reconcile` are recovered, logged, counted (`controller_panics_total`) and retried.
- An error marked `Permanent(err)` (a provider refusing access, `provider.ErrForbidden`) is not retried: it is logged once at WARN ("reconcile failed permanently; dropped") and the key is forgotten until it is added again. A 403 rate limit is `ErrRetryable`, never permanent.
- A `Manager` starts all controllers, the store sweeper and the server; stops them on context cancel.

## Controllers

### catalog-sync (RT-S1-T02)

| | |
|---|---|
| Watches | timer (default 60 s) + `POST /commands {type: resync-catalog}` |
| Does | `git ls-remote <repo> <catalog-ref>` (branch or tag as configured; default `main`); if SHA changed → `catalog.LoadGit(repo, <that SHA>)` → if no errors swap `atomic.Pointer[catalog.Catalog]`; else keep old, publish status `{lastGood, lastAttempt, errors}` |
| Config | `--catalog-repo` (no default: serve requires a catalog, `--catalog-repo` or `--catalog-dir`), `--catalog-path catalog`, `--catalog-ref main`; `--catalog-dir` for local dev (fsnotify reload). This repo's `catalog/` is the reference catalog to copy, not a default (`catalog/README.md`) |

### provider

Creates one `Conn` per Provider in the catalog (re-created when the Provider object's digest changes). Mounts `Conn.Handler(sink)` at the webhook path, where `sink.Accept` stores a `Delivery` record before the handler acknowledges. Watches `Delivery` (status `received`) → `Conn.Normalise` → the intake filter (below) → `store.Create(Event)` per kept output (IDs `<delivery>/<n>`) → marks the delivery `normalised`, or deletes it when it kept none. On startup calls `Conn.Recover`. Also owns the built-in **`factory` provider**: an in-process emitter `EmitFactoryEvent(type, workItem, data)` used by other controllers; it's the only writer of `factory.*` Events.

Implemented in RT-S2-T04 as `ProviderController` (the built-in `factory` provider is `FactoryProvider`, RT-S2-T01): see [api-server.md §Decisions taken in RT-S2-T04](api-server.md#decisions-taken-in-rt-s2-t04).

**Only events that can matter are stored** ([P3](../../../proposals/P3-dispatcher-state-in-object-storage.md) §Only events that can matter are stored). After `Normalise`, an Event is created only when:

- a rule could fire for it: `rules.CouldFire(catalog, event, empty view)`, the check `workItemFor` makes before a new work item (the RuleSet's providers and scope, each rule's `on` and `providers`; not `where`, which needs the item). The empty view is right for a provider event, since scope reads the item's links only for `factory.*` events, which never pass through here; or
- the factory caused it (`actor.isFactory`: one of the factory's own Apps). The Effector links an object it created to the task's work item only after the provider call returns (`linkCreated` in `internal/server/effects.go`), and GitHub's webhook for it (`pr.opened`) can be normalised in between. So such an event is stored even when nothing links it yet. The rule controller finds the link when it processes the event later, or, if the object is still unlinked, logs it at Info (`skipped`) as before. These events are few, and they count in neither drop reason; or
- a work item links its object (else its repo): `linkedWorkItem`, the `spec.links` lookup `workItemFor` shares. It is asked only when no rule could fire and the factory didn't cause the event. When it finds nothing on a store that syncs (the object store's `Sync`), it syncs once and asks again before the event is dropped. `workItemFor`'s lookup does the same before it creates an item.

Every other event is dropped (`rules.CouldFire` first, then the actor, then the lookup). Each drop is logged at Info, `event dropped: no work item links its object and no rule could fire for it`, with the delivery, the event id, the provider, its type, its object's ref and a reason, and no provider text. It is counted in `factory_events_dropped_total{provider,type,reason}` on `/metrics`. The reason is `no-rule` when no rule's `on` and `providers` take the event's type from its provider, and `out-of-scope` when some do but their RuleSets' scope (repos, exclude, branches, channels) doesn't hold its object. A dropped event isn't in `factory state events` and can't be replayed (404).

**A delivery left with no stored event is deleted at once:** all its events dropped, or a type the adapter doesn't map (no events). A delivery with a stored event is marked `normalised` (its `status.events` lists the stored ones) and kept for the delivery retention (24 h), as is one the adapter rejected (`failed`, with its reason), for debugging. So a redelivery of a dropped delivery (GitHub's redeliver button, or `Recover`) is not a duplicate: it is normalised and filtered again against the catalog and links as they are then. That is the one way an event dropped earlier reaches a rule added later.

### rule (RT-S2-T01)

| | |
|---|---|
| Watches | `Event` (added) |
| Does | 1) find/create WorkItem (`links` index; create when no match and ≥1 rule would match — the engine is called with an empty view first); 2) build `WorkItemView` (store + `Conn.Observe` of the primary link, cached 30 s); 3) `engine.Evaluate`; 4) **apply decisions in order** inside a store transaction-like sequence guarded by `Lock("wi/<id>")`: `Set` → WorkItem.status.state; `Dispatch` → create `Task{phase: Pending}` (with `status.reason: budget` when the rails deferred it; there is no separate deferred phase) with compiled Task spec (TaskSpec + inputs + resolved prompt ref + context refs + credentials request); `Cancel` → mark active Tasks of that spec `Cancelling`; `Link` → add link; `Notify` → render Template per destination and `Conn.Apply(comment/message)`; `Effect` → `Conn.Apply`; `Debounce` → upsert internal `Debounce` object; 5) append Decisions (bounded) to WorkItem; 6) mark Event processed |
| Idempotency | Event has `status.processed`; reprocessing a processed event is a no-op. Effects carry idempotency keys `evt/<eventID>/<rule>/<i>` |
| Scope first | Before a new work item's object is observed, `rules.CouldFire` asks whether any RuleSet in scope has a rule on the event (the engine's own scope, `on` and providers check): an event no RuleSet covers is marked processed with no observation. The object is observed only when a `where` that could fire reads `item` (`rules.ReadsItem`); a forbidden observation there is `Permanent` (the event is marked processed, no work item). On an existing work item a forbidden link is evaluated as gone, so its other links still count, with one WARN until it observes again |
| Replay (group 1) | `RuleController.Replay(event)` (the API's `replayEvent`, CLI `factory events replay <id>`) runs steps 1–6 again for a processed event, with its own id, under the item's lock. A rule with an earlier *fired* record for the event on the item is never applied again, whatever changed since (a rail that suppressed it then, an action the catalog added, which would shift its positional keys), and its new evaluation isn't recorded: its `set`, `link` or `cancel` isn't redone over later state, and no dispatch is made twice. The other rules (new, or not matching then) are applied with the event's keys `evt/<event>/<rule>/<i>`; their records that differ from the event's earlier ones are appended with `replay: true`. The event's mark counts the records it left on the item (`EventStatus.recorded`); when it names the item and recorded some (or predates the count) but none remain (aged out of the 200-decision bound), the replay refuses (`ErrReplayHistoryGone`, API `409 replay-history-gone`) and applies nothing |
| Closed (group 1) | An admin's close (`controllers.CloseWorkItem`: API `closeWorkItem`, CLI `factory workitem close`) sets `status.closed` under the item's lock, records a decision and moves its active tasks to `Cancelling`. For a closed item the controller evaluates no RuleSet: each event is still stored and marked processed, with one decision "the work item is closed (<reason>): no rules evaluated"; a debounce that comes due is dropped with the same record. `controllers.DeleteWorkItem` (API `deleteWorkItem`, CLI `factory workitem delete [--force]`) removes, under the lock, the item, its tasks, prompts, runs, effects (the tasks' and the rule effects keyed to its events and debounces), events, event marks and debounces; the API server then drops the scheduler's leases of its tasks |

Task compilation (part of `Dispatch` apply):

1. Merge TaskSpec defaults with dispatch `inputs`, `harness`, `requires`; validate inputs against TaskSpec input schema (runtime types).
2. Evaluate TaskSpec `=` fields (`workspace.repos[].ref`) with `inputs`/`task`.
3. Render the prompt: TaskSpec `instructions.template` (Go `text/template`) with `inputs`, `item` summary and **context refs** (never inline untrusted bodies; the agent fetches them via `/tasks/{id}/context/{n}`), store as blob `prompt/<taskID>`, digest it.
4. Resolve skills: `ref` tag → commit (`git ls-remote`, cached).
5. Credentials request (not the credential): provider, identity, rw repo, read repos, permissions, TTL — minted at **lease** time.

### work-item (RT-S2-T01)

| | |
|---|---|
| Watches | `WorkItem` (modified: state/links/counters), resync timer (Provider `resync`, default 10 m) |
| Does | **Projection:** for each link on a projecting provider, `Conn.Project(ref, Projection{...})` when the projection digest changed, under the work item's lock. **Resync:** `Conn.Observe` each open link; if the observation changed since the baseline stored in the item's `LinkObservations` (e.g. PR merged by a human), emit `factory.workitem.resynced`. No rebuild from markers: the store is the authority ([P3 §No rebuild from markers](../../../proposals/P3-dispatcher-state-in-object-storage.md#no-rebuild-from-markers)) |
| Retention | Owns WorkItem retention, since the store can't tell whether a link is open: deletes a WorkItem whose links are all closed once its last activity is older than `--retention` (default 90 days). The store's sweeper never deletes WorkItems. |
| Marker | `<!-- factory:wi v=1 id=… state=k:v,… runs=k:n,… links=prov:ref,… -->` (URL-encoded values; full spec in GH LLD) |

### run (RT-S2-T01)

| | |
|---|---|
| Watches | `Task` (phase changes), `Run` (modified), timer (1 min) |
| Does | Lease issued → create `Run`; `complete` → validate `Result` against TaskSpec output schema & outcomes (invalid → `failed{invalid-result}`), set Task `Succeeded/Failed`, update WorkItem counters, emit `factory.run.completed` (or `.failed`) with `{spec, outcome, status, inputs, result, agent, harness, questions}` (`questions`: the `{url, at}` of each `question.ask` the run posted, `[]` when none); wall-clock (`limits.maxWallClock` + 2 min grace) exceeded → mark `Failed{timeout}` and revoke lease; `Cancelling` → tell agent via heartbeat response `{cancel: true}`; `abandon{throttled}` → Task back to `Pending` (not counted as attempt). One run per attempt: a leased task's run is reconciled under the work item lock a finish holds between ending the run and moving the task, and an attempt whose run a finish ended never gets a second one |

### debounce (part of rule controller)

Timer wheel over `Debounce` objects; at `Until` re-evaluates the held intent's rails and applies it.

## Ordering and startup

```text
start store → the leader lock (tried at once, then every minute) → catalog-sync (wait first good catalog)
→ provider (connect, Recover from 10 s before this process started) → HTTP server
→ provider (normalise), rule, debounce, work-item, run, scheduler controllers, sweeper, installation check
```

The deliveries `Recover` brings back, and webhooks received meanwhile, are accepted and stored as Deliveries; the provider controller normalises them once it runs. There is no rebuild from markers: the store (a state dir or a bucket) is the authority, and `serve` refuses to start without a durable one unless `--state-memory` or `--dev-fake-providers` says otherwise ([P3 §No rebuild from markers](../../../proposals/P3-dispatcher-state-in-object-storage.md#no-rebuild-from-markers)). The informers list and watch from the loaded version, and the rule controller skips the Events it processed (`EventStatus` is stored), so nothing is dispatched twice.

**One leader** ([P3 §Several dispatchers](../../../proposals/P3-dispatcher-state-in-object-storage.md#several-dispatchers-who-runs-what)). Every instance serves the API, runs the scheduler's tick (which wakes its parked polls), checks the App installations and recovers its own start-up's deliveries. The loops that write from a watch or a timer run on the holder of the store's `leader` lock only (`controllers.Leader`: TTL 3 min, renewed every minute, tried at start and every minute with a 5 s context, since `Lock` waits while another holds it):

- the controllers' reconciles (provider, rule, debounce, work-item, run, the scheduler's lease controller): `Controller.SetGate(leader)` makes each reconcile wait until the lock is held, while the informers keep the queues full on every instance;
- the scheduler's `Refresh` (its tick skips it elsewhere) and the sweeper: `Leader.While` runs the sweeper for each term and cancels it when the term ends or when the lease lapses on this process's clock (a timer re-armed on each renewal), whichever comes first.

The App installation check runs on every instance (Gustavo, 2026-10-28): it only reads GitHub, and each instance's `getCatalog` shows its own result.

`Held` is true from a successful `Lock` or `Renew` until the lease that call set ends on this process's clock, so a holder paused past its lease stops reconciling before another instance can take over; a failed `Renew` ends the term. A clean shutdown releases the lock once the loops have stopped, so another instance takes over at its next try. With one dispatcher it is always the leader.

**Overlapping leaders** (an old leader paused past its lease, still inside a reconcile) can't apply anything twice: every store write a leader-only loop makes is a create, a compare-and-swap, or runs under the store-wide work-item lock, which also guards the provider calls (`Apply`, `Project`); the rest are deletes of records whose purpose is over (an aged-out mark, an expired token or login state, an orphan baseline), where a second delete finds nothing. A Delivery is deleted only at the version its reconcile read (`store.DeleteIfUnchanged`, Gustavo, 2026-10-28): one redelivered under the same id after another leader deleted it is a new record, and stays to be normalised. Under the lock, what a reconcile read before is read again: the rule controller checks the event's `EventStatus`, the debounce controller its record (deleted under the lock), and the work-item controller projects the item it reads there.

## Tests

- In-process cascade with `provider/fake`: `issue.opened` → triage Task → fake agent completes → `factory.run.completed` → follow-up decision.
- Restart on a state dir: the stored work items carry on, with nothing read back from markers (`TestServeStateDirRestart`).
- Two `serve` processes on one `file://` bucket (`TestServeSharedState`): one leader at a time and the takeover, a webhook on one and the task through the other, the resync's stored baselines across the leader change.
- Overlapping leaders: an event, a debounce and a projection are applied once (`overlap_test.go`).
- Human merge out of band → resync emits `factory.workitem.resynced` → merge rule doesn't double-merge (observes merged).
- Idempotency: the same Event delivered twice → one Task, one comment.

## Decisions taken in RT-S1-T02

- **Constructor, not struct literal.** `NewController(name, rec, Options{Workers, Clock, Backoff, Logger})` creates the `Queue`, so keys can be enqueued before `Run`. `Watch(s, kind, keyFn, InformerOptions)` takes no context: it registers an informer that `Run` starts and stops with the workers, so one context owns the whole controller. `Watch` after `Run` is an error.
- **Queue semantics** follow client-go: a dirty set dedupes, a key added while it is being processed is queued again on `Done`, and `AddAfter` keeps the earlier deadline. `ShutDown` drops the keys still queued, and `Run` returns once the in-flight reconciles and the informers have returned. A reconcile that fails because its context was cancelled is not retried.
- **Backoff:** 5 ms → 5 min, with up to 10% jitter by default. A `Result.RequeueAfter` resets it.
- **Panics:** recovered, logged with their stack, retried with backoff, and counted on `Controller.Panics()`. That counter is `controller_panics_total` once metrics are wired, in RT-S2-T04.
- **Clock:** `internal/clock.Clock` gained timers: `NewTimer(d)` and `NewTimerAt(deadline)` return a `clock.Timer{C(), Stop()}`. `clock.Fake` fires its timers on `Advance` and `Set`, and has `Timers()` and `BlockUntil(n)` for tests. The controllers, the queue and the informer all take a `clock.Clock`. Deadlines are absolute (`NewTimerAt`), so a fake advance between reading `Now` and arming a timer can't push the timer later. The store still only calls `Now`.
- **Informer:** lists in pages and watches from the **first page's** `ListMeta.ResourceVersion`. Changes made while the later pages are read are then replayed, so a handler may see an object twice. On `ErrWatchExpired` it re-lists at once and counts it (`Resyncs()`). Other list or watch errors back off from 100 ms to 30 s. `Synced()` closes after the first list.
- **catalog-sync runs on the runtime:** one key (`catalog`) and one worker. Polling is `Result{RequeueAfter: interval}` (default 60 s). `Resync()` is the `resync-catalog` command: it reloads the head even when it is unchanged or was rejected. A source that can't be read returns an error and is retried with backoff from 1 s, capped at the interval. A rejected revision is not loaded again until the head moves.
- **`CatalogSource`** is `Head(ctx)` + `Load(ctx, revision)` + `String()`. There are three implementations:
  - `GitSource{Repo, Ref, Path}` (defaults: the factory repo, `main`, `catalog`) calls `gitsource.Head` and `gitsource.Load(repo, <sha>, path)`. All git calls are in `internal/catalog/gitsource`:
    - `gitsource.Head(ctx, repoURL, ref)` runs `git ls-remote -- <repo> <ref> <ref>^{}`, with the same locked-down environment as `Load` (`GIT_ALLOW_PROTOCOL`, no prompts, no system config). It prefers a branch, then a peeled tag, then a tag; a full commit SHA is returned as is.
    - Every gitsource error has the URL's user info redacted and still wraps `ErrGit` (or the context's error). `gitsource.RedactURL` is used for logs and status.
  - `DirSource` (`--catalog-dir`) polls a hash of the tree, the same `dir:<sha256>` that `LoadDir` computes, instead of using fsnotify, which isn't on the allow-list.
  - `FakeCatalogSource`, for tests.
- **Readers:** `CatalogProvider{Current()}`. `CatalogSync.Current()` is an `atomic.Pointer[catalog.Catalog]` load. **Before the first good catalog it returns nil** and `Ready()` stays open; startup waits on `Ready()`, so controllers started after it never see nil. A later failure never clears the catalog.
- **Notification:** `Snapshot()` returns the live catalog and a channel that is closed at the next swap (a broadcast; no subscriber registry, nothing blocks the swap). The LLD names no `factory.catalog.*` event, so none is emitted.
- **Status:** `CatalogStatus` is kept in memory; it isn't a store record, because config never goes in the store. `Status()` returns a copy for the API server. Its fields:
  - `Ready`, `LastGoodSHA`, `LoadedAt`, `LastAttemptSHA`, `LastSuccess`, `LastFailure`;
  - `Errors`: the error-severity `catalog.Error` diagnostics of the last rejected load, bounded (default 50) with `ErrorsOmitted`;
  - `Warnings`: the live catalog's warnings, bounded the same way;
  - `SourceError`: the last git or filesystem failure, redacted.

  Validation errors are logged at warn level with a count and the first three diagnostics.

## Decisions taken in RT-S2-T01

- **Wiring.** `NewRuleController(store, CatalogProvider, ConnSource, RuleOptions)`, `NewDebounceController(rule)`, `NewRunController(store, CatalogProvider, *FactoryProvider, RunOptions)` and `NewWorkItemController(store, CatalogProvider, ConnSource, *FactoryProvider, WorkItemOptions)`. Each has `Run(ctx)` and `Controller()`. `ConnSource{Conn(name)}` is what the provider controller implements; until it exists, `StaticConns` is used. The rule and work-item controllers share an `ObservationCache` (30 s TTL), which resync refreshes. The rule controller observes an event's own object again when its cached observation predates the event (a `pr.ready_for_review` within 30 s of `pr.opened` would otherwise read the draft that `pr.opened` cached); the item's other links keep the cache.
- **Built-in `factory` provider.** `FactoryProvider.Emit(FactoryEvent{Type, WorkItem, Key, Facts, Actor})` stores the Event `factory/<Key>`. It accepts only the vocabulary's `factory.*` types. Emitting a key again returns the stored event, so emitters can retry. `EmitCommand` is for the `factory.command.*` commands of RT-S2-T03.
- **Processed mark.** `v1alpha1.Event` has no status, so processing creates an internal `EventStatus` record named by the event id. When the rules evaluated the event for a work item, the mark keeps the `rules.WorkItemView` they read (`view`, before the event's decisions; a replay keeps the first one), which `getEventFixture` serves as a rule fixture's `workitem.json` (`factory rules fixture`). It is deleted with its Event: the informer delivers the deletion and the reconcile finds no Event.
- **Work item creation.** The probe evaluation uses the would-be item's view (its object observed, no state) instead of a fully empty one, because rules read `item.pr` (`review-human-prs`) and would fail on an empty view. The id is deterministic, `wi_<hash(provider/ref)>`, so two events about one new object create one item. The creating event's actor is the reporter. An event without an object links its repo.
- **View.** Every link is observed through the cache, not only the primary one, because `item.prs` needs the stack's PRs. `item.pr` is the primary link's PR, else the last linked PR. `item.deploy` aggregates the item's **merged PRs** (the provider sets `Deploy` per merged PR, and a docs-epic stack merges several): `containsMerge` is true only when every merged PR linked to the item has a `Deploy` with `containsMerge`, so `announce-ptbr-live` waits for the deployment that contains the whole stack; `state`, `sha` and `url` are those of the most recently observed deployment (the cache's observation time; the first such link on a tie); unmerged PRs and other links are ignored, and with no merged PR that has a `Deploy` there is no `item.deploy`. A merged PR not deployed yet makes `containsMerge` false. `RunsBySpec` holds the counted runs: completed, failed and cancelled; abandoned and lost runs are left out.
- **Rails** belong to the rule controller (`storeRails`). They are built per evaluation and `Check` does no I/O.
  - Kill switch: the `factory:stop` label on any linked object, or `KillSwitches.Paused(scope, name)` for global, provider, queue or work item. The pause kill-switches come with RT-S2-T03's `pause`/`resume` command, which stores the flags; `StoreKillSwitches` (store-backed, internal kind `KillSwitch`) is the default since RT-S2-T03.
- **Dry-run.** `RuleController.DryRun(ctx, event, workItem)` (RT-S2-T03) evaluates an event with the rule controller's view and real rails, applying and writing nothing; it backs `POST /catalog/dry-run`.
  - Run cap: `RuleOptions.RunCap` tasks per item, every task it ever had (default `DefaultRunCap`, 20; `factory serve --run-cap` / `FACTORY_RUN_CAP` sets it, [api-server.md §factory serve](api-server.md#factory-serve)).
  - Single active run per TaskSpec. An allowed `cancel` frees its TaskSpec for a later `dispatch` in the same evaluation.
  - Budget: the queue's daily `BudgetCounter`. When it is spent the verdict is `Deferred{budget}`, and the Task is created Pending with that reason. RuleSet budgets aren't checked here, because `Rails.Check` gets no RuleSet: they are checked at lease time by the scheduler (RT-S2-T02).
  - Tasks the same event created don't count, so a retried reconcile reaches the same verdicts.
- **Work item lock.** Every holder of `Lock("wi/<id>")` (rule, debounce, run finish, retention) goes through `withItemLock`, which runs the locked section under a context whose deadline is 3/4 of the lease (`LockTTL`, default 2 m). The lease, which isn't renewed, therefore can't expire under a slow provider call. A section that hits the deadline fails with `ErrLockDeadline`, the lock is released, and the reconcile is retried.
- **Idempotency.** Each decision has a key `evt/<event>/<rule>/<i>`, where `i` counts the rule's decisions. The task id is `tsk_<hash(key)>`, and each notification destination gets `<key>/<n>`. A retried reconcile or a replayed event creates nothing again. `cancel` skips the tasks of the same event. Every rule-level effect and notification is also recorded as an `Effect`, labelled with the rule and with an empty `spec.task`.
- **Apply failures.** A dispatch that doesn't compile, a template that doesn't render, or an effect the provider rejects (anything but `ErrRetryable`) is recorded in the decision's `reason` (`apply failed: …`), and the other decisions still apply. Store errors and retryable provider errors fail the reconcile, which is then retried.
- **Task compilation.**
  - Inputs are the TaskSpec defaults overlaid with the dispatch inputs, then `ValidateInputs`.
  - Harness: the dispatch request, else the TaskSpec default.
  - Target: the dispatch target, else the primary link (repo taken from its ref).
  - Workspace `=` refs are evaluated with `inputs` and `task{id, target.repo}`.
  - Context, in order: `dispatch.context` (`event.object` becomes the object; `event.<fact>` becomes its ref or the event's content ref; an `owner/name#n` ref, such as a sub-issue, becomes an `issue` or `pr` on the target's provider, so the agent writes it to `tickets/`; any other string stays a `ref`), the primary link, then the workspace repos mounted at `/work/<name>`. Everything but the repos is `untrusted`.
  - An `owner/name#n` ref's kind is the event object's or a link's when one of them is that ref, else the provider's (`Conn.Observe` with no kind), because the server reads context content by kind and another kind is not found. A retryable provider error fails the reconcile; without a connection, or when the object is gone or refused, it is guessed an `issue`, as `addLink` does.
  - The prompt is rendered with `{task, inputs, item{id, state, links}, context}`. There is no blob store, so it is stored as an internal `TaskPrompt` record, and `prompt.ref` is `api://tasks/<id>/prompt`.
  - Skills resolve through `SkillResolver`. The default is `KeepSkills`; `factory serve` wires `GitSkills{Base, Token}` (`gitsource.HeadAuth`, cached by url@ref). `Token` mints a read-only token as the `author` identity on the github Provider whose git host is the skills base's, so a private skills repo resolves; the ls-remote sends it as an `http.<url>.extraHeader` in git's environment (never the URL or argv). A failed mint retries anonymously and reports both errors; with `--dev-fake-providers` there is no `Token`.
  - Credentials request: the `rw` mount (else the target repo), the other mounts as read repos, then each fetched skills repo (one with `use`) on the target provider's git host (`GitHost`: `spec.github.apiURL`'s), so the agent's credential helper answers its skills fetch with a read-only token of the TaskSpec's identity; `publicReads` from the workspace (the read repos, skills repos included, are public: no read-only tokens), TTL `min(1h, maxWallClock + 10m)`. So both Apps must be installed on a private skills repo: the author App for resolution, each TaskSpec identity's App for the agent's fetch.
  - Requires: the TaskSpec's `requires.labels` merged with the dispatch's, sorted and deduplicated, go in `Task.spec.requires` (unset when there are none), for the scheduler's label match.
  - Recompile: `controllers.Recompile` builds a task again from a stored one and the current catalog for the `redispatch` command ([api-server.md §Commands](api-server.md)). `compileTask` and it share one path (`buildTask`, from a `taskBasis`: what the dispatch decided, or what the original kept), so a redispatch compiles exactly as a dispatch would; an unchanged catalog gives the same spec and prompt. A missing TaskSpec or queue is `ErrNotInCatalog`, and every compile failure the catalog causes is `ErrInvalidDispatch` (the rule controller records it on the decision).
- **Redispatch action** (stack A, HL-4). `redispatch{task, guidance}` compiles one of the work item's finished tasks again with `controllers.Recompile` (the redispatch command's path), as `tsk_<hash(key)>`, so a retried reconcile or a replay creates it once. The new task's provenance is the rule and the triggering event (no `factory.command.*` event is emitted). It is skipped, with the reason on the decision record (`skipped: …`) rather than an error, when the task is unknown, belongs to another work item, is still active, or the work item is closed, and when the current catalog can't compile it. The rails check it as a dispatch of the original task's TaskSpec to its queue. A paused queue, the run cap or an active task of that TaskSpec on the item (an earlier redispatch still Pending or Running among them) suppresses it. An allowed one counts towards the cap and the active run. An over-budget queue defers it, and the new task waits with reason `budget`. A stopped or paused work item never gets this far, because the kill-switch rail suppresses every action. The guidance (source `rule`, no `by`) is the evaluated `guidance`: a string as it is, or a list of comments (the shape of `event.comments`) rendered as `**@login** (time): body` entries, oldest first. When the event says `truncated`, or the entries exceed 32 KiB (the newest are kept), a note says older comments were left out.
- **Guidance in the prompt.** A task with `spec.guidance` gets a section the factory owns after the TaskSpec's rendered prompt: `## Guidance for this run`, one line saying where it came from, then the text. The line is "a maintainer (@login) via the Factory UI" for the command, or "the maintainers' discussion on <primary object> while `<label>` was on" for a rule (the label from the event). It also says this is direction from the maintainers for this run, to follow where it conflicts with the earlier plan, within the task's allowed effects and limits. The prompt digest covers the section. A redispatch never carries the old task's guidance over.
- **Notify.** The body comes from the destination provider's type. `item` destinations post `comment` (`pr.comment` on PRs) on the links. A `channel` posts `comment` on `{kind: channel}`, and a `group` posts `comment` on `{provider: via, kind: group}` with `args.as`. Block Kit bodies aren't supported yet (recorded as a failure). Templates see `event`, `actor`, `item{id, state, links, counters}`, `run` (with `run.questions`), `approval` and `links`: `ui` (`<UIBaseURL>/workitems/<id>`) and, when the event has a run, `run` (`<UIBaseURL>/runs/<run id>`, the UI's run page) and `redispatch` (the same with `?redispatch=1`, which opens its redispatch form). Rule-level notifications and effects act as the `author` identity.
- **Debounce.** `DebounceController` watches internal `Debounce` records named `dbn_<hash(key)>`; the first match of a key wins. The queue's delayed requeue at `Until` is the timer. When it fires it re-checks the rails, applies the held actions and records one decision.
- **Runs.**
  - The Run is created from the Task watch when the task is Leased or Running (`run_<task>-<n>`, attempt = `attempts + 1`), and `RunAPI.LeaseIssued` creates it at once.
  - How a run ended is `Run.status.end` (set with `endedAt`; an open run has none): `completed` when the agent returned a valid Result (whatever its status), `failed` for a timeout, an invalid result or a final infrastructure failure, `cancelled`, `abandoned` (given back) or `lost` (the task left the run without a word). Completed, failed and cancelled runs count towards `item.count`; abandoned and lost ones don't.
  - `RunAPI` is `LeaseIssued`, `Complete(taskID, Result)`, `Abandon`, `CancelRequested` and `AckCancel`, keyed by task id; the API server maps a lease to its task.
- **Results.**
  - A result is valid when its task matches, its status is known, its outcome is one of the TaskSpec's outcomes (required when the status is `done`), and it passes the output schema.
  - The output schema is that of the task's TaskSpec in the live catalog snapshot (`controllers.ResultSpec`); a TaskSpec that left the catalog checks the outcomes only. `getTaskOutputSchema` serves the same TaskSpec's schema to the agent, so its repair turn checks what `complete` checks (AGT-S1-T02b, contracts.md §HTTP API).
  - An invalid result fails the task with `invalid-result`. It isn't stored as the run's Result but as an `invalid-result` progress event. A valid result with status `failed` fails the task with `failed`, but its run is `completed`, with the Result stored.
  - `run.result` is the Result's JSON with the `data` fields mirrored at the top level (catalog-poc: `run.result.plan`).
  - The event is `factory/run/<run>`, with facts `run{id, spec, outcome, status, inputs, result, agent, harness{name, model}, reason?}`.
- **Counters.** A counted run increments the counter once, right after the run is marked ended. A retry that finds the run already ended skips the count, so the worst case is an under-count, never a double count.
- **Timeout.** The task is requeued for `StartedAt + maxWallClock + 2m`, then fails with `timeout` (a Cancelling task becomes Cancelled). Revoking the lease is RT-S2-T02's: the scheduler sees the task leave Leased/Running.
- **Cancel.** A Cancelling task without an agent is Cancelled at once, with no run event. With an agent, `CancelRequested` is true until `AckCancel`, which cancels the task, marks the run `cancelled` and emits `factory.run.failed{status: cancelled}`.
- **Abandon.** `throttled` returns the task to Pending (`agent-throttled`) without an attempt and marks the run abandoned. `agent-error` maps to `infra-failure` and `shutdown` to `agent-lost`: retried (Pending, attempts + 1) while the queue's retry policy allows, else Failed with that reason and `factory.run.failed`. Lease expiry stays the scheduler's; the run controller closes the open run of a task that went back to Pending (`lost`) or that something else failed (and emits `factory.run.failed`).
- **Work-item controller.** One key per item.
  - Projection: written when its digest changed (state, counters, links; no labels, since none are defined yet).
  - Projection: under the item's lock, on the item read again there, when a connected link's last projection (a per-process cache) differs.
  - Resync: when due (the shortest Provider `resync.every`, default 10 m). The baselines are stored, one `LinkObservations` record per item (`{digests: {"<provider>/<ref>": sha256}}`, written only when a digest changes or a link is added or removed, by a create or a compare-and-swap). An item's first observation is its baseline and emits nothing; after that, a changed observation (ignoring `updatedAt` and projections) emits `factory.workitem.resynced` with key `resync/<wi>/<digest>` and facts `resync.changed[]`, then the new baselines are stored. A new leader, or the same one after a restart, compares with the last baselines any leader stored. Its first resync of an item that has some is spread over the interval (`WorkItemOptions.Jitter`, uniform), so it doesn't observe every open item at once. The record goes when its item is deleted (retired, or found gone), a removed link's entry at the next resync, and the leader's sweep deletes the ones whose item no longer exists (`SweepObservations`).
  - Retention, in the same pass: an item whose links are all closed, merged or gone, with no active task and whose last activity (creation, decisions, tasks, run ends) is older than the retention, is deleted under its lock after a re-check.
- **No rebuild.** The start-up rebuild from markers (`Rebuild`) is gone ([P3 §No rebuild from markers](../../../proposals/P3-dispatcher-state-in-object-storage.md#no-rebuild-from-markers)): with a durable store the stored items are the authority, and an event handled wrongly is replayed (`POST /events/{id}/replay`). The markers stay, for people to read.
