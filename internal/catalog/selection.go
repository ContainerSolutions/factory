package catalog

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/patterns"
)

// checkSelector reports invalid matchExpressions (CAT303): In/NotIn need values,
// Exists/DoesNotExist take none.
func (v *validator) checkSelector(d *document, p fieldPath, s v1alpha1.LabelSelector) {
	for i, r := range s.MatchExpressions {
		ep := p.at("matchExpressions", i)
		switch r.Operator {
		case "In", "NotIn":
			if len(r.Values) == 0 {
				v.errorf(d, ep.at("values"), CodeBadSelector, "operator %s needs at least one value", r.Operator)
			}
		case "Exists", "DoesNotExist":
			if len(r.Values) > 0 {
				v.errorf(d, ep.at("values"), CodeBadSelector, "operator %s takes no values", r.Operator)
			}
		default:
			v.errorf(d, ep.at("operator"), CodeBadSelector, "unknown operator %q (In, NotIn, Exists, DoesNotExist)", r.Operator)
		}
	}
}

// providerLabels are a provider's labels, plus `type: <spec.type>` unless it sets one: rule
// selectors name provider types or families.
func providerLabels(p *v1alpha1.Provider) map[string]string {
	out := make(map[string]string, len(p.Metadata.Labels)+1)
	for k, val := range p.Metadata.Labels {
		out[k] = val
	}
	if _, ok := out["type"]; !ok {
		out["type"] = string(p.Spec.Type)
	}
	return out
}

func (v *validator) provider(name string) *v1alpha1.Provider {
	if d := v.providers[name]; d != nil {
		return d.obj.(*v1alpha1.Provider)
	}
	return nil
}

// factoryOnly reports whether every type in on is a factory.* type (never with the
// wildcard, which also covers provider types).
func factoryOnly(on []v1alpha1.EventType) bool {
	for _, t := range on {
		if !t.IsFactory() {
			return false
		}
	}
	return len(on) > 0
}

// hasFactory reports whether on covers factory.* types: one of them, or the wildcard.
func hasFactory(on []v1alpha1.EventType) bool {
	return slices.ContainsFunc(on, func(t v1alpha1.EventType) bool { return t.IsFactory() || t == v1alpha1.AnyEvent })
}

// resolveSelection is phase 3: each RuleSet's providers, scope and rules.
func (v *validator) resolveSelection() {
	for _, name := range v.ruleNames {
		r := v.rules[name]
		switch ps := r.rule.Spec.ProviderSelector; {
		case ps != nil:
			v.checkSelector(r.doc, r.path("spec", "providerSelector"), *ps)
		case len(r.rule.Spec.On) > 0 && !factoryOnly(r.rule.Spec.On):
			v.errorf(r.doc, r.path("spec", "on"), CodeProviderMismatch, "provider event types need a providerSelector (only factory.*-only rules may omit it)")
		}
	}
	for _, name := range v.ruleSetNames {
		rse := v.ruleSets[name]
		spec := rse.rs.Spec
		v.checkSelector(rse.doc, fieldPath{"spec", "providerSelector"}, spec.ProviderSelector)
		for _, pn := range sortedKeys(v.providers) {
			if spec.ProviderSelector.Matches(providerLabels(v.provider(pn))) {
				rse.providers = append(rse.providers, pn)
			}
		}
		if len(rse.providers) == 0 {
			v.errorf(rse.doc, fieldPath{"spec", "providerSelector"}, CodeNoProviders, "matches no Provider (providers: %s)", names(v.providers))
		}
		if sc := spec.Scope; sc != nil {
			globs := func(field string, gs []string) []patterns.Pattern {
				return compilePatterns(gs, func(i int, err error) {
					v.errorf(rse.doc, fieldPath{"spec", "scope", field}.at(i), CodeBadSelector, "%v", err)
				})
			}
			rse.scope = CompiledScope{
				Repos:    globs("repos", sc.Repos),
				Exclude:  globs("exclude", sc.Exclude),
				Channels: globs("channels", sc.Channels),
				Branches: globs("branches", sc.Branches),
			}
		}
		v.selectRules(name, rse)
	}
}

// selectRules resolves refs ∪ selector ∪ inline rules, minus exclude, and checks each
// selected rule's providerSelector against the RuleSet's providers.
func (v *validator) selectRules(name string, rse *ruleSetEntry) {
	sel := rse.rs.Spec.Rules
	picked := map[string]bool{}
	for _, ref := range sel.Refs {
		if r := v.rules[ref]; r != nil && r.inlineOf == "" {
			picked[ref] = true
		}
	}
	if sel.Selector != nil {
		v.checkSelector(rse.doc, fieldPath{"spec", "rules", "selector"}, *sel.Selector)
		matched := 0
		for _, rn := range v.ruleNames {
			r := v.rules[rn]
			if r.inlineOf == "" && sel.Selector.Matches(r.rule.Metadata.Labels) {
				picked[rn] = true
				matched++
			}
		}
		if matched == 0 {
			v.errorf(rse.doc, fieldPath{"spec", "rules", "selector"}, CodeNoRules, "matches no Rule")
		}
	}
	for _, rn := range v.ruleNames {
		if v.rules[rn].inlineOf == name {
			picked[rn] = true
		}
	}
	for _, ex := range sel.Exclude {
		delete(picked, ex)
		delete(picked, name+"/"+ex)
	}
	for _, rn := range sortedKeys(picked) {
		r := v.rules[rn]
		rse.selected = append(rse.selected, r)
		if factoryOnly(r.rule.Spec.On) || len(rse.providers) == 0 || r.rule.Spec.ProviderSelector == nil {
			continue // nothing to match, CAT300, or the rule-level CAT302 above
		}
		if len(v.ruleProviders(rse, r)) == 0 {
			v.errorf(r.doc, r.path("spec", "providerSelector"), CodeProviderMismatch, "matches none of RuleSet %s's providers (%s)", name, strings.Join(rse.providers, ", "))
		}
	}
}

// ruleProviders are the RuleSet's providers that a rule's providerSelector matches (all of
// them when the rule has none).
func (v *validator) ruleProviders(rse *ruleSetEntry, r *ruleEntry) []string {
	var out []string
	for _, pn := range rse.providers {
		if ps := r.rule.Spec.ProviderSelector; ps == nil || ps.Matches(providerLabels(v.provider(pn))) {
			out = append(out, pn)
		}
	}
	return out
}

// effectiveProviders is EffectiveRule.Providers: the matched providers, plus the factory
// provider when on has factory.* types (["factory"] for a factory-only rule).
func (v *validator) effectiveProviders(rse *ruleSetEntry, r *ruleEntry) []string {
	var out []string
	if !factoryOnly(r.rule.Spec.On) {
		out = v.ruleProviders(rse, r)
	}
	if hasFactory(r.rule.Spec.On) {
		out = append(out, v1alpha1.FactoryProvider)
	}
	return out
}

// checkVocabulary is phase 4.
func (v *validator) checkVocabulary() {
	for _, name := range sortedKeys(v.providers) {
		d := v.providers[name]
		p := d.obj.(*v1alpha1.Provider)
		if name == v1alpha1.FactoryProvider {
			v.errorf(d, fieldPath{"metadata", "name"}, CodeFactoryReserved, "%q is the built-in provider, the only source of factory.* events; a catalog Provider can't use the name", name)
		}
		if p.Spec.Type == v1alpha1.ProviderTypeFactory {
			v.errorf(d, fieldPath{"spec", "type"}, CodeFactoryReserved, "type %q is reserved for the built-in provider", p.Spec.Type)
		}
	}
	for _, name := range v.ruleNames {
		v.checkSchedule(v.rules[name])
		v.checkWildcard(v.rules[name])
	}
	for _, name := range v.ruleSetNames {
		rse := v.ruleSets[name]
		for _, r := range rse.selected {
			provs := v.ruleProviders(rse, r)
			if len(provs) == 0 || factoryOnly(r.rule.Spec.On) {
				continue // nothing to check, or CAT300/CAT302 already
			}
			for i, t := range r.rule.Spec.On {
				if t.IsFactory() || !t.Known() {
					continue
				}
				if !slices.ContainsFunc(provs, func(pn string) bool { return t.EmittedBy(v.provider(pn).Spec.Type) }) {
					v.errorf(r.doc, r.path("spec", "on").at(i), CodeNotEmittable, "%s is not emitted by RuleSet %s's providers for this rule (%s); emitted by provider types %v", t, name, strings.Join(provs, ", "), t.ProviderTypes())
				}
			}
		}
	}
}

// checkWildcard: "*" stands alone in on, and except comes only with it (CAT403).
func (v *validator) checkWildcard(r *ruleEntry) {
	s := r.rule.Spec
	if i := slices.Index(s.On, v1alpha1.AnyEvent); i >= 0 && len(s.On) > 1 {
		v.errorf(r.doc, r.path("spec", "on").at(i), CodeWildcard, `"*" is every event type: it stands alone in on (list the exceptions in except)`)
	}
	if len(s.Except) > 0 && !s.Wildcard() {
		v.errorf(r.doc, r.path("spec", "except"), CodeWildcard, `except is only allowed with on: ["*"]`)
	}
}

var cronMacros = []string{"@yearly", "@annually", "@monthly", "@weekly", "@daily", "@midnight", "@hourly"}

var cronFieldRE = regexp.MustCompile(`^[0-9A-Za-z*/,?#-]+$`)

// checkSchedule: schedule only with on: [factory.schedule.tick], and the tick needs a
// schedule (CAT402).
func (v *validator) checkSchedule(r *ruleEntry) {
	s := r.rule.Spec
	tick := slices.Index(s.On, v1alpha1.EventFactoryScheduleTick)
	switch {
	case s.Schedule != "" && (len(s.On) != 1 || tick != 0):
		v.errorf(r.doc, r.path("spec", "schedule"), CodeSchedule, "schedule is only allowed with on: [%s]", v1alpha1.EventFactoryScheduleTick)
	case s.Schedule == "" && tick >= 0:
		v.errorf(r.doc, r.path("spec", "on").at(tick), CodeSchedule, "%s needs a schedule", v1alpha1.EventFactoryScheduleTick)
	case s.Schedule != "":
		if err := checkCron(s.Schedule); err != nil {
			v.errorf(r.doc, r.path("spec", "schedule"), CodeSchedule, "%v", err)
		}
	}
}

// checkCron is a shape check of a cron expression: a macro, "@every <duration>", or five
// fields. The scheduler (RT) parses it for real.
func checkCron(s string) error {
	if strings.HasPrefix(s, "@every ") {
		if _, err := v1alpha1.Duration(strings.TrimPrefix(s, "@every ")).Parse(); err != nil {
			return fmt.Errorf("schedule %q: %w", s, err)
		}
		return nil
	}
	if strings.HasPrefix(s, "@") {
		if !slices.Contains(cronMacros, s) {
			return fmt.Errorf("schedule %q: unknown macro", s)
		}
		return nil
	}
	fields := strings.Fields(s)
	if len(fields) != 5 {
		return fmt.Errorf("schedule %q: want 5 cron fields (minute hour day month weekday), got %d", s, len(fields))
	}
	for _, f := range fields {
		if !cronFieldRE.MatchString(f) {
			return fmt.Errorf("schedule %q: invalid field %q", s, f)
		}
	}
	return nil
}

// checkOverlap is phase 12: a rule selected by two RuleSets with overlapping scope for the
// same providers is evaluated in each, but fires at most once per event, through the first
// RuleSet (by order, then name) whose where passes (the engine dedupes firing per (event,
// rule)). Warning (CAT1200).
//
// It also warns when two such RuleSets have the same order and different rules at the same
// priority on a common event type, whose order matters (dependsOnOrder): only the RuleSets'
// names then decide which rule runs first (CAT1202). One warning per pair of RuleSets, naming
// the first such pair of rules.
func (v *validator) checkOverlap() {
	for i, an := range v.ruleSetNames {
		a := v.ruleSets[an]
		for _, bn := range v.ruleSetNames[i+1:] {
			b := v.ruleSets[bn]
			if !intersects(a.providers, b.providers) || !scopesOverlap(a.scope, b.scope) {
				continue
			}
			first, second := an, bn
			if b.rs.Spec.Order < a.rs.Spec.Order {
				first, second = bn, an
			}
			for _, r := range b.selected {
				if r.inlineOf != "" || !slices.Contains(a.selected, r) {
					continue
				}
				v.warnf(b.doc, fieldPath{"spec", "rules"}, CodeOverlap, "rule %s is also selected by RuleSet %s, with overlapping scope and providers: it is evaluated in each RuleSet with its params, and fires at most once per event, through the first RuleSet (by order, then name) whose where passes (%s, then %s)", r.name, an, first, second)
			}
			if a.rs.Spec.Order == b.rs.Spec.Order {
				if x, y, t, ok := orderTie(a, b); ok {
					v.warnf(b.doc, fieldPath{"spec"}, CodeOrderTie, "RuleSet %s has the same order (%d) as RuleSet %s, with overlapping scope and providers, and both have rules at priority %d on %s (%s, %s) where one is final or reads state the other sets: RuleSet names decide which runs first (%s, then %s); set spec.order on one of them to make it explicit", bn, b.rs.Spec.Order, an, x.rule.Spec.EffectivePriority(), t, x.name, y.name, an, bn)
				}
			}
		}
	}
}

// orderTie finds a rule of a and a different rule of b at the same priority, whose order
// matters, both listening on a common event type t.
func orderTie(a, b *ruleSetEntry) (x, y *ruleEntry, t v1alpha1.EventType, ok bool) {
	for _, x := range a.selected {
		for _, y := range b.selected {
			if x == y || x.rule.Spec.EffectivePriority() != y.rule.Spec.EffectivePriority() || !dependsOnOrder(x, y) {
				continue
			}
			for _, t := range append(slices.Clone(x.rule.Spec.On), y.rule.Spec.On...) {
				if x.rule.Spec.ListensOn(t) && y.rule.Spec.ListensOn(t) {
					return x, y, t, true
				}
			}
		}
	}
	return nil, nil, "", false
}

func intersects(a, b []string) bool {
	return slices.ContainsFunc(a, func(s string) bool { return slices.Contains(b, s) })
}

// scopesOverlap is a best-effort static check of whether one object can be in both scopes: two
// glob lists overlap when either is empty (any) or a glob of one matches a glob of the other as
// written. An exclude keeps two repo lists apart when it certainly does (globsOverlap). It takes
// out repos only, so it counts only when no channel can be in both scopes.
func scopesOverlap(a, b CompiledScope) bool {
	if !globsOverlap(a.Channels, b.Channels, nil, nil) || !globsOverlap(a.Branches, b.Branches, nil, nil) {
		return false
	}
	if holdsChannels(a) && holdsChannels(b) {
		return globsOverlap(a.Repos, b.Repos, nil, nil)
	}
	return globsOverlap(a.Repos, b.Repos, a.Exclude, b.Exclude)
}

// holdsChannels reports whether a channel can be in scope s: it names some, or names nothing.
func holdsChannels(s CompiledScope) bool { return len(s.Channels) > 0 || len(s.Repos) == 0 }

// globsOverlap reports whether a glob of a matches one of b as written, or the reverse, unless
// the excludes (notA of a, notB of b) certainly keep the lists apart: they cover every such pair
// (patterns.Covers: what is in both globs is excluded from one list), and every other pair is
// covered too or certainly disjoint. A pair that may share a string without its texts matching
// (`a-*` and `*-x`) doesn't count by itself, but it keeps an overlap that excludes would drop.
func globsOverlap(a, b, notA, notB []patterns.Pattern) bool {
	excluded, unsure := false, false
	for _, x := range orAny(a) {
		for _, y := range orAny(b) {
			match := x.Match(y.String()) || y.Match(x.String())
			switch {
			case covered(notA, y) || covered(notB, x):
				excluded = excluded || match
			case match:
				return true
			case !patterns.Disjoint(x, y):
				unsure = true
			}
		}
	}
	return excluded && unsure
}

// orAny is ps, or `*` when it is empty.
func orAny(ps []patterns.Pattern) []patterns.Pattern {
	if len(ps) == 0 {
		return []patterns.Pattern{patterns.Any()}
	}
	return ps
}

// covered reports whether one of ps certainly matches all that p does.
func covered(ps []patterns.Pattern, p patterns.Pattern) bool {
	return slices.ContainsFunc(ps, func(x patterns.Pattern) bool { return patterns.Covers(x, p) })
}

// isGate reports whether a rule is a gate: final, on every event. Before every other rule
// (by priority), it stops them all for the work items its where holds for (closed-gate).
func isGate(r *v1alpha1.Rule) bool { return r.Spec.Final && r.Spec.Wildcard() }

// checkGateScope is phase 12: when the catalog has a gate, every repo a RuleSet's scope
// matches is in the scope of a RuleSet that selects one, for each of its providers. Else that
// repo's work items get no gate: a RuleSet added for a repo that the RuleSet selecting the
// shared rules doesn't list (CAT1201). Scopes compare as written, globs as patterns: a glob
// is covered by a glob or a literal that matches it as text, or by a scope with no repos.
func (v *validator) checkGateScope() {
	var gates, gated []string
	for _, rn := range v.ruleNames {
		if isGate(v.rules[rn].rule) {
			gates = append(gates, rn)
		}
	}
	if len(gates) == 0 {
		return
	}
	for _, name := range v.ruleSetNames {
		if slices.ContainsFunc(v.ruleSets[name].selected, func(r *ruleEntry) bool { return isGate(r.rule) }) {
			gated = append(gated, name)
		}
	}
	for _, name := range v.ruleSetNames {
		rse := v.ruleSets[name]
		if slices.Contains(gated, name) {
			continue
		}
		repos, field := rse.scope.Repos, fieldPath{"spec", "scope", "repos"}
		if len(repos) == 0 {
			if len(rse.scope.Channels) > 0 {
				continue // a channel scope holds no repo
			}
			repos, field = []patterns.Pattern{patterns.Any()}, fieldPath{"spec"}
		}
		for i, repo := range repos {
			var missing []string
			for _, pn := range rse.providers {
				if !slices.ContainsFunc(gated, func(g string) bool {
					gs := v.ruleSets[g]
					return slices.Contains(gs.providers, pn) && coversRepo(gs.scope, repo.String())
				}) {
					missing = append(missing, pn)
				}
			}
			if len(missing) == 0 {
				continue
			}
			at := field
			if len(rse.scope.Repos) > 0 {
				at = field.at(i)
			}
			with := "no RuleSet selects one"
			if len(gated) > 0 {
				with = "add it to the scope of one that selects one (" + strings.Join(gated, ", ") + ")"
			}
			v.errorf(rse.doc, at, CodeUngated, "repo %s is in no RuleSet that selects a gate (%s: final, on every event) for provider %s, so its work items get none: %s", repo, strings.Join(gates, ", "), strings.Join(missing, ", "), with)
		}
	}
}

// coversRepo reports whether scope s holds repo, a repo or a glob as written: s names no
// repos (nor channels), or one of its globs matches repo's text, and no exclude glob does.
func coversRepo(s CompiledScope, repo string) bool {
	if len(s.Repos) == 0 && len(s.Channels) > 0 {
		return false
	}
	return matchAny(s.Repos, repo, true) && !matchAny(s.Exclude, repo, false)
}

// dependsOnOrder reports whether which of two rules runs first can change what happens: one
// is final, or one sets a state key the other's where reads (textually, as stateReads).
func dependsOnOrder(x, y *ruleEntry) bool {
	return x.rule.Spec.Final || y.rule.Spec.Final || setsReadBy(x, y) || setsReadBy(y, x)
}

func setsReadBy(w, r *ruleEntry) bool {
	reads := stateReads(r.whereSource())
	for _, a := range w.rule.Spec.Actions {
		for k := range a.Set {
			if slices.Contains(reads, k) {
				return true
			}
		}
	}
	return false
}
