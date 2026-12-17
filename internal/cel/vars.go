package cel

import (
	"errors"
	"fmt"
	"strings"
)

// VarVars is the name rules use for their vars: vars.<name> in a where or a "=" action value.
// It is not a variable of the environment: ExpandVars replaces each use with the var's
// expression before the expression is compiled.
const VarVars = "vars"

// Errors of ExpandVars.
var (
	ErrUnknownVar = errors.New("unknown var")
	ErrVarsUse    = errors.New("vars is only used as vars.<name>")
)

// ExpandVars returns src with every vars.<name> outside string literals replaced by the
// named expression of vars, in parentheses. Expanding before compiling keeps a var lazy (it
// is evaluated only where the expression reaches it, as if written there), lets the cost
// estimate and the static clause reader see through it, and needs nothing at evaluation.
// The expressions are not expanded in turn: a caller that forbids vars inside vars checks them
// with ExpandVars(expr, nil). A name vars doesn't hold is ErrUnknownVar; vars used any other
// way (vars['x'], a bare vars) is ErrVarsUse.
func ExpandVars(src string, vars map[string]string) (string, error) {
	if !strings.Contains(src, VarVars) {
		return src, nil
	}
	var b strings.Builder
	for i := 0; i < len(src); {
		c := src[i]
		switch {
		case c == '\'' || c == '"':
			end := skipString(src, i)
			b.WriteString(src[i:end])
			i = end
		case isIdentStart(c) && (i == 0 || (!isIdentChar(src[i-1]) && src[i-1] != '.')):
			j := i + 1
			for j < len(src) && isIdentChar(src[j]) {
				j++
			}
			if src[i:j] != VarVars {
				b.WriteString(src[i:j])
				i = j
				continue
			}
			k := j + 1
			if j >= len(src) || src[j] != '.' || k >= len(src) || !isIdentStart(src[k]) {
				return "", fmt.Errorf("%w (at offset %d)", ErrVarsUse, i)
			}
			for k < len(src) && isIdentChar(src[k]) {
				k++
			}
			name := src[j+1 : k]
			expr, ok := vars[name]
			if !ok {
				return "", fmt.Errorf("%w %q (the rule's vars: %s)", ErrUnknownVar, name, varNames(vars))
			}
			b.WriteString("(" + strings.TrimSpace(expr) + ")")
			i = k
		default:
			b.WriteByte(c)
			i++
		}
	}
	return b.String(), nil
}

// skipString returns the index just past the string literal that starts at src[i] (a quote):
// single or triple quoted, raw (r or R prefix: no escapes) or not. An unterminated literal
// runs to the end; the compiler reports it.
func skipString(src string, i int) int {
	q := src[i]
	raw := i > 0 && (src[i-1] == 'r' || src[i-1] == 'R') && (i == 1 || !isIdentChar(src[i-2]) || src[i-2] == 'b' || src[i-2] == 'B')
	delim := string(q)
	if strings.HasPrefix(src[i:], strings.Repeat(delim, 3)) {
		delim = strings.Repeat(delim, 3)
	}
	for j := i + len(delim); j < len(src); j++ {
		if src[j] == '\\' && !raw {
			j++
			continue
		}
		if strings.HasPrefix(src[j:], delim) {
			return j + len(delim)
		}
	}
	return len(src)
}

func isIdentStart(c byte) bool { return c == '_' || (c|0x20 >= 'a' && c|0x20 <= 'z') }
func isIdentChar(c byte) bool  { return isIdentStart(c) || (c >= '0' && c <= '9') }

func varNames(vars map[string]string) string {
	if len(vars) == 0 {
		return "none"
	}
	return strings.Join(sortedKeys(toAny(vars)), ", ")
}

func toAny(m map[string]string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
