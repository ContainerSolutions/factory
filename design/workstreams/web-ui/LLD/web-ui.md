# LLD — Factory web UI (WEB)

> Workstream: [WEB](../../definitions.md#web-web-ui) · Tasks: WEB-S0-T01, WEB-S1-T01…T04 · Directory: `web/` only
> Design: [02 §Factory UI](../../../02-architecture.md#factory-ui) · Contract: [contracts.md §HTTP API](../../foundation/LLD/contracts.md#http-api)

## Stack and layout

Matches `compliance-framework/ui` conventions (read its `AGENTS.md`), so `ccf-review`'s `vue-app` pack applies unchanged.

| Concern | Choice |
|---|---|
| Framework | Vue 3.5 + TypeScript (strict), `<script setup>` |
| Build | Vite 6; `build.outDir = ../internal/webui/dist`, `emptyOutDir: true`; `base: '/'` |
| UI kit | PrimeVue 4 **unstyled** via Volt wrappers (vendored in `src/volt/`, same as `ui`) + Tailwind v4 |
| State / routing | Pinia, Vue Router (history mode; server has SPA fallback) |
| API client | `openapi-typescript` → `src/api/schema.d.ts` (generated from `../api/openapi.yaml`, `npm run gen:api`, CI checks freshness) + `openapi-fetch` client in `src/api/client.ts` (cookie session, `credentials: 'same-origin'`) |
| Live data | `EventSource` on `/api/v1/stream` (composable `useStream(topics)`, auto-reconnect with `Last-Event-ID`) |
| Mocks | MSW handlers in `src/mocks/` built from `../api/examples/*.json` + an SSE mock emitter; `npm run dev:mock` |
| Tests | Vitest + Vue Test Utils (co-located `*.spec.ts`), Playwright e2e over MSW (`e2e/`) |
| Catalog YAML | `yaml` (eemeli) for the catalog editor only: it parses a file into a document that keeps comments and styles, so a form edit changes the one field and the rest of the file stays as written (CAT-T1-4) |
| Quality | ESLint (same config as `ui`), Prettier (`package.json` key, same as `ui`), `vue-tsc --noEmit`; `npm run reviewable` = format check + type-check + lint + unit |

```text
web/
├── package.json  .nvmrc  vite.config.ts  vitest.config.ts  playwright.config.ts  eslint.config.js  tsconfig*.json
├── index.html
└── src/
    ├── main.ts  App.vue  router/index.ts
    ├── api/            # schema.d.ts (generated), client.ts, stream.ts
    ├── stores/         # session.ts, workitems.ts, runs.ts, pools.ts, catalog.ts
    ├── composables/    # useStream, usePolling, useConfirm
    ├── views/          # BoardView, WorkItemView, RunView, PoolsView, CatalogView, LoginView, NotFoundView
    ├── components/     # workitem/, run/, pools/, catalog/, shared/ (PageHeader, StatusPill, TimeAgo, JsonViewer, DecisionWhy)
    ├── volt/           # vendored Volt wrappers (not linted, same rule as ui)
    └── mocks/          # MSW handlers + fixtures
```

## Views

| Route | View | Data | Live |
|---|---|---|---|
| `/` | **Board** — columns by derived state (`needs-human` lane first, then Running, Waiting, Done last 7 d); filters: RuleSet, provider, repo, TaskSpec | `GET /workitems?…` | `workitems` topic |
| `/workitems/:id` | **Work item** — header (links across providers, state keys, counters), **timeline** (events, decisions, tasks, runs, effects merged by time), **DecisionWhy** drawer per decision: RuleSet, rule, `where` inputs (JSON), rail verdict, catalog SHA | `GET /workitems/{id}` | `workitems/{id}` |
| `/runs/:id` | **Run** — progress stream, transcript viewer (lazy, collapsible turns), effective harness config, usage, effects (linked), agent + owner, Result JSON | `GET /runs/{id}` | `runs/{id}` |
| `/pools` | **Queues and pools** — per queue: depth, running, pending with reasons (`budget`, `no-capable-agent`, `agent-throttled`, `harness-unavailable`, `lending`); per agent: owner, capabilities, **lending**, phase, throttle window, today's runs/tokens, and its harnesses in offer order (the dispatcher takes the first available), each with its throttle window and today's runs/tokens/USD and the week's plan share ("no plan data" when a cap is set but the harness reported none this window: a share whose `resetsAt` has passed counts as none, as the dispatcher counts it), against its `quota` when one is set | `GET /queues`, `GET /pools`, `GET /agents` | `agents`, `tasks` |
| `/catalog` | **Catalog** — SHA + status; **Pipelines** tab first, with **New pipeline**: a wizard (provider and repos; the base RuleSets with a gate whose scope already covers them and the rules they bring, the packs to select and the order; the RuleSet's name and its first rule, an act rule with its provider family's `providerSelector` dispatching a picked TaskSpec or a new one based on another with an Environment ref; review) that makes the files as drafts — with, when no base covers the repos, the first base's file with them added to its `scope.repos` (spliced in, its comments kept) — validates them together (`POST /catalog/validate`), draws the pipeline, offers Copy per file with its path, and a starter fixture (`event.json`, `workitem.json`, the decisions a dry run with the drafts gives, and `factory rules test --catalog catalog --fixtures catalog/<case> --update`, which writes that case's golden only) — it writes nothing; per RuleSet, its flow drawn in SVG (events → rules → TaskSpecs → outcomes → rules; layered left to right, loops dashed below; no graph library; each rule box labelled with its phase above it, like `final`; its base RuleSets' rules, `from` in `listCatalogPipelines`, pale and dotted with grey labels (a borrowed gate keeps its amber stroke, dotted), their RuleSet on hover and in the rule table's *From* column, and the other overlapping RuleSets (`alsoEvaluated`) as one dashed pill each under the drawing ("Also evaluated here: ccf-triage (5 rules)"); a legend under the drawing: pill event, box rule, amber box final rule (gate), double box TaskSpec, solid arrow, amber dashed loop back, `(while x < N)` loop cap, grey dotted edge to or from another RuleSet's rule, grey applied from another RuleSet, amber dotted gate applied from another RuleSet), the flow as text, its rules in evaluation order, each with its phase (gate, record, act, notify) and the priority it's ordered by, and its state keys with allowed values, writers and readers; then providers (health), RuleSets → selected rules (with params after overrides), TaskSpecs, the shared Environments TaskSpecs name with `workspace.environmentRef` (read-only), queues, pools; **Reference** tab (`GET /catalog/reference`, searchable: each kind's fields, the phases, the CEL variables and functions, the validation codes; `?tab=reference&ref=Rule:spec.on` marks one entry); **editor** (Edit on a Rule, RuleSet or TaskSpec tab, and New rule): a form over the common fields (a Rule's `phase` a gate/record/act/notify dropdown) next to the whole file's YAML, either side updating the other (a form edit rewrites only the lines it changes); a "?" on each field opens its entry of the catalog reference; a field that names another object is a picker of the loaded catalog's names (free text still allowed): a Rule's `ruleSet`, a RuleSet's rules by name and excluded rules, a TaskSpec's `workspace.environmentRef`, and `on`/`except` from the event types (the reference's, `*` included); a Rule's helpers add an action (dispatch with TaskSpec and Queue, set, notify with Template, Group and via Provider, cancel) and a where condition on a state key (`has(item.state.k) && item.state.k == 'v'`, the where before it in parentheses when it has a top-level `||` or `?:`), the keys and values from its RuleSets' `stateKeys`/`stateValues`; a reference the catalog doesn't hold shows the code validate would give (`CAT200`–`CAT210`, `CAT100` for an event type) before Validate; Validate sends the file as a draft and shows the diagnostics on their fields (each code opens what it means and how to fix it) and the pipelines with it; **Try it** evaluates a picked or pasted event with the loaded catalog and with the draft (`POST /catalog/dry-run` without and with `drafts`), side by side, listing what changes (decisions added, removed or changed, state keys, or only the rules' order) and highlighting the changed decisions; the catalog's fixtures replay offline (`factory rules test --catalog … --base-catalog ../main/catalog`, with `git worktree add ../main main` for the base, shown with a copy button: the dispatcher's snapshot holds no `testdata/`); Copy YAML copies the file to commit — the dispatcher never writes the catalog; **dry-run** panel (paste/pick a recorded event → `POST /catalog/dry-run` → Evaluation rendered with DecisionWhy) | `GET /catalog…`, `GET /catalog/pipelines`, `GET /catalog/file` (an object's file), `GET /catalog/reference`, `POST /catalog/validate` | — |
| `/login` | GitHub sign-in button → `/api/v1/auth/login` | `GET /auth/me` | — |

## Controls (WEB-S1-T04)

All go through `POST /commands`, behind a confirm dialog that shows the exact command JSON, visible only to `me.isAdmin`:

| Control | Where | Command |
|---|---|---|
| Pause / resume (global, provider, queue, work item) | header menu, pools view, work item | `{type: pause\|resume, target: {scope, name}}` |
| Cancel run | run view | `{type: cancel, target: {task}}` |
| Re-dispatch (optionally another harness/model, and guidance for the new run) | run view; `/runs/:id?redispatch=1` (the link in a notification) opens its form on load | `{type: redispatch, target: {task}, args: {harness, guidance}}` |
| Resync catalog | catalog view | `{type: resync-catalog}` |

## Auth and session

- On load `GET /auth/me`: `401` → router redirects to `/login`; `{login, isAdmin}` stored in `session` store. The redirect carries the full path and query as `returnTo`, through the OAuth round trip, so a deep link such as `/runs/:id?redispatch=1` survives sign-in.
- Read-only for org members; controls hidden and the command buttons disabled when `!isAdmin` (server enforces anyway).

## Non-functional

- Lists paginate (cursor) and virtualise beyond 200 rows.
- Untrusted text (issue bodies in context previews, transcripts) rendered as **text**, never `v-html`; markdown rendering only through a sanitising renderer for Templates previews.
- Accessibility: keyboard navigation for board and dialogs; colour is never the only status signal (pill text).
- Bundle budget: < 500 KB gzipped initial JS.

## Tests

- Unit: every component with props/state variants; stores with MSW.
- SSE: mocked EventSource emitting progress, reconnect with backfill.
- e2e (Playwright, MSW): board → work item → DecisionWhy; run live progress; admin control sends the right body; non-admin sees no controls.
