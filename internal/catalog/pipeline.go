package catalog

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/cel"
	"github.com/ContainerSolutions/factory/internal/patterns"
)

// Pipeline is one RuleSet read as a pipeline (the API's CatalogPipeline): its rules, with the
// rules of the RuleSets whose scope and providers overlap its own (From), in evaluation order, the TaskSpecs they dispatch or read the runs of, the edges between them
// and its state machine. Edges come from a static reading of the wheres (cel.Program.Clauses):
// a run edge the reading can't narrow to a TaskSpec is drawn from every TaskSpec (AnyRun),
// never guessed. Events start at their provider's node, runs at the TaskSpec that ran; gates
// have no edges.
type Pipeline struct {
	RuleSet   string             `json:"ruleSet"`
	File      string             `json:"file,omitzero"`
	Events    []string           `json:"events"`
	Providers []PipelineProvider `json:"providers"`
	Gates     []PipelineGate     `json:"gates"`
	Rules     []PipelineRule     `json:"rules"`
	TaskSpecs []PipelineTaskSpec `json:"taskSpecs"`
	Edges     []PipelineEdge     `json:"edges"`
	State     []PipelineStateKey `json:"state"`
	// AlsoEvaluated are the other RuleSets whose providers and scope overlap this one's and
	// that aren't its base: one entry each, not drawn rule by rule.
	AlsoEvaluated []PipelineAlsoEvaluated `json:"alsoEvaluated,omitempty"`
}

// PipelineProvider is a provider node: a provider type, the RuleSet's Providers of that type
// and the events the rules listen on from it ("*" last for a wildcard rule).
type PipelineProvider struct {
	Type   string   `json:"type"`
	Names  []string `json:"names"`
	Events []string `json:"events"`
}

// PipelineGate is a gate rule (final, no actions, on every event): drawn as a line above the
// flow, not as a node.
type PipelineGate struct {
	Name  string `json:"name"`
	From  string `json:"from,omitzero"`
	Where string `json:"where,omitzero"`
	// Except are the event types the gate does not stop, sorted.
	Except []string `json:"except,omitzero"`
}

// PipelineAlsoEvaluated is another flow RuleSet the engine evaluates on a pipeline's events.
type PipelineAlsoEvaluated struct {
	RuleSet string `json:"ruleSet"`
	Rules   int    `json:"rules"`
}

// PipelineRule is one effective rule.
type PipelineRule struct {
	Name   string   `json:"name"`
	Pack   string   `json:"pack,omitzero"`
	File   string   `json:"file,omitzero"`
	Line   int      `json:"line,omitzero"`
	On     []string `json:"on"`
	Except []string `json:"except,omitzero"`
	Where  string   `json:"where,omitzero"`
	// Phase is the rule's phase, or the phase whose band holds its priority.
	Phase    v1alpha1.Phase `json:"phase"`
	Priority int            `json:"priority"`
	Final    bool           `json:"final"`
	// Gate is a final rule with no actions: it only stops the rules after it.
	Gate    bool             `json:"gate"`
	Params  map[string]any   `json:"params,omitzero"`
	Actions []PipelineAction `json:"actions"`
	Caps    []LoopCap        `json:"caps,omitzero"`
	// From is the RuleSet of a rule another RuleSet selects whose scope and providers overlap
	// the pipeline's: the engine evaluates it on the same work items. Empty for its own rules.
	From string `json:"from,omitzero"`
}

// PipelineAction is one action with the fields a reader needs.
type PipelineAction struct {
	Type     string         `json:"type"`
	Summary  string         `json:"summary"`
	TaskSpec string         `json:"taskSpec,omitzero"`
	Queue    string         `json:"queue,omitzero"`
	Inputs   map[string]any `json:"inputs,omitzero"`
	Set      map[string]any `json:"set,omitzero"`
	Template string         `json:"template,omitzero"`
	Op       string         `json:"op,omitzero"`
}

// LoopCap is a where's item.count('<TaskSpec>') < Max: the rule fires while the work item has
// fewer than Max runs of TaskSpec.
type LoopCap struct {
	TaskSpec string `json:"taskSpec"`
	Max      int64  `json:"max"`
}

// PipelineTaskSpec is a TaskSpec, what a reader hovering it needs, and its declared outcomes.
type PipelineTaskSpec struct {
	Name        string `json:"name"`
	File        string `json:"file,omitzero"`
	Description string `json:"description,omitzero"`
	// Harness is the harness in one line: the default, else the allowed harnesses.
	Harness string `json:"harness,omitzero"`
	// Environment is the shared Environment the TaskSpec names; empty when inline or none.
	Environment string   `json:"environment,omitzero"`
	Outcomes    []string `json:"outcomes"`
}

// Edge kinds.
const (
	EdgeTrigger  = "trigger"  // provider → rule
	EdgeDispatch = "dispatch" // rule → TaskSpec
	EdgeOutcome  = "outcome"  // TaskSpec → a rule whose where reads its runs
)

// PipelineEdge is one edge between nodes "provider:<type>", "rule:<name>" and
// "taskspec:<name>".
type PipelineEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
	// Events are the event types the edge stands for, in vocabulary order ("*" for a
	// wildcard rule's): a trigger's events of its provider, an outcome edge's run events.
	Events []string `json:"events"`
	// Outcomes are an outcome edge's outcomes of factory.run.completed; empty is any outcome.
	Outcomes []string `json:"outcomes,omitzero"`
	// AnyRun marks an outcome edge drawn because the rule reacts to a run of any TaskSpec: it
	// has one from every TaskSpec of the pipeline.
	AnyRun bool `json:"anyRun,omitzero"`
	// Label is the arrow's text (edgeLabel); Detail what it leaves out (caps, pinned inputs).
	Label  string `json:"label"`
	Detail string `json:"detail,omitzero"`
}

// PipelineStateKey is one state key: its declared values, who writes it and who reads it.
type PipelineStateKey struct {
	Key      string               `json:"key"`
	Declared bool                 `json:"declared"`
	Values   []string             `json:"values"`
	Writes   []PipelineStateWrite `json:"writes"`
	Reads    []PipelineStateRead  `json:"reads"`
}

// PipelineStateWrite is a rule's set of a key.
type PipelineStateWrite struct {
	Rule string `json:"rule"`
	// Value is as written: a literal (non-strings as JSON, the empty string as '') or "=CEL".
	Value string `json:"value"`
	// Values are what the write can produce, when known: the literal, or for =run.outcome
	// the outcomes of the runs the where reads.
	Values []string `json:"values,omitzero"`
}

// PipelineStateRead is a where's comparison of a key.
type PipelineStateRead struct {
	Rule   string   `json:"rule"`
	Op     string   `json:"op"`
	Values []string `json:"values,omitzero"`
}

// RuleRef is one rule as one RuleSet runs it: what the engine evaluates and a pipeline draws.
type RuleRef struct {
	Set   string // the RuleSet's name
	Order int    // the RuleSet's spec.order
	Rule  *EffectiveRule
}

// CompareEvaluation orders two rules as the rule engine evaluates them: phase and priority
// (the effective priority, highest first: a phase without a priority is its band's default),
// then RuleSet order (lowest first), then RuleSet name, then rule name. The engine
// (rules.Evaluate) and the pipelines sort with it, so a pipeline lists its rules, those of
// overlapping RuleSets included, in the order they run.
func CompareEvaluation(a, b RuleRef) int {
	return cmp.Or(
		cmp.Compare(b.Rule.Priority, a.Rule.Priority),
		cmp.Compare(a.Order, b.Order),
		cmp.Compare(a.Set, b.Set),
		cmp.Compare(a.Rule.Name, b.Rule.Name),
	)
}

// Node ids.
func providerNode(t v1alpha1.ProviderType) string { return "provider:" + string(t) }
func ruleNode(n string) string                    { return "rule:" + n }
func taskSpecNode(n string) string                { return "taskspec:" + n }

// Pipelines reads every RuleSet of c as a Pipeline, sorted by RuleSet name.
func Pipelines(c *Catalog) []Pipeline {
	if c == nil {
		return nil
	}
	out := make([]Pipeline, 0, len(c.RuleSets))
	for _, name := range sortedKeys(c.RuleSets) {
		out = append(out, pipeline(c, name, c.RuleSets[name]))
	}
	return out
}

// pipelineBuilder accumulates one pipeline.
type pipelineBuilder struct {
	c     *Catalog
	p     *Pipeline
	specs map[string]bool
	edges map[[3]string]int // (from, to, kind) → index in p.Edges
	// done are the edges that stand for factory.run.completed: their nil Outcomes are any.
	done  map[[3]string]bool
	state map[string]*PipelineStateKey
	// wild are the wildcard rules that aren't gates: an edge from every provider node, once
	// the providers are known.
	wild []PipelineEdge
}

// providerOrder is the order of the provider nodes.
var providerOrder = []v1alpha1.ProviderType{v1alpha1.ProviderTypeGitHub, v1alpha1.ProviderTypeSlack, v1alpha1.ProviderTypeFactory}

// pipelineRule is one rule drawn on a pipeline: its own, or another RuleSet's (from).
type pipelineRule struct {
	from string
	r    *EffectiveRule
}

// pipelineRules are the RuleSet's rules and those of its base RuleSets (isBase), each rule
// once (its own, else through the first base by order, then name, as the engine fires a rule
// through one RuleSet), in the engine's order (CompareEvaluation). The other RuleSets whose
// providers and scope overlap its own (scopesOverlap, as CAT1200 reads them) are flows of
// their own: they come back as one alsoEvaluated entry each, by order, then name.
func pipelineRules(c *Catalog, name string, rs *CompiledRuleSet) ([]pipelineRule, []PipelineAlsoEvaluated) {
	type entry struct {
		pipelineRule
		ref RuleRef
	}
	seen := map[string]bool{}
	var all []entry
	var also []PipelineAlsoEvaluated
	for _, r := range rs.Rules {
		seen[r.Name] = true
		all = append(all, entry{pipelineRule{r: r}, RuleRef{Set: name, Order: rs.Order, Rule: r}})
	}
	others := sortedKeys(c.RuleSets)
	slices.SortStableFunc(others, func(a, b string) int { return cmp.Compare(c.RuleSets[a].Order, c.RuleSets[b].Order) })
	for _, on := range others {
		o := c.RuleSets[on]
		if on == name || !intersects(rs.Providers, o.Providers) || !scopesOverlap(rs.Scope, o.Scope) {
			continue
		}
		if !isBase(rs, o) {
			also = append(also, PipelineAlsoEvaluated{RuleSet: on, Rules: len(o.Rules)})
			continue
		}
		for _, r := range o.Rules {
			if !seen[r.Name] {
				seen[r.Name] = true
				all = append(all, entry{pipelineRule{from: on, r: r}, RuleRef{Set: on, Order: o.Order, Rule: r}})
			}
		}
	}
	slices.SortStableFunc(all, func(a, b entry) int { return CompareEvaluation(a.ref, b.ref) })
	out := make([]pipelineRule, len(all))
	for i, e := range all {
		out[i] = e.pipelineRule
	}
	return out, also
}

// isBase reports whether o is a base RuleSet of rs: it shares a provider with rs, selects a
// gate (a final rule on every event) and its scope covers every repo of rs's scope, as
// written (coversRepo, as CAT1201 reads it; a scope with no repos needs one with none). A
// channel-only scope has no base.
func isBase(rs, o *CompiledRuleSet) bool {
	if !intersects(rs.Providers, o.Providers) || !slices.ContainsFunc(o.Rules, func(r *EffectiveRule) bool { return isGate(r.Rule) }) {
		return false
	}
	repos := rs.Scope.Repos
	if len(repos) == 0 {
		if len(rs.Scope.Channels) > 0 {
			return false
		}
		repos = []patterns.Pattern{patterns.Any()}
	}
	return !slices.ContainsFunc(repos, func(p patterns.Pattern) bool { return !coversRepo(o.Scope, p.String()) })
}

func pipeline(c *Catalog, name string, rs *CompiledRuleSet) Pipeline {
	p := Pipeline{
		RuleSet: name, File: c.Sources[ObjectKey{Kind: v1alpha1.KindRuleSet, Name: name}].File,
		Events: []string{}, Rules: []PipelineRule{}, TaskSpecs: []PipelineTaskSpec{}, Edges: []PipelineEdge{}, State: []PipelineStateKey{},
	}
	p.Providers, p.Gates = []PipelineProvider{}, []PipelineGate{}
	b := &pipelineBuilder{c: c, p: &p, specs: map[string]bool{}, edges: map[[3]string]int{}, done: map[[3]string]bool{}, state: map[string]*PipelineStateKey{}}
	spec := rs.Spec.Spec
	for _, k := range spec.StateKeys {
		b.key(k).Declared = true
	}
	for _, k := range sortedKeys(spec.StateValues) {
		b.key(k).Values = append([]string{}, spec.StateValues[k]...)
	}
	rules, also := pipelineRules(c, name, rs)
	p.AlsoEvaluated = also
	// The TaskSpecs come first, those the rules dispatch and those the pipeline's own wheres pin
	// run.spec to: an outcome edge from "any TaskSpec that can end in x" needs them all. A base
	// RuleSet's where (escalate-needs-human's run.spec in [...]) brings no TaskSpec of its own:
	// its edges come from those the pipeline has.
	for _, pr := range rules {
		r := pr.r
		for _, ca := range r.Actions {
			if d := ca.Action.Dispatch; d != nil && c.TaskSpecs[d.TaskSpec] != nil {
				b.specs[d.TaskSpec] = true
			}
		}
		if r.Where == nil || pr.from != "" {
			continue
		}
		for _, cl := range r.Where.Clauses() {
			specs, _ := fixedValues(cl, pathRunSpec)
			for _, s := range specs {
				if c.TaskSpecs[s] != nil {
					b.specs[s] = true
				}
			}
		}
	}
	events := map[v1alpha1.EventType]bool{}
	for _, pr := range rules {
		for _, t := range pr.r.Rule.Spec.On {
			events[t] = true
		}
		p.Rules = append(p.Rules, b.rule(pr.r, pr.from))
	}
	for _, t := range v1alpha1.EventTypes() {
		if events[t] {
			p.Events = append(p.Events, string(t))
		}
	}
	if events[v1alpha1.AnyEvent] {
		p.Events = append(p.Events, string(v1alpha1.AnyEvent))
	}
	b.providers(rs)
	for i := range p.Edges {
		e := &p.Edges[i]
		sortEvents(e.Events)
		if spec, ok := strings.CutPrefix(e.From, "taskspec:"); ok {
			out := b.outcomes(spec)
			slices.SortStableFunc(e.Outcomes, func(x, y string) int { return cmp.Compare(slices.Index(out, x), slices.Index(out, y)) })
		}
		if e.Label == "" {
			e.Label = edgeLabel(*e)
		}
	}
	for _, s := range sortedKeys(b.specs) {
		ts := c.TaskSpecs[s]
		pts := PipelineTaskSpec{
			Name: s, File: c.Sources[ObjectKey{Kind: v1alpha1.KindTaskSpec, Name: s}].File,
			Description: ts.Spec.Spec.Description, Harness: harnessSummary(ts.Spec.Spec.Harness), Environment: ts.EnvironmentRef,
			Outcomes: []string{},
		}
		if o := ts.Spec.Spec.Output; o != nil {
			pts.Outcomes = append(pts.Outcomes, o.Outcomes...)
		}
		p.TaskSpecs = append(p.TaskSpecs, pts)
	}
	for _, k := range sortedKeys(b.state) {
		p.State = append(p.State, *b.state[k])
	}
	return p
}

func (b *pipelineBuilder) key(k string) *PipelineStateKey {
	if s := b.state[k]; s != nil {
		return s
	}
	s := &PipelineStateKey{Key: k, Values: []string{}, Writes: []PipelineStateWrite{}, Reads: []PipelineStateRead{}}
	b.state[k] = s
	return s
}

// edge adds an edge, or merges it into the one already there: its events, its outcomes (none
// of factory.run.completed is any outcome), AnyRun and its detail.
func (b *pipelineBuilder) edge(e PipelineEdge) {
	e.Events, e.Outcomes = append([]string{}, e.Events...), slices.Clone(e.Outcomes)
	done := slices.Contains(e.Events, string(v1alpha1.EventFactoryRunCompleted))
	id := [3]string{e.From, e.To, e.Kind}
	i, ok := b.edges[id]
	if !ok {
		b.edges[id], b.done[id] = len(b.p.Edges), done
		b.p.Edges = append(b.p.Edges, e)
		return
	}
	prev := &b.p.Edges[i]
	for _, t := range e.Events {
		if !slices.Contains(prev.Events, t) {
			prev.Events = append(prev.Events, t)
		}
	}
	switch {
	case !done:
	case !b.done[id]:
		prev.Outcomes, b.done[id] = e.Outcomes, true
	case len(prev.Outcomes) == 0 || len(e.Outcomes) == 0:
		prev.Outcomes = nil
	default:
		for _, o := range e.Outcomes {
			if !slices.Contains(prev.Outcomes, o) {
				prev.Outcomes = append(prev.Outcomes, o)
			}
		}
	}
	prev.AnyRun = prev.AnyRun || e.AnyRun
	prev.Detail = joinDetail(prev.Detail, e.Detail)
}

// rule reads one rule. Another RuleSet's (from) adds its edges but not its state reads and
// writes: the state table is the RuleSet's own state machine.
func (b *pipelineBuilder) rule(r *EffectiveRule, from string) PipelineRule {
	s := r.Rule.Spec
	src := b.c.Sources[ObjectKey{Kind: v1alpha1.KindRule, Name: r.Name}]
	pr := PipelineRule{
		Name: r.Name, Pack: r.Rule.Metadata.Labels["pack"], File: src.File, Line: src.Line,
		On: eventStrings(s.On), Except: eventStrings(s.Except), Where: strings.TrimSpace(s.Where),
		Phase: r.Phase, Priority: r.Priority, Final: s.Final, Gate: s.Final && len(s.Actions) == 0,
		Params: r.Params, Actions: []PipelineAction{}, From: from,
	}
	if len(pr.Except) == 0 {
		pr.Except = nil
	}
	clauses := []cel.Clause{{}}
	if r.Where != nil {
		clauses = r.Where.Clauses()
	}
	pr.Caps = caps(clauses)
	if pr.Gate && s.Wildcard() {
		b.p.Gates = append(b.p.Gates, PipelineGate{Name: r.Name, From: from, Where: pr.Where, Except: slices.Sorted(slices.Values(pr.Except))})
	} else {
		b.triggers(r.Name, &s, clauses, pr.Caps)
	}
	for i, ca := range r.Actions {
		pa := action(ca)
		pr.Actions = append(pr.Actions, pa)
		if pa.Type == "dispatch" && b.specs[pa.TaskSpec] {
			b.edge(PipelineEdge{From: ruleNode(r.Name), To: taskSpecNode(pa.TaskSpec), Kind: EdgeDispatch})
		}
		if ca.Action.Set != nil && from == "" {
			b.writes(r, i, clauses)
		}
	}
	if from == "" {
		b.reads(r.Name, clauses)
	}
	return pr
}

// triggers draws the edges into a rule: from the provider node of each event's provider types,
// from the TaskSpecs for a run's events (runEdges), and for a wildcard from every provider
// node, once they are known (providers).
func (b *pipelineBuilder) triggers(rule string, s *v1alpha1.RuleSpec, clauses []cel.Clause, rc []LoopCap) {
	detail := capsDetail(rc)
	var runs []v1alpha1.EventType
	for _, t := range s.On {
		switch t {
		case v1alpha1.AnyEvent:
			label := "every event"
			if len(s.Except) > 0 {
				label += " except " + strings.Join(eventStrings(s.Except), ", ")
			}
			b.wild = append(b.wild, PipelineEdge{To: ruleNode(rule), Kind: EdgeTrigger, Events: []string{string(t)}, Label: label, Detail: detail})
		case v1alpha1.EventFactoryRunCompleted, v1alpha1.EventFactoryRunFailed:
			runs = append(runs, t)
		default:
			for _, pt := range t.ProviderTypes() {
				b.edge(PipelineEdge{From: providerNode(pt), To: ruleNode(rule), Kind: EdgeTrigger, Events: []string{string(t)}, Detail: detail})
			}
		}
	}
	b.runEdges(rule, runs, clauses, detail)
}

// runEdges draws a rule's edges for a run's events (factory.run.completed, .failed), from the
// TaskSpec that ran, per clause of the where that can hold on the event (forEvent): from each
// TaskSpec it pins run.spec to (with the completed outcomes it pins, or any), else from each
// TaskSpec that can end in the outcomes it pins, else from every TaskSpec of the pipeline
// (AnyRun). Never from the factory's provider node.
func (b *pipelineBuilder) runEdges(rule string, events []v1alpha1.EventType, clauses []cel.Clause, detail string) {
	for _, ev := range events {
		for _, cl := range clauses {
			if !forEvent(cl, ev) {
				continue
			}
			specs, specPinned := fixedValues(cl, pathRunSpec)
			outs, outPinned := fixedValues(cl, pathRunOutcome)
			e := PipelineEdge{To: ruleNode(rule), Kind: EdgeOutcome, Events: []string{string(ev)}, Detail: joinDetail(detail, inputsDetail(cl))}
			done := ev == v1alpha1.EventFactoryRunCompleted
			switch {
			case specPinned:
				for _, s := range specs {
					if !b.specs[s] {
						continue // not one of this pipeline's TaskSpecs: unknown (CAT605), or named only by a base rule's where
					}
					e.From, e.Outcomes = taskSpecNode(s), nil
					if done && outPinned {
						e.Outcomes = outs
					}
					b.edge(e)
				}
			case outPinned:
				// No TaskSpec of the pipeline can end so: no edge.
				for _, s := range sortedKeys(b.specs) {
					match := slices.DeleteFunc(slices.Clone(outs), func(o string) bool { return !slices.Contains(b.outcomes(s), o) })
					if len(match) == 0 {
						continue
					}
					e.From, e.Outcomes = taskSpecNode(s), nil
					if done {
						e.Outcomes = match
					}
					b.edge(e)
				}
			default:
				e.AnyRun = true
				for _, s := range sortedKeys(b.specs) {
					e.From = taskSpecNode(s)
					b.edge(e)
				}
			}
		}
	}
}

// forEvent reports whether a clause can hold on an event of type t: no comparison of
// event.type in it excludes t.
func forEvent(cl cel.Clause, t v1alpha1.EventType) bool {
	for _, c := range cl {
		if c.Path != "event.type" {
			continue
		}
		vals := stringValues(c.Values)
		switch c.Op {
		case cel.OpEq, cel.OpIn:
			if !slices.Contains(vals, string(t)) {
				return false
			}
		case cel.OpNe:
			if slices.Contains(vals, string(t)) {
				return false
			}
		}
	}
	return true
}

// providers lists the provider nodes, in providerOrder: the provider type of each event a
// trigger edge stands for (a run's events start at TaskSpecs, never at the factory node) and,
// with a wildcard rule, the types of the RuleSet's Providers too; then draws each wildcard
// rule's edge from every one of them.
func (b *pipelineBuilder) providers(rs *CompiledRuleSet) {
	events := map[v1alpha1.ProviderType][]string{}
	for _, e := range b.p.Edges {
		if e.Kind != EdgeTrigger {
			continue
		}
		t := v1alpha1.ProviderType(strings.TrimPrefix(e.From, "provider:"))
		for _, ev := range e.Events {
			if !slices.Contains(events[t], ev) {
				events[t] = append(events[t], ev)
			}
		}
	}
	if len(b.wild) > 0 {
		for _, n := range rs.Providers {
			if pr := b.c.Providers[n]; pr != nil && events[pr.Spec.Type] == nil {
				events[pr.Spec.Type] = []string{}
			}
		}
	}
	for _, t := range providerOrder {
		evs, ok := events[t]
		if !ok {
			continue
		}
		sortEvents(evs)
		if len(b.wild) > 0 {
			evs = append(evs, string(v1alpha1.AnyEvent))
		}
		pp := PipelineProvider{Type: string(t), Names: []string{}, Events: evs}
		for _, n := range rs.Providers {
			if pr := b.c.Providers[n]; pr != nil && pr.Spec.Type == t {
				pp.Names = append(pp.Names, n)
			}
		}
		b.p.Providers = append(b.p.Providers, pp)
		for _, w := range b.wild {
			w.From = providerNode(t)
			b.edge(w)
		}
	}
}

// sortEvents sorts event types in vocabulary order, "*" (and anything unknown) last.
func sortEvents(evs []string) {
	order := v1alpha1.EventTypes()
	idx := func(s string) int {
		if i := slices.Index(order, v1alpha1.EventType(s)); i >= 0 {
			return i
		}
		return len(order)
	}
	slices.SortStableFunc(evs, func(a, b string) int { return cmp.Compare(idx(a), idx(b)) })
}

// edgeLabel is an arrow's text: a trigger's events (the first and "+n" past two), or an
// outcome edge's run ending ("completed: approved", "failed", "completed, failed"). A
// dispatch has none; a wildcard's ("every event except …") is set where it is drawn.
func edgeLabel(e PipelineEdge) string {
	switch e.Kind {
	case EdgeTrigger:
		if len(e.Events) > 2 {
			return fmt.Sprintf("%s +%d", e.Events[0], len(e.Events)-1)
		}
		return strings.Join(e.Events, ", ")
	case EdgeOutcome:
		var parts []string
		sep := ", "
		for _, ev := range e.Events {
			switch v1alpha1.EventType(ev) {
			case v1alpha1.EventFactoryRunCompleted:
				if len(e.Outcomes) == 0 {
					parts = append(parts, "completed")
					continue
				}
				parts, sep = append(parts, "completed: "+strings.Join(e.Outcomes, ", ")), "; "
			case v1alpha1.EventFactoryRunFailed:
				parts = append(parts, "failed")
			}
		}
		return strings.Join(parts, sep)
	}
	return ""
}

func (b *pipelineBuilder) outcomes(spec string) []string {
	if ts := b.c.TaskSpecs[spec]; ts != nil && ts.Spec.Spec.Output != nil {
		return ts.Spec.Spec.Output.Outcomes
	}
	return nil
}

// writes records the keys the rule's i-th action sets.
func (b *pipelineBuilder) writes(r *EffectiveRule, i int, clauses []cel.Clause) {
	set := r.Actions[i].Action.Set
	for _, k := range sortedKeys(set) {
		w := PipelineStateWrite{Rule: r.Name, Value: valueString(set[k])}
		switch v := set[k].(type) {
		case string:
			if src, ok := cel.CELSource(v); !ok {
				w.Values = []string{cel.Unescape(v)}
			} else if strings.TrimSpace(src) == pathRunOutcome {
				w.Values = b.runOutcomes(clauses)
			}
		case bool, int, int64, float64:
			w.Values = []string{fmt.Sprint(v)}
		}
		st := b.key(k)
		st.Writes = append(st.Writes, w)
	}
}

// runOutcomes are the outcomes a rule's run can have ended in: per clause, the pinned
// outcomes, or the pinned TaskSpecs' outcomes; nil when a clause pins neither.
func (b *pipelineBuilder) runOutcomes(clauses []cel.Clause) []string {
	var out []string
	for _, cl := range clauses {
		vals, ok := fixedValues(cl, pathRunOutcome)
		if !ok {
			specs, pinned := fixedValues(cl, pathRunSpec)
			if !pinned {
				return nil
			}
			for _, s := range specs {
				vals = append(vals, b.outcomes(s)...)
			}
		}
		for _, v := range vals {
			if !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	return out
}

// reads records the where's comparisons of state keys, once each.
func (b *pipelineBuilder) reads(rule string, clauses []cel.Clause) {
	for _, cl := range clauses {
		for _, c := range cl {
			k, ok := stateKey(c.Path)
			if !ok || c.Op == cel.OpLt || c.Op == cel.OpLe || c.Op == cel.OpGt || c.Op == cel.OpGe {
				continue
			}
			rd := PipelineStateRead{Rule: rule, Op: c.Op}
			for _, v := range c.Values {
				rd.Values = append(rd.Values, valueString(v))
			}
			st := b.key(k)
			if !slices.ContainsFunc(st.Reads, func(x PipelineStateRead) bool {
				return x.Rule == rd.Rule && x.Op == rd.Op && slices.Equal(x.Values, rd.Values)
			}) {
				st.Reads = append(st.Reads, rd)
			}
		}
	}
}

// caps are the loop caps of any clause (a cap in one branch of an || bounds that branch),
// each once.
func caps(clauses []cel.Clause) []LoopCap {
	var out []LoopCap
	for _, cl := range clauses {
		for _, c := range cl {
			if c.Path != cel.CountPath || len(c.Values) != 1 {
				continue
			}
			n, ok := c.Values[0].(int64)
			if !ok {
				continue
			}
			lc := LoopCap{TaskSpec: c.Arg}
			switch c.Op {
			case cel.OpLt:
				lc.Max = n
			case cel.OpLe:
				lc.Max = n + 1
			default:
				continue
			}
			if !slices.Contains(out, lc) {
				out = append(out, lc)
			}
		}
	}
	return out
}

// inputsDetail names the run inputs a clause pins: "mode=new, target=stack".
func inputsDetail(cl cel.Clause) string {
	var parts []string
	for _, c := range cl {
		in, ok := strings.CutPrefix(c.Path, "run.inputs.")
		if !ok || c.Op != cel.OpEq || len(c.Values) != 1 {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s=%v", in, c.Values[0]))
	}
	return strings.Join(parts, ", ")
}

// capsDetail is the caps of the rule an edge leads to: "while work < 3" for each.
func capsDetail(rc []LoopCap) string {
	parts := make([]string, len(rc))
	for i, c := range rc {
		parts[i] = fmt.Sprintf("while %s < %d", c.TaskSpec, c.Max)
	}
	return strings.Join(parts, detailSep)
}

// detailSep separates the parts of an edge's detail.
const detailSep = " · "

// joinDetail adds b's parts to a's, each part once.
func joinDetail(a, b string) string {
	if a == "" {
		return b
	}
	parts := strings.Split(a, detailSep)
	for _, x := range strings.Split(b, detailSep) {
		if x != "" && !slices.Contains(parts, x) {
			parts = append(parts, x)
		}
	}
	return strings.Join(parts, detailSep)
}

// harnessSummary is a TaskSpec's harness in one line: its default ("codex (gpt-5, effort
// high)"), else the harnesses it allows ("codex | claude").
func harnessSummary(h *v1alpha1.HarnessPolicy) string {
	if h == nil {
		return ""
	}
	if d := h.Default; d != nil {
		var parts []string
		if c := d.Config; c != nil {
			if m := strings.Join(c.Model.Values, " | "); m != "" {
				parts = append(parts, m)
			}
			if e := strings.Join(c.ReasoningEffort.Values, " | "); e != "" {
				parts = append(parts, "effort "+e)
			}
		}
		if len(parts) == 0 {
			return d.Name
		}
		return d.Name + " (" + strings.Join(parts, ", ") + ")"
	}
	names := make([]string, len(h.Allowed))
	for i, a := range h.Allowed {
		names[i] = a.Name
	}
	return strings.Join(names, " | ")
}

func eventStrings(ts []v1alpha1.EventType) []string {
	out := make([]string, len(ts))
	for i, t := range ts {
		out[i] = string(t)
	}
	return out
}

// action is the reader's view of one action.
func action(ca CompiledAction) PipelineAction {
	a := ca.Action
	pa := PipelineAction{Type: ca.Type}
	switch {
	case a.Dispatch != nil:
		pa.TaskSpec, pa.Queue, pa.Inputs = a.Dispatch.TaskSpec, a.Dispatch.Queue, a.Dispatch.Inputs
		pa.Summary = "dispatch " + a.Dispatch.TaskSpec
		if a.Dispatch.Queue != "" {
			pa.Summary += " on " + a.Dispatch.Queue
		}
		var lits []string
		for _, k := range sortedKeys(a.Dispatch.Inputs) {
			if s, ok := a.Dispatch.Inputs[k].(string); ok && !isExpr(s) {
				lits = append(lits, k+" "+valueString(s))
			}
		}
		if len(lits) > 0 {
			pa.Summary += " (" + strings.Join(lits, ", ") + ")"
		}
	case a.Set != nil:
		pa.Set = a.Set
		var parts []string
		for _, k := range sortedKeys(a.Set) {
			v := valueString(a.Set[k])
			if src, ok := cel.CELSource(v); ok {
				parts = append(parts, k+" ← "+short(strings.TrimSpace(src)))
			} else {
				parts = append(parts, k+" = "+short(v))
			}
		}
		pa.Summary = "set " + strings.Join(parts, ", ")
	case a.Notify != nil:
		pa.Template = a.Notify.Template
		pa.Summary = "notify " + a.Notify.Template
	case a.Cancel != nil:
		pa.TaskSpec = a.Cancel.TaskSpec
		pa.Summary = "cancel " + a.Cancel.TaskSpec
	case a.Effect != nil:
		pa.Op = string(a.Effect.Op)
		pa.Summary = "effect " + pa.Op
		if a.Effect.Target != "" {
			pa.Summary += " on " + a.Effect.Target
		}
	case a.Link != nil:
		pa.Summary = "link"
	case a.Redispatch != nil:
		pa.Summary = "redispatch"
	case a.RequestApproval != nil:
		pa.Summary = "request approval " + a.RequestApproval.Name
	default:
		pa.Summary = ca.Type
	}
	return pa
}

// valueString is a value as written: strings as they are (an empty one as a pair of single
// quotes, so it shows), anything else as JSON.
func valueString(v any) string {
	if s, ok := v.(string); ok {
		return cmp.Or(s, "''")
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// short cuts a value for a one-line summary.
func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	const n = 48
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
