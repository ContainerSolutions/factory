package catalog

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestCodeDocs fails when a Code* constant of errors.go has no codeDocs entry (or one is
// stale), when the table is out of code order, or when an entry leaves something unsaid.
func TestCodeDocs(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "errors.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var consts []string
	ast.Inspect(f, func(n ast.Node) bool {
		if vs, ok := n.(*ast.ValueSpec); ok && strings.HasPrefix(vs.Names[0].Name, "Code") {
			if lit, ok := vs.Values[0].(*ast.BasicLit); ok {
				v, _ := strconv.Unquote(lit.Value)
				consts = append(consts, v)
			}
		}
		return true
	})
	var documented []string
	for _, d := range codeDocs {
		documented = append(documented, d.Code)
		if d.Phase == "" || d.Summary == "" || d.Fix == "" || len(d.Severities) == 0 {
			t.Errorf("%s: %+v", d.Code, d)
		}
	}
	if !slices.Equal(consts, documented) {
		t.Errorf("codeDocs %v\nwant the constants in order %v", documented, consts)
	}
	num := func(c string) int { n, _ := strconv.Atoi(strings.TrimPrefix(c, "CAT")); return n }
	if !slices.IsSortedFunc(documented, func(a, b string) int { return num(a) - num(b) }) {
		t.Errorf("codeDocs out of code order: %v", documented)
	}
}
