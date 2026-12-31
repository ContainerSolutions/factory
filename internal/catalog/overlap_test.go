package catalog

import (
	"slices"
	"strings"
	"testing"

	"github.com/ContainerSolutions/factory/internal/patterns"
)

// overlapGate is a RuleSet that selects a gate for the repos of its scope: the base of the
// RuleSets TestOverlapExclude compares.
const overlapGate = `kind: Rule
metadata: { name: gate, labels: { pack: gates } }
spec:
  providerSelector: { matchLabels: { family: github } }
  on: ["*"]
  priority: 1000
  final: true
  where: "has(item.state.work)"
  actions: []
---
kind: RuleSet
metadata: { name: gated }
spec:
  providerSelector: { matchLabels: { family: github } }
  scope: SCOPE
  rules: { selector: { matchLabels: { pack: gates } } }
  stateKeys: [work]
`

// TestOverlapExclude: a repo glob that the other RuleSet's exclude certainly covers is no
// overlap, for the shared rule (CAT1200), the order tie (CAT1202) and the pipeline's
// alsoEvaluated alike; when it isn't certain, the warnings stay. Each case runs with the two
// RuleSets' names both ways round.
func TestOverlapExclude(t *testing.T) {
	const plugins = `{ repos: ["org/plugin-*"] }`
	tests := []struct {
		name    string
		a, b    string // the two scopes
		gate    string // the gate RuleSet's scope; plugins when empty
		overlap bool
	}{
		{name: "narrower glob excluded", a: `{ repos: ["org/plugin-*"], exclude: ["org/plugin-*-policies"] }`, b: `{ repos: ["org/plugin-*-policies"] }`},
		{name: "no exclude", a: plugins, b: `{ repos: ["org/plugin-*-policies"] }`, overlap: true},
		{name: "wider glob excluded", a: `{ repos: ["org/plugin-*"], exclude: ["org/plugin-a*"] }`, b: `{ repos: ["org/plugin-a*-policies"] }`},
		{name: "part of the other scope excluded", a: `{ repos: ["org/plugin-*"], exclude: ["org/plugin-a*-policies"] }`, b: `{ repos: ["org/plugin-*-policies"] }`, overlap: true},
		{name: "one of two repos not excluded", a: `{ repos: ["org/plugin-*"], exclude: ["org/plugin-*-policies"] }`, b: `{ repos: ["org/plugin-*-policies", "org/plugin-a"] }`, overlap: true},
		{name: "each repo excluded by its own glob", a: `{ repos: ["org/plugin-*"], exclude: ["org/plugin-a", "org/plugin-*-policies"] }`, b: `{ repos: ["org/plugin-*-policies", "org/plugin-a"] }`},
		{name: "literal repo excluded", a: `{ repos: ["org/plugin-*"], exclude: ["org/plugin-a"] }`, b: `{ repos: ["org/plugin-a"] }`},
		{name: "literal repo excluded by a regex", a: `{ repos: ["org/plugin-*"], exclude: ["re:-a$"] }`, b: `{ repos: ["org/plugin-a"] }`},
		{name: "another literal repo excluded", a: `{ repos: ["org/plugin-*"], exclude: ["org/plugin-b"] }`, b: `{ repos: ["org/plugin-a"] }`, overlap: true},
		{name: "question mark matches only the text", a: `{ repos: ["org/plugin-*"], exclude: ["org/plugin-a?"] }`, b: `{ repos: ["org/plugin-a*"] }`, overlap: true},
		{name: "regex matches only the text", a: `{ repos: ["org/plugin-*"], exclude: ['re:^org/plugin-\*$'] }`, b: plugins, overlap: true},
		{name: "star matches only the braces' text", a: `{ repos: ["org/plugin-*"], exclude: ["org/plugin-*b*"] }`, b: `{ repos: ["org/plugin-{a,b}"] }`, overlap: true},
		{name: "everything but the other scope", a: `{ exclude: ["org/plugin-*"] }`, b: plugins, gate: "{}"},
		{name: "exclude of the narrower scope", a: plugins, b: `{ repos: ["org/plugin-a*"], exclude: ["org/plugin-ab"] }`, overlap: true},
		// Several globs in a scope: org/b-x is in both, though the texts of org/b-* and org/*-x don't match.
		{name: "exclude covers only the pair whose texts match", a: `{ repos: ["org/a-x", "org/b-*"] }`, b: `{ repos: ["org/*-x"], exclude: ["org/a-*"] }`, gate: "{}", overlap: true},
		{name: "only globs whose texts do not match", a: `{ repos: ["org/b-*"] }`, b: `{ repos: ["org/*-x"], exclude: ["org/a-*"] }`, gate: "{}"},
		{name: "every other pair is disjoint", a: `{ repos: ["org/plugin-*", "org/agent", "org/api-*"], exclude: ["org/plugin-*-policies"] }`, b: `{ repos: ["org/plugin-*-policies", "org/ui"] }`, gate: "{}"},
		{name: "every other pair is disjoint globs", a: `{ repos: ["org/plugin-*", "org/api-*"], exclude: ["org/plugin-*-policies"] }`, b: `{ repos: ["org/plugin-*-policies", "org/ui-*"] }`, gate: "{}"},
		// An exclude takes out no channel.
		{name: "same channel", a: `{ repos: ["org/plugin-*"], exclude: ["org/plugin-a"], channels: ["#c"] }`, b: `{ repos: ["org/plugin-a"], channels: ["#c"] }`, overlap: true},
		{name: "other channels", a: `{ repos: ["org/plugin-*"], exclude: ["org/plugin-a"], channels: ["#c"] }`, b: `{ repos: ["org/plugin-a"], channels: ["#d"] }`},
		{name: "channels in one scope only", a: `{ repos: ["org/plugin-*"], exclude: ["org/plugin-a"], channels: ["#c"] }`, b: `{ repos: ["org/plugin-a"] }`},
	}
	for _, tt := range tests {
		for _, names := range [][2]string{{"first", "second"}, {"second", "first"}} {
			t.Run(tt.name+"/"+names[0], func(t *testing.T) {
				gate := tt.gate
				if gate == "" {
					gate = plugins
				}
				// Both select work-on-issue; only b selects check-work, which reads the state
				// work-on-issue sets.
				ruleSet := func(name, scope, rules string) string {
					return strings.NewReplacer("name: rs }", "name: "+name+" }", `{ repos: ["org/*"] }`, scope, "rules: {", "rules: { "+rules).Replace(base["rulesets/rs.yaml"])
				}
				c, errs := LoadDir(fsWith(map[string]string{
					"rulesets/rs.yaml":    "",
					"rulesets/gated.yaml": strings.Replace(overlapGate, "SCOPE", gate, 1),
					"rulesets/a.yaml":     ruleSet(names[0], tt.a, ""),
					"rulesets/b.yaml":     ruleSet(names[1], tt.b, "refs: [check-work],"),
					"rules/check.yaml":    "kind: Rule\nmetadata: { name: check-work }\nspec:\n" + ruleHead + "  where: \"!has(item.state.work)\"\n  actions: [{ set: { work: checked } }]\n",
				}), Options{})
				var want []string
				if tt.overlap {
					want = []string{CodeOrderTie, CodeOverlap} // by line
				}
				var got []string
				for _, e := range errs {
					got = append(got, e.Code)
				}
				if !slices.Equal(got, want) {
					t.Fatalf("codes %v, want %v:\n%s", got, want, format(errs))
				}
				for _, p := range Pipelines(c) {
					if p.RuleSet == "gated" {
						continue
					}
					if also := len(p.AlsoEvaluated) > 0; also != tt.overlap {
						t.Errorf("%s: alsoEvaluated %+v, want any: %v", p.RuleSet, p.AlsoEvaluated, tt.overlap)
					}
					if len(p.Gates) != 1 || p.Gates[0].From != "gated" {
						t.Errorf("%s: gates %+v, want gated's: it is the base", p.RuleSet, p.Gates)
					}
				}
			})
		}
	}
}

// TestExcludeOverlapAgreesWithEngine: when an exclude is what makes two scopes not overlap, the
// engine (MatchRepo) never holds a repo in both; and an exclude never adds an overlap.
func TestExcludeOverlapAgreesWithEngine(t *testing.T) {
	compile := func(globs ...string) []patterns.Pattern {
		return compilePatterns(globs, func(_ int, err error) { t.Fatal(err) })
	}
	globs := []string{
		"*", "org/*", "org/a", "org/a*", "org/a?", "org/*b", "org/a*b", "org/a-*", "org/{a,b}", "org/{a,b}*", "org/*b*", "org/**",
		`org/a\*`, `org/\a*`, `org/a\?`, "re:^org/a", `re:^org/a\*$`, "re:b$", "other/*", "*/a",
	}
	// A scope has one of globs, or two of several.
	several := []string{"org/a", "org/a-x", "org/a-*", "org/b-*", "org/*-x", "org/a*", "org/{a,b}-x", "re:-x$", "other/*"}
	repos := []string{
		"org/a", "org/b", "org/ab", "org/abb", "org/ac", "org/a-", "org/a-b", "org/a-c", "org/a-x", "org/b-x", "org/b-c", "org/c-x",
		"org/a*", "org/a?", "org/c", "org/ba", "org/a/b", "org/{a,b}", "org/", "other/a", "other/b", "other/a-x", "other/org/a",
	}
	var lists, excludes [][]patterns.Pattern
	for _, g := range globs {
		lists = append(lists, compile(g))
		excludes = append(excludes, compile(g))
	}
	for i, g := range several {
		for _, h := range several[i+1:] {
			lists = append(lists, compile(g, h))
		}
	}
	apart := map[int]int{} // by the number of globs of the two scopes
	for _, x := range lists {
		for _, y := range lists {
			before := scopesOverlap(CompiledScope{Repos: x}, CompiledScope{Repos: y})
			for _, ex := range excludes {
				a, b := CompiledScope{Repos: x, Exclude: ex}, CompiledScope{Repos: y}
				got := scopesOverlap(a, b)
				if got != scopesOverlap(b, a) {
					t.Errorf("repos %v exclude %v, repos %v: the answer depends on the order", x, ex, y)
				}
				if got && !before {
					t.Errorf("repos %v exclude %v, repos %v: overlap only with the exclude", x, ex, y)
				}
				if got || !before {
					continue // two globs whose texts don't match are no overlap, whatever the exclude
				}
				apart[len(x)+len(y)]++
				for _, r := range repos {
					if a.MatchRepo(r) && b.MatchRepo(r) {
						t.Errorf("repos %v exclude %v, repos %v: no overlap, but both hold %s", x, ex, y, r)
					}
				}
			}
		}
	}
	for n := 2; n <= 4; n++ {
		if apart[n] == 0 {
			t.Errorf("no exclude kept two scopes with %d globs apart", n)
		}
	}
}
