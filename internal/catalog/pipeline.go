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
// an edge the reading can't narrow is drawn from any run or any outcome, never guessed.
type Pipeline struct {
	RuleSet   string             `json:"ruleSet"`
	File      string             `json:"file,omitzero"`
	Events    []string           `json:"events"`
	Rules     []PipelineRule     `json:"rules"`
	TaskSpecs []PipelineTaskSpec `json:"taskSpecs"`
	Edges     []PipelineEdge     `json:"edges"`
	State     []PipelineStateKey `json:"state"`
	// AlsoEvaluated are the other RuleSets whose providers and scope overlap this one's and
	// that aren't its base: one entry each, not drawn rule by rule.
	AlsoEvaluated []PipelineAlsoEvaluated `json:"alsoEvaluated,omitempty"`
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

// PipelineTaskSpec is a TaskSpec and its declared outcomes.
type PipelineTaskSpec struct {
	Name     string   `json:"name"`
	File     string   `json:"file,omitzero"`
	Outcomes []string `json:"outcomes"`
}

// Edge kinds.
const (
	EdgeTrigger  = "trigger"  // event → rule
	EdgeDispatch = "dispatch" // rule → TaskSpec
	EdgeOutcome  = "outcome"  // TaskSpec → a rule whose where reads its runs
)

// PipelineEdge is one edge between nodes "event:<type>", "rule:<name>" and
// "taskspec:<name>".
type PipelineEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
	// Outcomes are an outcome edge's outcomes; empty is any outcome.
	Outcomes []string `json:"outcomes,omitzero"`
	Label    string   `json:"label"`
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
	// Value is as written: a literal (non-strings as JSON) or "=CEL".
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
func eventNode(t string) string    { return "event:" + t }
func ruleNode(n string) string     { return "rule:" + n }
func taskSpecNode(n string) string { return "taskspec:" + n }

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
	state map[string]*PipelineStateKey
}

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
	b := &pipelineBuilder{c: c, p: &p, specs: map[string]bool{}, edges: map[[3]string]int{}, state: map[string]*PipelineStateKey{}}
	spec := rs.Spec.Spec
	for _, k := range spec.StateKeys {
		b.key(k).Declared = true
	}
	for _, k := range sortedKeys(spec.StateValues) {
		b.key(k).Values = append([]string{}, spec.StateValues[k]...)
	}
	rules, also := pipelineRules(c, name, rs)
	p.AlsoEvaluated = also
	// The TaskSpecs come first, those the rules dispatch and those their wheres pin run.spec
	// to: an outcome edge from "any TaskSpec that can end in x" needs them all.
	for _, pr := range rules {
		r := pr.r
		for _, ca := range r.Actions {
			if d := ca.Action.Dispatch; d != nil && c.TaskSpecs[d.TaskSpec] != nil {
				b.specs[d.TaskSpec] = true
			}
		}
		if r.Where == nil {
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
	for _, s := range sortedKeys(b.specs) {
		ts := c.TaskSpecs[s]
		pts := PipelineTaskSpec{Name: s, File: c.Sources[ObjectKey{Kind: v1alpha1.KindTaskSpec, Name: s}].File, Outcomes: []string{}}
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

// edge adds an edge, or merges outcomes into the one already there (no outcomes is any).
func (b *pipelineBuilder) edge(e PipelineEdge) {
	id := [3]string{e.From, e.To, e.Kind}
	i, ok := b.edges[id]
	if !ok {
		b.edges[id] = len(b.p.Edges)
		b.p.Edges = append(b.p.Edges, e)
		return
	}
	prev := &b.p.Edges[i]
	if len(prev.Outcomes) == 0 || len(e.Outcomes) == 0 {
		prev.Outcomes = nil
	} else {
		for _, o := range e.Outcomes {
			if !slices.Contains(prev.Outcomes, o) {
				prev.Outcomes = append(prev.Outcomes, o)
			}
		}
	}
	if !slices.Contains(strings.Split(prev.Label, "; "), e.Label) {
		prev.Label += "; " + e.Label
	}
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
	for _, t := range s.On {
		switch t {
		case v1alpha1.AnyEvent:
			label := "every event"
			if len(s.Except) > 0 {
				label += " except " + strings.Join(eventStrings(s.Except), ", ")
			}
			b.edge(PipelineEdge{From: eventNode(string(t)), To: ruleNode(r.Name), Kind: EdgeTrigger, Label: label + capsSuffix(pr.Caps)})
		case v1alpha1.EventFactoryRunCompleted:
			b.runEdges(r.Name, clauses, pr.Caps)
		default:
			b.edge(PipelineEdge{From: eventNode(string(t)), To: ruleNode(r.Name), Kind: EdgeTrigger, Label: string(t) + capsSuffix(pr.Caps)})
		}
	}
	for i, ca := range r.Actions {
		pa := action(ca)
		pr.Actions = append(pr.Actions, pa)
		if pa.Type == "dispatch" && b.specs[pa.TaskSpec] {
			b.edge(PipelineEdge{From: ruleNode(r.Name), To: taskSpecNode(pa.TaskSpec), Kind: EdgeDispatch, Label: "dispatch"})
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

// runEdges draws a factory.run.completed rule's edges: from each TaskSpec a clause pins
// run.spec to (with the outcomes it pins, or any), from each TaskSpec that can end in the
// outcomes a clause pins without a TaskSpec, or else from the event itself ("any run").
func (b *pipelineBuilder) runEdges(rule string, clauses []cel.Clause, rc []LoopCap) {
	anyRun := eventNode(string(v1alpha1.EventFactoryRunCompleted))
	for _, cl := range clauses {
		specs, specPinned := fixedValues(cl, pathRunSpec)
		outs, outPinned := fixedValues(cl, pathRunOutcome)
		suffix := inputsSuffix(cl)
		if !specPinned {
			drawn := false
			if outPinned {
				for _, s := range sortedKeys(b.specs) {
					var match []string
					for _, o := range outs {
						if slices.Contains(b.outcomes(s), o) {
							match = append(match, o)
						}
					}
					if len(match) > 0 {
						b.edge(PipelineEdge{From: taskSpecNode(s), To: ruleNode(rule), Kind: EdgeOutcome, Outcomes: match, Label: outcomeLabel(match, rc) + suffix})
						drawn = true
					}
				}
			}
			if !drawn {
				label := "any run"
				if outPinned {
					label = "any run ending " + strings.Join(outs, ", ")
				}
				b.edge(PipelineEdge{From: anyRun, To: ruleNode(rule), Kind: EdgeTrigger, Label: label + capsSuffix(rc) + suffix})
			}
			continue
		}
		for _, s := range specs {
			if !b.specs[s] {
				continue // not a TaskSpec (CAT605)
			}
			var o []string
			if outPinned {
				o = outs
			}
			b.edge(PipelineEdge{From: taskSpecNode(s), To: ruleNode(rule), Kind: EdgeOutcome, Outcomes: o, Label: outcomeLabel(o, rc) + suffix})
		}
	}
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
				rd.Values = append(rd.Values, fmt.Sprint(v))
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

// inputsSuffix names the run inputs a clause pins: " [mode=new, target=stack]".
func inputsSuffix(cl cel.Clause) string {
	var parts []string
	for _, c := range cl {
		in, ok := strings.CutPrefix(c.Path, "run.inputs.")
		if !ok || c.Op != cel.OpEq || len(c.Values) != 1 {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s=%v", in, c.Values[0]))
	}
	if len(parts) == 0 {
		return ""
	}
	return " [" + strings.Join(parts, ", ") + "]"
}

// outcomeLabel is an outcome edge's label: its outcomes (or "any outcome") and the caps of
// the rule it leads to.
func outcomeLabel(outcomes []string, rc []LoopCap) string {
	label := "any outcome"
	if len(outcomes) > 0 {
		label = strings.Join(outcomes, ", ")
	}
	return label + capsSuffix(rc)
}

// capsSuffix is the caps of the rule an edge leads to: " (while work < 3)" for each.
func capsSuffix(rc []LoopCap) string {
	var b strings.Builder
	for _, c := range rc {
		fmt.Fprintf(&b, " (while %s < %d)", c.TaskSpec, c.Max)
	}
	return b.String()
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
				lits = append(lits, k+" "+s)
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

// valueString is a set value as written: strings as they are, anything else as JSON.
func valueString(v any) string {
	if s, ok := v.(string); ok {
		return s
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
