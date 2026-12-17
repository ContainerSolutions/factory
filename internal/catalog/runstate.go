package catalog

import (
	"fmt"
	"slices"
	"strings"

	"github.com/ContainerSolutions/factory/internal/cel"
)

// Paths a where's static reading (cel.Program.Clauses) is matched on.
const (
	pathRunSpec    = "run.spec"
	pathRunOutcome = "run.outcome"
	pathState      = "item.state."
)

// fixedValues are the string values a clause pins path to (== or in), and whether it pins
// it. Two pins of the same path intersect.
func fixedValues(cl cel.Clause, path string) ([]string, bool) {
	var out []string
	pinned := false
	for _, c := range cl {
		if c.Path != path || (c.Op != cel.OpEq && c.Op != cel.OpIn) {
			continue
		}
		vals := stringValues(c.Values)
		if pinned {
			vals = slices.DeleteFunc(vals, func(s string) bool { return !slices.Contains(out, s) })
		}
		out, pinned = vals, true
	}
	return out, pinned
}

// stringValues are the string literals of vals.
func stringValues(vals []any) []string {
	var out []string
	for _, v := range vals {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// valueOps are the comparisons whose literals name values of the field.
func valueOp(op string) bool { return op == cel.OpEq || op == cel.OpNe || op == cel.OpIn }

// stateKey is the key of an item.state.<key> path, when the path is the key itself.
func stateKey(path string) (string, bool) {
	k, ok := strings.CutPrefix(path, pathState)
	if !ok || k == "" || strings.Contains(k, ".") {
		return "", false
	}
	return k, true
}

// outcomesOf are the declared outcomes of the named TaskSpecs, in order without duplicates;
// false when one of them doesn't exist or declares none (anything goes then).
func (v *validator) outcomesOf(specs []string) ([]string, bool) {
	var out []string
	for _, s := range specs {
		e := v.taskSpecs[s]
		if e == nil || e.ts.Spec.Output == nil || len(e.ts.Spec.Output.Outcomes) == 0 {
			return nil, false
		}
		for _, o := range e.ts.Spec.Output.Outcomes {
			if !slices.Contains(out, o) {
				out = append(out, o)
			}
		}
	}
	return out, true
}

// allOutcomes are every TaskSpec's declared outcomes; false when some TaskSpec declares none.
func (v *validator) allOutcomes() ([]string, bool) {
	return v.outcomesOf(sortedKeys(v.taskSpecs))
}

// checkRuns is part of phase 6: a where's run.spec comparisons name TaskSpecs (CAT605) and its
// run.outcome comparisons name outcomes the runs it reads can end in (CAT606). With run.spec
// pinned in the same clause, the outcome must be one of those TaskSpecs'; otherwise one of any
// TaskSpec's (a warning when some TaskSpec declares no outcomes, so anything could happen).
func (v *validator) checkRuns() {
	for _, name := range v.ruleNames {
		r := v.rules[name]
		if r.where == nil {
			continue
		}
		wp := r.path("spec", "where")
		for _, cl := range r.where.Clauses() {
			for _, c := range cl {
				if !valueOp(c.Op) {
					continue
				}
				switch c.Path {
				case pathRunSpec:
					for _, s := range stringValues(c.Values) {
						if v.taskSpecs[s] == nil {
							v.errorf(r.doc, wp, CodeRunSpec, "compares run.spec with %q, which is not a TaskSpec (TaskSpecs: %s)", s, names(v.taskSpecs))
						}
					}
				case pathRunOutcome:
					v.checkOutcomes(r, wp, cl, stringValues(c.Values))
				}
			}
		}
	}
}

func (v *validator) checkOutcomes(r *ruleEntry, wp fieldPath, cl cel.Clause, values []string) {
	if specs, pinned := fixedValues(cl, pathRunSpec); pinned {
		outs, ok := v.outcomesOf(specs)
		if !ok {
			return // an unknown TaskSpec (CAT605), or one that declares no outcomes
		}
		for _, o := range values {
			if !slices.Contains(outs, o) {
				v.errorf(r.doc, wp, CodeRunOutcome, "compares run.outcome with %q, which %s can't end in (outcomes: %s)", o, strings.Join(specs, " or "), strings.Join(outs, ", "))
			}
		}
		return
	}
	outs, complete := v.allOutcomes()
	if !complete {
		outs = nil
		for _, name := range sortedKeys(v.taskSpecs) {
			if o, ok := v.outcomesOf([]string{name}); ok {
				outs = append(outs, o...)
			}
		}
	}
	for _, o := range values {
		switch {
		case slices.Contains(outs, o):
		case complete:
			v.errorf(r.doc, wp, CodeRunOutcome, "compares run.outcome with %q, which no TaskSpec can end in", o)
		default:
			v.warnf(r.doc, wp, CodeRunOutcome, "compares run.outcome with %q, which no TaskSpec declares (some declare no outcomes)", o)
		}
	}
}

// writtenOutcomes are the values a set of "=run.outcome" can write: per clause of the where,
// the outcomes it pins run.outcome to, or else every outcome of the TaskSpecs it pins run.spec
// to. It also returns those TaskSpecs; false when a clause pins no TaskSpec, or one that
// declares no outcomes.
func (v *validator) writtenOutcomes(where *cel.Program) ([]string, []string, bool) {
	var specs, outs []string
	add := func(dst *[]string, vals []string) {
		for _, x := range vals {
			if !slices.Contains(*dst, x) {
				*dst = append(*dst, x)
			}
		}
	}
	for _, cl := range where.Clauses() {
		s, pinned := fixedValues(cl, pathRunSpec)
		if !pinned {
			return nil, nil, false
		}
		add(&specs, s)
		declared, ok := v.outcomesOf(s)
		if !ok {
			return nil, nil, false
		}
		if o, pinned := fixedValues(cl, pathRunOutcome); pinned {
			add(&outs, slices.DeleteFunc(o, func(x string) bool { return !slices.Contains(declared, x) }))
		} else {
			add(&outs, declared)
		}
	}
	return specs, outs, true
}

// dispatched are the TaskSpecs the RuleSet's rules dispatch, sorted.
func dispatched(rse *ruleSetEntry) []string {
	var out []string
	for _, vw := range rse.views {
		for _, ca := range vw.actions {
			if d := ca.Action.Dispatch; d != nil && !slices.Contains(out, d.TaskSpec) {
				out = append(out, d.TaskSpec)
			}
		}
	}
	slices.Sort(out)
	return out
}

// checkStateValues is part of phase 10: a RuleSet's stateValues keys are among its stateKeys
// (CAT1003), and set literals and where comparisons of a key with declared values use one of
// them (CAT1002, an error). A set expression is read through its conditionals (cel.Results):
// each string literal it can write is declared (an error), and when it can write run.outcome,
// each outcome of the TaskSpecs its where pins run.spec to (or else of every TaskSpec the
// RuleSet dispatches) is declared (a warning).
func (v *validator) checkStateValues() {
	for _, name := range v.ruleSetNames {
		rse := v.ruleSets[name]
		spec := rse.rs.Spec
		for _, k := range sortedKeys(spec.StateValues) {
			if len(spec.StateKeys) > 0 && !slices.Contains(spec.StateKeys, k) {
				v.errorf(rse.doc, fieldPath{"spec", "stateValues", k}, CodeStateValuesKey, "key %q is not in stateKeys (%s)", k, strings.Join(spec.StateKeys, ", "))
			}
		}
		if len(spec.StateValues) == 0 {
			continue
		}
		declared := func(k string) (string, []string, bool) {
			vals, ok := spec.StateValues[k]
			return strings.Join(vals, ", "), vals, ok && len(vals) > 0
		}
		for _, vw := range rse.views {
			if vw.rule == nil {
				continue
			}
			for i, ca := range vw.actions {
				set, _ := ca.Tree.(map[string]any) // the set as compiled: vars expanded
				for _, k := range sortedKeys(ca.Action.Set) {
					list, vals, ok := declared(k)
					if !ok {
						continue
					}
					p := actionPath(i, "set").at(k)
					val := ca.Action.Set[k]
					if t, ok := set[k]; ok {
						val = t
					}
					switch val := val.(type) {
					case string:
						src, isExpr := cel.CELSource(val)
						if !isExpr {
							if !slices.Contains(vals, cel.Unescape(val)) {
								v.viewErr(vw, p, CodeStateValue, "%q is not one of RuleSet %s's stateValues for %s (%s)", cel.Unescape(val), name, k, list)
							}
							continue
						}
						// An expression: each string it can result in (through ?:) is declared,
						// and so is each outcome a run.outcome result can be.
						res := v.programs[src].Results()
						for _, lit := range res.Strings {
							if !slices.Contains(vals, lit) {
								v.viewErr(vw, p, CodeStateValue, "can write %q, which is not one of RuleSet %s's stateValues for %s (%s)", lit, name, k, list)
							}
						}
						if !slices.Contains(res.Paths, pathRunOutcome) {
							continue
						}
						specs, outs, ok := v.writtenOutcomes(vw.entry.where)
						if !ok {
							specs = dispatched(rse)
							if outs, ok = v.outcomesOf(specs); !ok {
								continue
							}
						}
						for _, o := range outs {
							if !slices.Contains(vals, o) {
								v.viewWarn(vw, p, CodeStateValue, "writes run.outcome, and %s can end in %q, which is not one of RuleSet %s's stateValues for %s (%s)", strings.Join(specs, " or "), o, name, k, list)
							}
						}
					default:
						v.viewErr(vw, p, CodeStateValue, "%s is not one of RuleSet %s's stateValues for %s (%s): they are strings", fmt.Sprint(val), name, k, list)
					}
				}
			}
			if vw.entry.where == nil {
				continue
			}
			for _, cl := range vw.entry.where.Clauses() {
				for _, c := range cl {
					k, ok := stateKey(c.Path)
					if !ok || !valueOp(c.Op) {
						continue
					}
					list, vals, ok := declared(k)
					if !ok {
						continue
					}
					for _, s := range stringValues(c.Values) {
						if !slices.Contains(vals, s) {
							v.viewErr(vw, fieldPath{"spec", "where"}, CodeStateValue, "compares item.state.%s with %q, which is not one of RuleSet %s's stateValues for %s (%s)", k, s, name, k, list)
						}
					}
				}
			}
		}
	}
}
