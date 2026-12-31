# LLD — Catalog loading and validation (CORE)

> Workstream: [CORE](../../definitions.md#core-dispatcher-core) · Task: CORE-S1-T03 · Package: `internal/catalog` (pure) · CLI: `factory validate`

## Snapshot

```go
type Catalog struct {
    SHA        string                         // git commit, or "dir:<hash>" for local dirs
    Providers  map[string]*v1alpha1.Provider
    Groups     map[string]*v1alpha1.Group
    Templates  map[string]*v1alpha1.Template
    Rules      map[string]*v1alpha1.Rule      // standalone + inline (name-qualified "ruleset/rule" for inline)
    RuleSets   map[string]*CompiledRuleSet    // effective rules after selection/exclude/overrides/defaults
    TaskSpecs  map[string]*CompiledTaskSpec   // with digest, compiled "=" fields, input schema; workspace.environmentRef resolved
    Environments map[string]*v1alpha1.Environment // shared workspace environments (CAT-D-4)
    Queues     map[string]*v1alpha1.Queue
    Pools      map[string]*v1alpha1.Pool
    Programs   cel.ProgramIndex               // compiled where/"=" programs
    Sources    map[ObjectKey]SourcePos        // file:line for every object (errors, UI)
    Assets     Assets                         // prompts (parsed templates) and result schemas (compiled, plus their raw bytes), keyed by relative path
    Files      map[string][]byte              // every file outside testdata/, as written (comments included): the UI's object source, and what drafts overlay (CAT-T1-2)
}
```

A `CompiledTaskSpec` keeps its output schema compiled (`OutputSchema`) and as one self-contained document (`OutputSchemaDocument`, AGT-S1-T02b): the file's raw bytes, or, when it `$ref`s other catalog schemas, a compound document embedding them by their catalog `$id`. The API serves that document to agents (`getTaskOutputSchema`), so they validate with exactly what the dispatcher compiled.

Immutable after `Load`; the runtime swaps pointers atomically.

```go
type CompiledRuleSet struct {
    Spec      *v1alpha1.RuleSet
    Providers []string                       // provider instances matched by spec.providerSelector
    Scope     CompiledScope                  // compiled globs for repos/exclude/channels
    Rules     []*EffectiveRule               // ordered by priority desc, then name
    Order     int                            // spec.order: breaks priority ties between RuleSets
}
type EffectiveRule struct {
    Name      string                         // rule name
    Rule      *v1alpha1.Rule                 // after {{ params }} substitution with this RuleSet's params
    Phase     v1alpha1.Phase                 // spec.phase, or the phase whose band holds the priority
    Priority  int                            // what the engine orders by: spec.priority, or the phase's default
    Params    map[string]any                 // rule params ← ruleset defaults ← ruleset overrides[rule]
    Where     *cel.Program
    Actions   []CompiledAction               // "=" leaves pre-compiled
    Providers []string                       // ruleset providers ∩ rule.providerSelector (or ["factory"] for factory-only rules)
}
```

## Loading

```go
func LoadDir(fsys fs.FS, opts Options) (*Catalog, []Error)
func LoadGit(ctx context.Context, repoURL, ref string, opts Options) (*Catalog, []Error) // shallow clone to temp, then LoadDir
type Options struct { Capabilities []v1alpha1.AdapterCapabilities; KnownModels map[string][]string; Strict bool }
```

1. **Object discovery:** walk every `*.yaml`/`*.yml` file **except** under `prompts/`, `schemas/` and `testdata/` (directory names are otherwise conventions; **kind** decides). **Assets** are loaded separately and never decoded as objects: `prompts/**` → `Catalog.Assets.Prompts` (raw templates, parsed with `text/template` at load), `schemas/**/*.json` → `Catalog.Assets.Schemas` (compiled JSON Schemas). A YAML document without `apiVersion`/`kind` outside those dirs is error `CAT002`.
2. Split multi-document YAML; decode **strictly** with `v1alpha1.Decode` (YAML 1.2, unknown fields are errors) into the kind's type; record `file:line` per document.
3. Duplicate `(kind, name)` → error `CAT001`.

## Validation phases (all errors collected, not fail-fast)

| # | Phase | Checks | Code |
|---|---|---|---|
| 1 | Schema | JSON Schema validation of each document (from `schemas/`), and the types' own rules (a rule's `priority` inside its `phase`'s band) | `CAT100` |
| 2 | References | Rule→TaskSpec/Queue/Template/Group; Queue→Pool; RuleSet refs/exclude/overrides name existing rules; Trust/Group→Provider; TaskSpec→prompt/output schema files exist; TaskSpec `workspace.environmentRef`→Environment (`CAT210`), resolved first: the compiled TaskSpec gets a copy of the Environment's spec as `workspace.environment`, the ref cleared, so it, its digest and its Tasks are what the inline environment gives, and it is validated again (`versions.input` must name one of its inputs, `CAT100`) | `CAT200`–`CAT210` |
| 3 | Selection | RuleSet providerSelector matches ≥1 Provider; rule selector matches ≥1 rule; a rule's `providerSelector` intersects the RuleSet's providers unless `on` is all `factory.*` | `CAT300`–`CAT303` |
| 4 | Event vocabulary | every `on` type is emittable by the effective providers' types (`v1alpha1` map); `factory.*` only from the built-in provider; `schedule` only with `factory.schedule.tick`; `"*"` stands alone in `on`, and `except` comes only with it | `CAT400`–`CAT403` |
| 5 | Params | overrides/defaults keys are declared `params` of the rule (defaults ignored when undeclared); `{{ params.x }}` references declared params | `CAT500`–`CAT502` |
| 6 | CEL | each rule's `vars` compile and use no `vars`; `where` (vars expanded) compiles to bool; every `=` leaf (vars expanded) compiles; field allow-list check; cost estimate under limit; `now` without a schedule (warning); a where's `run.spec` comparisons name TaskSpecs, and its `run.outcome` comparisons name outcomes of the TaskSpecs `run.spec` is pinned to in the same conjunct, or else of any TaskSpec (a warning when some TaskSpec declares no outcomes) | `CAT600`–`CAT606` |
| 7 | Dispatch | `inputs` keys ⊆ TaskSpec `inputs`; required inputs provided (literal or `=`); literal types/enums valid; `requires` merge valid | `CAT700`–`CAT703` |
| 8 | Harness | request patterns compile; request ⊆ TaskSpec constraint (via `patterns.Subsumes` with `KnownModels`); effort values ∈ normalised set; adapter capability features required by TaskSpec exist; no duplicate harness names in a TaskSpec's `harness.allowed`; a TaskSpec without `harness.allowed` gets one constraint derived from `harness.default` (same harness, its `model` and `reasoningEffort` patterns, `*` when unset), and one with neither is an error | `CAT800`–`CAT805` |
| 9 | Effects | every op in TaskSpec `effects.allow` is a known op; `effect` actions' ops are in the vocabulary; review ops only with `identity: reviewer`; `push-branch`/`stack.*` only with a `rw` workspace repo | `CAT900`–`CAT903` |
| 10 | State | `set` keys ∈ RuleSet `stateKeys` when declared; `item.state.<k>` references in `where` ∈ `stateKeys` (warning); `stateValues` keys ∈ `stateKeys` when declared; for a key with `stateValues`, `set` literals and where comparisons (`==`, `!=`, `in`) use one of them (error); a `set` expression is read through its conditionals (`c ? a : b`, nested; `cel.Program.Results`): each string literal it can write is declared (error), and when it can write `run.outcome`, an outcome of the TaskSpecs its where pins `run.spec` to (or else of every TaskSpec the RuleSet dispatches) that isn't declared is a warning | `CAT1000`–`CAT1003` |
| 11 | Workspace | at most one `rw` repo per TaskSpec; `=` refs only reference `inputs`/`task` | `CAT1100`–`CAT1101` |
| 12 | Overlap and gate scope | two RuleSets select the same rule with overlapping scope for the same providers (warning). An `exclude` drops the overlap only when it certainly keeps the scopes apart: every pair of repo globs whose texts match has a glob the other scope's `exclude` covers (`patterns.Covers`, [patterns.md](patterns.md#validation-helpers-used-by-catalog-validation)), every other pair is covered too or disjoint (`patterns.Disjoint`), and the scopes can't both hold a channel, which no `exclude` takes out; when it isn't certain, the warning stays. The check compares single objects: a work item linked to repos in two disjoint scopes still gets both RuleSets on `factory.*` events; when the catalog has a gate (a `final` rule on `["*"]`, e.g. `closed-gate`), every repo a RuleSet's scope matches is in the scope of a RuleSet that selects a gate, for each of its providers (error: else its work items get no gate). Scopes compare as written: a glob is covered by a glob or literal that matches its text, or by a scope with no repos; excludes count, channel-only scopes are skipped; two overlapping RuleSets with the same `order` have different rules at the same priority on a common event type, where one is final or sets a state key the other's where reads, so only the RuleSet names order them (warning) | `CAT1200`, `CAT1201`, `CAT1202` |

```go
type Error struct { Code, Message string; File string; Line int; Field string /* spec.actions[0].set.review */; Object ObjectKey; Severity Severity /* error|warning */ }
```

Each code's phase, severities (error, warning, or either by case), meaning and fix are in `codeDocs` next to the constants (`catalog.Codes()`, the reference's codes); `TestCodeDocs` fails on a constant without an entry.

**Static reading of a where (CAT-T1-2).** The run and state-value checks, and the pipelines below, read a where with `cel.Program.Clauses()`: the expression as a disjunction of conjunctions (through `&&`, `||` and parentheses, at most 64 clauses), keeping each comparison of a field with literals (`run.spec == 'x'`, `run.outcome in [...]`, `item.state.k != 'v'`, `has(...)`, `!has(...)`, `item.count('spec') < N`). A test it can't read (a macro over a list, a negated group, arithmetic, a comparison of two fields) is left out of its clause, so a clause accepts at least what the where does: a field it doesn't constrain reads as "any", and the checks only fail what is definitely wrong.

## Pipelines (CAT-T1-2)

`catalog.Pipelines(c)` reads each RuleSet as a pipeline, in the API's `CatalogPipeline` shape: its effective rules, with those of its base RuleSets (another RuleSet sharing a provider that selects a gate, a final rule on every event, and whose scope covers each of its repos as `CAT1201` reads them; each rule marked `from` its RuleSet, each rule once: its own, else the first base's by order, then name), and `alsoEvaluated[{ruleSet, rules}]`, one entry for each other RuleSet whose providers and scope overlap (as `CAT1200` reads them), a flow of its own, not drawn rule by rule, in the engine's evaluation order (`catalog.CompareEvaluation`, the function the engine sorts its candidates with: phase and priority, RuleSet `order`, RuleSet name, rule name) (on/except, where, phase, priority, final, `gate` = final with no actions, params after the merge, each action with a one-line summary, loop caps `item.count('<spec>') < N`), the TaskSpecs the rules dispatch or pin `run.spec` to (with their outcomes), the edges, and the state machine, of its own rules only (each key: declared in `stateKeys`, its `stateValues`, the rules that write it, with the values a write can produce, and the where comparisons that read it). Edges are `trigger` (event → rule; a wildcard rule's from `event:*`), `dispatch` (rule → TaskSpec) and `outcome` (TaskSpec → a `factory.run.completed` rule): per clause, from each TaskSpec `run.spec` is pinned to, with the outcomes `run.outcome` is pinned to (none = any outcome); with only the outcome pinned, from every TaskSpec of the pipeline that can end in it; with neither, from the event (`any run`). Nothing is guessed. Labels carry the outcomes, the target rule's caps and the run inputs a clause pins (`changes-requested (while docs-review < 3) [target=stack]`).

`factory catalog describe --catalog <dir> [--format markdown|json] [--out FILE]` prints them: markdown is, per RuleSet, a Mermaid flowchart (events as stadiums, rules as boxes, final rules as hexagons, TaskSpecs as subroutines; labels quoted, `"`, `<` and `>` as entity codes), the rule table in evaluation order (with each rule's phase and priority) and the state table. A base RuleSet's rules are grey and dotted (`classDef applied`), with dotted edges, and the rule table's *From* column names their RuleSet; an "Also evaluated here" line under the drawing lists the other overlapping RuleSets with their rule counts. The header names no Makefile ("regenerate it"), and links the catalog README's `#read-and-edit-the-catalog` section only when `<dir>/README.md` has that heading. No catalog commits its output (no `PIPELINES.md`, no staleness check): the web UI's Catalog view draws the same pipelines from the live catalog. A test describes the reference catalog and checks the flowcharts' syntax line by line, the grey rules' `class` line included.

## Reference (CAT-B-3)

`catalog.BuildReference()` is the catalog language as the binary knows it, in the API's `CatalogReference` shape: each config kind with its fields depth first (path with `[]` for a list's items and `*` for a map's values, JSON type or alternatives, required, enum, default, description), read from the generated JSON Schemas, whose descriptions are the v1alpha1 doc comments (`docgen`); the phases and their bands (`v1alpha1.PhaseBand`, the constants' comments); the CEL environment (`cel.Env.Reference`: variables with the allow-list's fields, and every function and macro with its overloads read from the environment's declarations; only the one-line descriptions are written there); and every code (`catalog.Codes`, the `codeDocs` table next to the constants: phase, severities, meaning, fix). Tests fail when a kind, field, phase, CEL function or code lacks a description, and keep `api/examples/getCatalogReference.json` equal to it (`-update`). `GET /catalog/reference` serves it (built once per process); `factory catalog reference [kind|phases|cel|codes|CATnnn] [-o text|json]` prints it offline.

## `factory validate`

```text
factory validate [--dir catalog] [--git URL --ref REF] [--capabilities caps.json] [--known-models models.json] [--format text|json]
```

- Exit `0` no errors (warnings allowed), `1` errors, `2` usage/IO.
- Text output: `catalog/rules/release-docs/docs-on-release-train.yaml:7: CAT700 dispatch.inputs.train: required input missing`.
- Default capabilities/known models are embedded (from AGT adapters' static descriptors); flags override.

## Tests

- `testdata/poc/` = the [10](../../../10-poc.md) catalog → zero errors.
- One failing fixture per code above with golden error output.
- Determinism: loading the same tree twice yields equal `SHA` (dir hash over sorted file contents).
