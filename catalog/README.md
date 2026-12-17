# The reference catalog

This directory is the factory's **reference catalog**: the factory's own tests and fixtures use it, and it is the example to copy when you start a catalog of your own. No dispatcher deploys it: `factory serve` has no default catalog and needs `--catalog-repo` or `--catalog-dir`.

Its prod RuleSets (`rulesets/poc-*.yaml`) name compliance-framework repositories as examples, and its Providers carry placeholder App IDs. Don't point a dispatcher with real GitHub Apps at it: copy it first.

## Read and edit the catalog

A pipeline flows **event → rule → TaskSpec → outcome → rule**. An event (a GitHub webhook, or `factory.run.completed` when a task ends) starts every rule whose `on` lists it; a rule whose `where` passes runs its actions, and a `dispatch` starts a TaskSpec; when that task ends, its outcome is a `factory.run.completed` event, which the next rule picks up by checking `run.spec` and `run.outcome` in its `where`. Rules run in priority order (highest first); a `final` rule stops the ones after it, and `closed-gate` stops everything on a closed work item. Work-item state (`set:`) is what carries a pipeline from one step to the next.

A rule with `on: ["*"]` listens on every event type, minus those in its `except` list; `closed-gate` uses it so a new event type is gated without editing it. The wildcard only joins event types some rule names explicitly in its `on`: it never makes the factory take in or evaluate an event on its own.

- **See it:** the web UI's Catalog view draws each RuleSet as a flowchart, with its rules in evaluation order (grey: another RuleSet's rules that apply to the same work items) and its state machine; `factory catalog describe --catalog catalog` prints the same as markdown (Mermaid) or JSON. `factory catalog reference [rule|cel|codes|…]` (and the Catalog view's Reference) lists every field, CEL variable and function, and validation code. The Catalog view also edits a Rule, RuleSet or TaskSpec in a form next to its YAML, which you copy into this directory.
- **Add or change a rule safely:**
  1. Name the RuleSet's state keys in `stateKeys` and their values in `stateValues`: `factory validate` then fails on a typo in a `set:` or a `where` (`CAT1002`), as it does on a `run.spec` that isn't a TaskSpec (`CAT605`) or a `run.outcome` the TaskSpec can't end in (`CAT606`).
  2. Add a case under `testdata/`: `factory rules fixture --server <dispatcher> --event <id> --name <case>` saves a real event, with its work item as the rules read it, and writes the goldens; or write one (an event, the work item, `expected.json`; `factory rules test --catalog catalog --update` writes the goldens, then read the diff). `expected.json` lists the rules that fired (or errored, or were stopped by a final rule) and every decision, not the rules that didn't match; `--update --full` writes every candidate instead.
  3. Run `make catalog`: it validates and replays every case, and fails on a rule no case fires (`--coverage`). Check in the Catalog view (or `factory catalog describe`) that the flowchart shows what you meant.

### Scenarios: a whole flow in one case

A case can be a sequence of steps on one work item instead of one event. Its directory holds `workitem.json` (the work item before the first step) and `steps/NN-<name>/`, run in name order. A step is an `event.json`, or a `run.json` that ends a run a step before dispatched:

```json
{ "spec": "docs-review", "outcome": "changes-requested", "result": { "findings": { "posted": 1, "blocking": true }, "prs": [] } }
```

The run gets the dispatch's TaskSpec and inputs; `spec` can be left out when one dispatch waits for its run. Each step has its own `expected.json` (and `rendered/`, `rails.json`), and the state carries from one step to the next: the decisions' `set`s, as the engine applies them, one run counted per dispatch (`item.count`), and each `run.json` step's run in `item.runs` and `item.lastRun`, from that step on (the step's own rules see it, as the dispatcher's view holds the run completing). Links and PR observations stay as `workitem.json` has them. `factory rules test` runs the steps in order and reports the first step that differs. [`testdata/docs-epic-walk`](testdata/docs-epic-walk) walks the docs epic end to end: opened, plan, build the stack, review with changes requested, fix, approved, merge, closed, then a late run the closed gate stops.

## What is checked

- `make catalog` (part of `make reviewable`, so CI) runs `factory validate --dir catalog` (the schema and the cross-references) and `factory rules test --catalog catalog --coverage`: each case under `testdata/` replays its event against the rules and compares the decisions with `expected.json`, renders the prompts and Templates its decisions use against the goldens in `rendered/`, and checks a `factory.run.completed` case's run result against its TaskSpec's output schema; `--coverage` fails on a selected rule no case fires and warns about a prompt or Template no case renders. `go run ./cmd/factory rules test --catalog catalog --update` rewrites the goldens.
- `catalog_test.go` (`make test`) pins what the reference itself promises: every object is there, the dev RuleSets never target `compliance-framework/docs`, every prompt and Template renders, the result schemas accept what the skills write, and untrusted text in the fixtures stays fenced.

## Start a catalog of your own

1. Copy this directory into a repository of yours (as `catalog/`, or set `--catalog-path`). Leave `catalog_test.go` behind: it tests the reference, and it needs this repository's Go module.
2. Set the real App IDs in `providers/*.yaml`, and the RuleSets' scopes and targets to your repositories.
3. In that repository's CI, with a pinned `factory` release (the `factory-<os>-<arch>` assets, `deploy/poc/README.md` §12), run `factory validate --dir catalog` and `factory rules test --catalog catalog --coverage`.
4. Start the dispatcher on it: `factory serve --catalog-repo https://github.com/<owner>/<repo>`, plus `--catalog-app-id <App ID> --catalog-app-key-ref <name>/<key>` when the repository is private (`deploy/poc/README.md` §4).
