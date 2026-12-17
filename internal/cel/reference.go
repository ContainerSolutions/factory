package cel

import (
	"slices"
	"strings"

	"github.com/google/cel-go/common/decls"
)

// Reference is the environment as the catalog reference shows it: its variables with the
// selections the field allow-list knows, and its functions and macros with their overloads.
// It is read from the Env itself (declarations, macros, allowList); only the one-line
// descriptions are written here, and a test fails when one is missing.
type Reference struct {
	Variables []VariableDoc `json:"variables"`
	Functions []FunctionDoc `json:"functions"`
}

// VariableDoc is one variable of the environment.
type VariableDoc struct {
	Name        string   `json:"name"`
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Fields      []string `json:"fields"`
}

// FunctionDoc is one function or macro.
type FunctionDoc struct {
	Name        string   `json:"name"`
	Signatures  []string `json:"signatures"`
	Description string   `json:"description"`
}

// variableDocs describe the variables, and vars (expanded before compiling, ExpandVars).
var variableDocs = map[string]string{
	VarEvent:    "The event being evaluated: id, type, source, repo, the object it is about, and the provider's fields (event.release, event.review, event.issue, …).",
	VarActor:    "Who caused the event: id, trust tier (actor.tier, from the Provider's trust), whether a bot or the factory itself.",
	VarItem:     "The work item the event belongs to: its state, run counters and runs by TaskSpec, links, and the pull requests and deploy observed on them.",
	VarRun:      "The run a factory.run.* event is about: its TaskSpec (run.spec), outcome, status, inputs, result and harness.",
	VarApproval: "The approval a factory.approval.* event is about (approvals are not supported yet).",
	VarProvider: "The Provider instance the event came from: name, type and labels.",
	VarParams:   "The rule's params after the RuleSet's defaults and overrides; usually written {{ params.<name> }}, substituted when the catalog loads.",
	VarInputs:   "A TaskSpec's inputs, in its \"=\" fields only (not in rules).",
	VarTask:     "The task being compiled, in a TaskSpec's \"=\" fields only: its id and target.",
	VarNow:      "The time of the evaluation. A where uses it only in a scheduled rule (on: [factory.schedule.tick]).",
	VarVars:     "The rule's vars: vars.<name> is the named expression, as if written in its place (where and \"=\" action values).",
}

// functionDocs describe the functions (custom and standard) and the macros, by name.
var functionDocs = map[string]string{
	// custom (functions.go)
	"count":       "item.count(spec) is how many runs of the TaskSpec the work item has had (item.counters), 0 when none.",
	"lastRun":     "item.lastRun(spec) is the work item's last run of the TaskSpec (from item.runs), null when none.",
	"hash":        "hash(s) is a stable non-negative int of s (FNV-1a), e.g. to spread work by repo.",
	"semver.bump": "semver.bump(from, to) is the most significant part that differs, major, minor or patch, or none (prerelease and build ignored).",
	"glob":        "glob(pattern, s) matches s against a pattern: *, a glob, re:<regex> or an exact string.",
	// standard
	"bool":                    "Converts a string or bool to bool.",
	"bytes":                   "Converts a string to bytes.",
	"contains":                "s.contains(sub) is true when s holds sub.",
	"double":                  "Converts a number or a string to double.",
	"duration":                "Parses a duration string such as \"90s\" or \"1h30m\".",
	"dyn":                     "Turns off type checking for its argument.",
	"endsWith":                "s.endsWith(suffix).",
	"first":                   "list.first() is the first element as an optional.",
	"last":                    "list.last() is the last element as an optional.",
	"getDate":                 "t.getDate([tz]) is the day of the month, 1-based.",
	"getDayOfMonth":           "t.getDayOfMonth([tz]) is the day of the month, 0-based.",
	"getDayOfWeek":            "t.getDayOfWeek([tz]) is the day of the week, 0 for Sunday.",
	"getDayOfYear":            "t.getDayOfYear([tz]) is the day of the year, 0-based.",
	"getFullYear":             "t.getFullYear([tz]) is the year.",
	"getHours":                "The hours of a timestamp ([tz]) or of a duration.",
	"getMilliseconds":         "The milliseconds of a timestamp ([tz]) or of a duration.",
	"getMinutes":              "The minutes of a timestamp ([tz]) or of a duration.",
	"getMonth":                "t.getMonth([tz]) is the month, 0 for January.",
	"getSeconds":              "The seconds of a timestamp ([tz]) or of a duration.",
	"hasValue":                "opt.hasValue() is true when the optional holds a value.",
	"in":                      "The in operator: x in list, or key in map.",
	"int":                     "Converts a number, string, timestamp or enum to int.",
	"matches":                 "s.matches(re) is true when the RE2 regex matches somewhere in s.",
	"optional.none":           "An empty optional.",
	"optional.of":             "optional.of(v) is an optional holding v.",
	"optional.ofNonZeroValue": "An optional holding v, empty when v is its type's zero value.",
	"optional.unwrap":         "optional.unwrap(list) is the values of the list's non-empty optionals.",
	"unwrapOpt":               "list.unwrapOpt() is the values of the list's non-empty optionals.",
	"or":                      "opt.or(other) is opt when it holds a value, else other.",
	"orValue":                 "opt.orValue(v) is opt's value, or v when it is empty, e.g. m[?'k'].orValue('').",
	"value":                   "opt.value() is the optional's value; an error when it is empty.",
	"size":                    "The length of a string, bytes, list or map.",
	"startsWith":              "s.startsWith(prefix).",
	"string":                  "Converts a value to string.",
	"timestamp":               "Parses an RFC 3339 timestamp string.",
	"type":                    "The type of a value.",
	"uint":                    "Converts a number or string to uint.",
	// macros
	"has":               "has(e.f) tests that a field or map key is present.",
	"all":               "True when the predicate holds for every element (or every index/key and value).",
	"exists":            "True when the predicate holds for some element.",
	"exists_one":        "True when the predicate holds for exactly one element.",
	"existsOne":         "exists_one, written existsOne.",
	"map":               "The list of the transform of each element, optionally only of those the filter keeps.",
	"filter":            "The elements the predicate holds for.",
	"transformList":     "A list of the transform of each (index, value), optionally filtered.",
	"transformMap":      "A map with each value transformed from (key, value), optionally filtered.",
	"transformMapEntry": "A map built from one {key: value} entry per element, e.g. list.transformMapEntry(i, v, {v.name: v}).",
	"optMap":            "opt.optMap(v, expr) transforms an optional's value; empty stays empty.",
	"optFlatMap":        "opt.optFlatMap(v, expr) is expr's optional for a held value; empty stays empty.",
}

// macroSignatures are how each macro is written, by name and argument count.
var macroSignatures = map[string]map[int]string{
	"has":               {1: "has(e.f) -> bool"},
	"all":               {2: "list.all(x, p) -> bool", 3: "e.all(i, v, p) -> bool"},
	"exists":            {2: "list.exists(x, p) -> bool", 3: "e.exists(i, v, p) -> bool"},
	"exists_one":        {2: "list.exists_one(x, p) -> bool", 3: "e.exists_one(i, v, p) -> bool"},
	"existsOne":         {3: "e.existsOne(i, v, p) -> bool"},
	"map":               {2: "list.map(x, f) -> list", 3: "list.map(x, p, f) -> list"},
	"filter":            {2: "list.filter(x, p) -> list"},
	"transformList":     {3: "e.transformList(i, v, f) -> list", 4: "e.transformList(i, v, p, f) -> list"},
	"transformMap":      {3: "e.transformMap(k, v, f) -> map", 4: "e.transformMap(k, v, p, f) -> map"},
	"transformMapEntry": {3: "e.transformMapEntry(i, v, {k: v}) -> map", 4: "e.transformMapEntry(i, v, p, {k: v}) -> map"},
	"optMap":            {2: "opt.optMap(v, f) -> optional"},
	"optFlatMap":        {2: "opt.optFlatMap(v, f) -> optional"},
}

// Reference returns the environment's reference: the variables in declaration order, then
// vars; the functions and macros (operators left out) sorted by name. A function or macro
// without a description gets none here; TestReferenceComplete fails on it.
func (e *Env) Reference() Reference {
	var out Reference
	for _, name := range append([]string{VarNow}, mapVars...) {
		typ := "map(string, dyn)"
		if name == VarNow {
			typ = "timestamp"
		}
		out.Variables = append(out.Variables, VariableDoc{
			Name: name, Type: typ, Description: variableDocs[name], Fields: fieldPaths(name, allowList[name]),
		})
	}
	out.Variables = append(out.Variables, VariableDoc{
		Name: VarVars, Type: "map(string, expression)", Description: variableDocs[VarVars], Fields: []string{},
	})
	byName := map[string]*FunctionDoc{}
	for name, fn := range e.env.Functions() {
		if isOperator(name) {
			continue
		}
		d := &FunctionDoc{Name: name, Description: functionDocs[name]}
		for _, o := range fn.OverloadDecls() {
			d.Signatures = append(d.Signatures, signature(name, o))
		}
		slices.Sort(d.Signatures)
		d.Signatures = slices.Compact(d.Signatures)
		byName[name] = d
	}
	for _, m := range e.env.Macros() {
		d := byName[m.Function()]
		if d == nil {
			d = &FunctionDoc{Name: m.Function(), Description: functionDocs[m.Function()]}
			byName[m.Function()] = d
		}
		sig := macroSignatures[m.Function()][m.ArgCount()]
		if sig == "" {
			sig = m.Function() + "(…)" // TestReferenceComplete fails on it
		}
		if !slices.Contains(d.Signatures, sig) {
			d.Signatures = append(d.Signatures, sig)
		}
	}
	for _, d := range byName {
		out.Functions = append(out.Functions, *d)
	}
	slices.SortFunc(out.Functions, func(a, b FunctionDoc) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// isOperator reports whether a declared function is an operator or internal (_+_, !_, -_,
// @in, cel.@mapInsert), which the reference leaves out.
func isOperator(name string) bool {
	return strings.ContainsAny(name[:1], "_!-") || strings.Contains(name, "@")
}

// signature writes an overload as name(args) -> result, a member one as recv.name(args).
func signature(name string, o *decls.OverloadDecl) string {
	args := o.ArgTypes()
	var b strings.Builder
	if o.IsMemberFunction() && len(args) > 0 {
		b.WriteString(args[0].String() + ".")
		args = args[1:]
	}
	b.WriteString(name + "(")
	for i, a := range args {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(a.String())
	}
	b.WriteString(") -> " + o.ResultType().String())
	return b.String()
}

// fieldPaths lists the selections the allow-list documents under a variable, sorted: a
// list's items as "[]", an open map's keys as "*".
func fieldPaths(prefix string, n *node) []string {
	out := []string{}
	var walk func(p string, n *node)
	walk = func(p string, n *node) {
		switch {
		case n == nil:
		case n.open:
			out = append(out, p+".*")
		case n.elem != nil:
			out = append(out, p+"[]")
			walk(p+"[]", n.elem)
		default:
			for k, c := range n.fields {
				out = append(out, p+"."+k)
				walk(p+"."+k, c)
			}
		}
	}
	walk(prefix, n)
	slices.Sort(out)
	return out
}
