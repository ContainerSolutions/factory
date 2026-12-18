package cel

import (
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/operators"
	"github.com/google/cel-go/common/types"
)

// Comparison operators a Comparison can hold.
const (
	OpEq     = "=="
	OpNe     = "!="
	OpIn     = "in"
	OpHas    = "has"
	OpNotHas = "!has"
	OpLt     = "<"
	OpLe     = "<="
	OpGt     = ">"
	OpGe     = ">="
)

// CountPath is the Path of a comparison of item.count('<spec>'); Arg holds the spec.
const CountPath = "item.count"

// Comparison is one test of a where, read statically: a field path compared with literals
// (`run.spec == 'merge'`, `run.outcome in ['a', 'b']`, `item.count('implement') < 3`), or a
// presence test (`has(item.state.plan)`).
type Comparison struct {
	// Path is the field, dotted from its variable: "run.outcome", "item.state.review"
	// (item.state['review'] reads the same), or CountPath.
	Path string
	// Arg is item.count's TaskSpec when Path is CountPath.
	Arg string
	// Op is one of the Op constants, with the path on the left: `3 > item.count('x')` reads
	// as `item.count('x') < 3`.
	Op string
	// Values are the literals compared with (string, int64, uint64, float64 or bool); none
	// for has and !has.
	Values []any
}

// Clause is a conjunction of comparisons.
type Clause []Comparison

// maxClauses bounds Clauses' expansion of a where into a disjunction.
const maxClauses = 64

// Clauses reads the where as a disjunction of conjunctions, through &&, || and parentheses,
// keeping the comparisons of a field with literals. A ternary whose condition is one equality
// (`event.type == 'factory.run.failed' ? a : b`) reads as `(cond && a) || (!cond && b)`, the
// negated condition its inequality; any other ternary is unread. A test it can't read (a function call, a
// macro over a list, a negated group, arithmetic) is left out of its clause, so a clause may
// accept more than the where does: callers read a field the clause doesn't constrain as
// "any". An empty where is one empty clause. Past maxClauses, the result is one empty clause.
func (p *Program) Clauses() []Clause {
	if p == nil || p.ast == nil {
		return []Clause{{}}
	}
	out, ok := clauses(p.ast.NativeRep().Expr())
	if !ok {
		return []Clause{{}}
	}
	return out
}

// unread is the clauses of a test Clauses can't read: one clause that constrains nothing.
func unread() []Clause { return []Clause{{}} }

// clauses reads e; false when the expansion passes maxClauses.
func clauses(e ast.Expr) ([]Clause, bool) {
	if e.Kind() == ast.SelectKind && e.AsSelect().IsTestOnly() {
		if path, ok := fieldPath(e.AsSelect().Operand()); ok {
			return []Clause{{{Path: path + "." + e.AsSelect().FieldName(), Op: OpHas}}}, true
		}
		return unread(), true
	}
	if e.Kind() != ast.CallKind {
		return unread(), true
	}
	c := e.AsCall()
	args := c.Args()
	switch c.FunctionName() {
	case operators.LogicalAnd, operators.LogicalOr:
		if len(args) != 2 {
			return unread(), true
		}
		left, ok := clauses(args[0])
		if !ok {
			return nil, false
		}
		right, ok := clauses(args[1])
		if !ok {
			return nil, false
		}
		if c.FunctionName() == operators.LogicalOr {
			out := append(left, right...)
			return out, len(out) <= maxClauses
		}
		return and(left, right)
	case operators.Conditional:
		return conditional(args)
	case operators.LogicalNot:
		if len(args) == 1 && args[0].Kind() == ast.SelectKind && args[0].AsSelect().IsTestOnly() {
			if path, ok := fieldPath(args[0].AsSelect().Operand()); ok {
				return []Clause{{{Path: path + "." + args[0].AsSelect().FieldName(), Op: OpNotHas}}}, true
			}
		}
		return unread(), true
	}
	if cmp, ok := comparison(c); ok {
		return []Clause{{cmp}}, true
	}
	return unread(), true
}

// and is the conjunction of two disjunctions; false past maxClauses.
func and(left, right []Clause) ([]Clause, bool) {
	if len(left)*len(right) > maxClauses {
		return nil, false
	}
	out := make([]Clause, 0, len(left)*len(right))
	for _, l := range left {
		for _, r := range right {
			out = append(out, append(append(Clause{}, l...), r...))
		}
	}
	return out, true
}

// conditional reads `cond ? a : b` as `(cond && a) || (!cond && b)` when cond is one == or !=
// of a field with a literal, so !cond is its opposite; else the ternary is unread.
func conditional(args []ast.Expr) ([]Clause, bool) {
	if len(args) != 3 {
		return unread(), true
	}
	// Only a condition that is itself one comparison: clauses would drop the tests it can't
	// read, and the else branch would then be narrowed by a condition only partly read.
	if args[0].Kind() != ast.CallKind {
		return unread(), true
	}
	cmp, ok := comparison(args[0].AsCall())
	if !ok || (cmp.Op != OpEq && cmp.Op != OpNe) {
		return unread(), true
	}
	neg := cmp
	neg.Op = map[string]string{OpEq: OpNe, OpNe: OpEq}[cmp.Op]
	branches := [2][]Clause{{{cmp}}, {{neg}}}
	var out []Clause
	for i, e := range args[1:] {
		body, ok := clauses(e)
		if !ok {
			return nil, false
		}
		got, ok := and(branches[i], body)
		if !ok {
			return nil, false
		}
		out = append(out, got...)
	}
	return out, len(out) <= maxClauses
}

// flipped is the operator with its operands swapped.
var flipped = map[string]string{OpEq: OpEq, OpNe: OpNe, OpLt: OpGt, OpLe: OpGe, OpGt: OpLt, OpGe: OpLe}

var celOps = map[string]string{
	operators.Equals: OpEq, operators.NotEquals: OpNe,
	operators.Less: OpLt, operators.LessEquals: OpLe, operators.Greater: OpGt, operators.GreaterEquals: OpGe,
}

// comparison reads `<field> <op> <literal>` (either way round) and `<field> in [<literals>]`.
func comparison(c ast.CallExpr) (Comparison, bool) {
	args := c.Args()
	if len(args) != 2 {
		return Comparison{}, false
	}
	if c.FunctionName() == operators.In {
		lhs, ok := operand(args[0])
		if !ok || args[1].Kind() != ast.ListKind {
			return Comparison{}, false
		}
		var vals []any
		for _, el := range args[1].AsList().Elements() {
			v, ok := literal(el)
			if !ok {
				return Comparison{}, false
			}
			vals = append(vals, v)
		}
		lhs.Op, lhs.Values = OpIn, vals
		return lhs, true
	}
	op, ok := celOps[c.FunctionName()]
	if !ok {
		return Comparison{}, false
	}
	if lhs, ok := operand(args[0]); ok {
		if v, ok := literal(args[1]); ok {
			lhs.Op, lhs.Values = op, []any{v}
			return lhs, true
		}
	}
	if rhs, ok := operand(args[1]); ok {
		if v, ok := literal(args[0]); ok {
			rhs.Op, rhs.Values = flipped[op], []any{v}
			return rhs, true
		}
	}
	return Comparison{}, false
}

// operand reads a field path, or item.count('<spec>').
func operand(e ast.Expr) (Comparison, bool) {
	if e.Kind() == ast.CallKind {
		c := e.AsCall()
		if c.FunctionName() == "count" && c.IsMemberFunction() && len(c.Args()) == 1 {
			if t, ok := fieldPath(c.Target()); ok && t == VarItem {
				if s, ok := literal(c.Args()[0]); ok {
					if spec, ok := s.(string); ok {
						return Comparison{Path: CountPath, Arg: spec}, true
					}
				}
			}
		}
	}
	path, ok := fieldPath(e)
	if !ok {
		return Comparison{}, false
	}
	return Comparison{Path: path}, true
}

// fieldPath reads ident(.field | ['key'])*, the path of a field of an environment variable.
func fieldPath(e ast.Expr) (string, bool) {
	switch e.Kind() {
	case ast.IdentKind:
		name := e.AsIdent()
		if _, ok := allowList[name]; ok || name == VarParams {
			return name, true
		}
		return "", false
	case ast.SelectKind:
		s := e.AsSelect()
		if s.IsTestOnly() {
			return "", false
		}
		base, ok := fieldPath(s.Operand())
		if !ok {
			return "", false
		}
		return base + "." + s.FieldName(), true
	case ast.CallKind:
		c := e.AsCall()
		if c.FunctionName() != operators.Index || len(c.Args()) != 2 {
			return "", false
		}
		base, ok := fieldPath(c.Args()[0])
		if !ok {
			return "", false
		}
		key, ok := literal(c.Args()[1])
		if s, isString := key.(string); ok && isString {
			return base + "." + s, true
		}
	}
	return "", false
}

// literal reads a constant.
func literal(e ast.Expr) (any, bool) {
	if e.Kind() != ast.LiteralKind {
		return nil, false
	}
	switch v := e.AsLiteral().(type) {
	case types.String:
		return string(v), true
	case types.Int:
		return int64(v), true
	case types.Uint:
		return uint64(v), true
	case types.Double:
		return float64(v), true
	case types.Bool:
		return bool(v), true
	}
	return nil, false
}
