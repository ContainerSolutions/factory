package cel

import (
	"slices"

	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/operators"
	"github.com/google/cel-go/common/types"
)

// Results are what a value expression can evaluate to, read statically through conditionals
// (`c ? a : b`, nested, parenthesised): its string literals and the field paths it returns as
// they are (`run.outcome`), each once. Other is true when some result is anything else (a call,
// arithmetic, a list), which a caller reads as "unknown".
type Results struct {
	Strings []string
	Paths   []string
	Other   bool
}

// Results reads the program's possible results.
func (p *Program) Results() Results {
	var r Results
	if p == nil || p.ast == nil {
		r.Other = true
		return r
	}
	r.add(p.ast.NativeRep().Expr())
	return r
}

func (r *Results) add(e ast.Expr) {
	if e.Kind() == ast.CallKind && e.AsCall().FunctionName() == operators.Conditional && len(e.AsCall().Args()) == 3 {
		r.add(e.AsCall().Args()[1])
		r.add(e.AsCall().Args()[2])
		return
	}
	if e.Kind() == ast.LiteralKind {
		if s, ok := e.AsLiteral().(types.String); ok {
			if !slices.Contains(r.Strings, string(s)) {
				r.Strings = append(r.Strings, string(s))
			}
			return
		}
	}
	if path, ok := fieldPath(e); ok {
		if !slices.Contains(r.Paths, path) {
			r.Paths = append(r.Paths, path)
		}
		return
	}
	r.Other = true
}
