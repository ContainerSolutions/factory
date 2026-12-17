package catalog

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/invopop/jsonschema"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/cel"
)

// Reference is the catalog language as this binary knows it (GET /catalog/reference,
// factory catalog reference): every config kind's fields, read from the kinds' JSON Schemas
// (whose descriptions are the v1alpha1 doc comments), the rule phases, the CEL environment
// (cel.Env.Reference) and the codes (Codes). Nothing in it is written twice.
type Reference struct {
	Kinds  []KindDoc     `json:"kinds"`
	Phases []PhaseDoc    `json:"phases"`
	CEL    cel.Reference `json:"cel"`
	Codes  []CodeDoc     `json:"codes"`
}

// KindDoc is one kind and its fields, depth first in the schema's order.
type KindDoc struct {
	Kind        string     `json:"kind"`
	Description string     `json:"description"`
	Fields      []FieldDoc `json:"fields"`
}

// FieldDoc is one field: its path from the document's root ("[]" a list's items, "*" a map's
// values), its JSON type (alternatives joined by " | "), whether its parent requires it, the
// values it may take, its default and its description.
type FieldDoc struct {
	Path        string   `json:"path"`
	Type        string   `json:"type"`
	Required    bool     `json:"required"`
	Enum        []string `json:"enum,omitzero"`
	Default     any      `json:"default,omitzero"`
	Description string   `json:"description"`
}

// PhaseDoc is a rule phase and its band of priorities; Min or Max is nil when unbounded.
type PhaseDoc struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Band        string `json:"band"`
	Min         *int   `json:"min,omitzero"`
	Max         *int   `json:"max,omitzero"`
	Default     int    `json:"default"`
}

// BuildReference builds the reference from the generated schemas, the phases, a new CEL
// environment and the code table.
func BuildReference() (*Reference, error) {
	files, err := v1alpha1.Schemas()
	if err != nil {
		return nil, fmt.Errorf("generate the v1alpha1 schemas: %w", err)
	}
	ref := &Reference{Codes: Codes()}
	for _, kind := range v1alpha1.ConfigKinds() {
		var s jsonschema.Schema
		if err := json.Unmarshal(files[v1alpha1.SchemaFile(kind)], &s); err != nil {
			return nil, fmt.Errorf("the %s schema: %w", kind, err)
		}
		w := fieldWalker{defs: s.Definitions, kind: kind}
		w.object("", &s, nil)
		ref.Kinds = append(ref.Kinds, KindDoc{Kind: kind, Description: s.Description, Fields: w.fields})
	}
	for _, p := range v1alpha1.Phases() {
		b, _ := v1alpha1.PhaseBand(p)
		d := PhaseDoc{Name: string(p), Band: b.String(), Default: b.Default,
			Description: v1alpha1.Doc("Phase" + strings.ToUpper(string(p[:1])) + string(p[1:]))}
		if b.Min != math.MinInt {
			d.Min = &b.Min
		}
		if b.Max != math.MaxInt {
			d.Max = &b.Max
		}
		ref.Phases = append(ref.Phases, d)
	}
	env, err := cel.NewEnv()
	if err != nil {
		return nil, err
	}
	ref.CEL = env.Reference()
	return ref, nil
}

// fieldWalker flattens a kind's schema into its fields.
type fieldWalker struct {
	defs   jsonschema.Definitions
	kind   string
	fields []FieldDoc
}

// resolve follows a $ref into the definitions.
func (w *fieldWalker) resolve(s *jsonschema.Schema) (*jsonschema.Schema, string) {
	if s == nil || s.Ref == "" {
		return s, ""
	}
	name := strings.TrimPrefix(s.Ref, "#/$defs/")
	return w.defs[name], name
}

// object adds the properties of s (resolved), and of the object alternatives of its anyOf
// and oneOf (ExprOr's object form, a Template body's {blocks}), under prefix. seen holds the
// definitions on the path, so a recursive type stops.
func (w *fieldWalker) object(prefix string, s *jsonschema.Schema, seen []string) {
	s, name := w.resolve(s)
	if s == nil || (name != "" && slices.Contains(seen, name)) {
		return
	}
	if name != "" {
		seen = append(seen, name)
	}
	if s.Properties != nil {
		for p := s.Properties.Oldest(); p != nil; p = p.Next() {
			w.field(join(prefix, p.Key), p.Value, slices.Contains(s.Required, p.Key), seen)
		}
	}
	for _, alt := range append(slices.Clone(s.AnyOf), s.OneOf...) {
		if r, _ := w.resolve(alt); r != nil && r.Properties != nil {
			w.object(prefix, alt, seen)
		}
	}
	if s.Items != nil {
		w.object(prefix+"[]", s.Items, seen)
	}
	if v := mapValues(s); v != nil {
		w.object(prefix+".*", v, seen)
	}
}

// runtimeOnly are the metadata fields the store sets on runtime objects; a catalog object
// leaves them unset, so the reference doesn't list them.
var runtimeOnly = []string{"metadata.resourceVersion", "metadata.createdAt"}

// field adds one field, then what is under it.
func (w *fieldWalker) field(path string, s *jsonschema.Schema, required bool, seen []string) {
	r, _ := w.resolve(s)
	if r == nil || slices.ContainsFunc(runtimeOnly, func(m string) bool { return path == m || strings.HasSuffix(path, "]."+m) }) {
		return
	}
	desc := s.Description
	if desc == "" {
		desc = r.Description
	}
	if items, _ := w.resolve(r.Items); desc == "" && items != nil {
		desc = items.Description // a list of a described type: actions, members
	}
	f := FieldDoc{Path: path, Type: w.typeOf(r), Required: required, Enum: w.enum(r), Default: r.Default, Description: desc}
	if f.Default == nil {
		f.Default = s.Default
	}
	w.fields = append(w.fields, f)
	w.object(path, s, seen)
}

// typeOf is the field's JSON type, or its alternatives' types joined by " | ".
func (w *fieldWalker) typeOf(s *jsonschema.Schema) string {
	switch {
	case s.Type != "":
		return s.Type
	case s.Properties != nil:
		return "object"
	case s.Const != nil:
		return "string"
	}
	var types []string
	for _, alt := range append(slices.Clone(s.AnyOf), s.OneOf...) {
		r, _ := w.resolve(alt)
		if r == nil {
			continue
		}
		if t := w.typeOf(r); t != "" && !slices.Contains(types, t) {
			types = append(types, t)
		}
	}
	if len(types) == 0 {
		return "any"
	}
	return strings.Join(types, " | ")
}

// enum is the values a field (or a list's items) may take: its enum and consts, also through
// anyOf (an "on" item is an event type or "*").
func (w *fieldWalker) enum(s *jsonschema.Schema) []string {
	if s.Type == "array" && s.Items != nil {
		s, _ = w.resolve(s.Items)
	}
	if s == nil {
		return nil
	}
	var out []string
	for _, v := range s.Enum {
		out = append(out, fmt.Sprint(v))
	}
	if s.Const != nil {
		out = append(out, fmt.Sprint(s.Const))
	}
	for _, alt := range s.AnyOf {
		if r, _ := w.resolve(alt); r != nil && (r.Enum != nil || r.Const != nil) {
			out = append(out, w.enum(r)...)
		}
	}
	return out
}

// mapValues is the schema of a map's values, nil when s isn't a map of objects or lists.
func mapValues(s *jsonschema.Schema) *jsonschema.Schema {
	v := s.AdditionalProperties
	if v == nil || (v.Ref == "" && v.Properties == nil && v.Items == nil && v.AdditionalProperties == nil) {
		return nil
	}
	return v
}

func join(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}
