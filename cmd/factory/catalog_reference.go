package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/ContainerSolutions/factory/internal/catalog"
)

// factory catalog reference prints the catalog language as this binary knows it
// (catalog.BuildReference, what GET /catalog/reference serves): every kind's fields, the rule
// phases, the CEL environment and the validation codes. It needs no catalog and no server.
// One topic narrows it: a kind (rule, taskspec, …), phases, cel, codes or a code (CAT200).

func catalogReferenceUsage(w io.Writer) {
	fmt.Fprintln(w, "usage: factory catalog reference [kind|phases|cel|codes|CATnnn] [-o text|json]")
}

func runCatalogReference(args []string, stdout, stderr io.Writer) int {
	fl := flag.NewFlagSet("factory catalog reference", flag.ContinueOnError)
	fl.SetOutput(stderr)
	format := fl.String("o", "text", "output format: text or json")
	fl.Usage = func() { catalogReferenceUsage(stderr); fl.PrintDefaults() }
	// The topic may come before or after -o.
	var topic string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		topic, args = args[0], args[1:]
	}
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitValid
		}
		return exitUsage
	}
	if topic == "" && fl.NArg() == 1 {
		topic = fl.Arg(0)
	} else if fl.NArg() > 0 {
		fmt.Fprintf(stderr, "factory catalog reference: unexpected arguments %v\n", fl.Args())
		return exitUsage
	}
	if *format != "text" && *format != "json" {
		fmt.Fprintf(stderr, "factory catalog reference: -o must be text or json, not %q\n", *format)
		return exitUsage
	}
	ref, err := catalog.BuildReference()
	if err != nil {
		fmt.Fprintf(stderr, "factory catalog reference: %v\n", err)
		return exitUsage
	}
	part, text, ok := referencePart(ref, topic)
	if !ok {
		fmt.Fprintf(stderr, "factory catalog reference: %q is not a kind, phases, cel, codes or a code\n", topic)
		catalogReferenceUsage(stderr)
		return exitUsage
	}
	out := text
	if *format == "json" {
		b, err := json.MarshalIndent(part, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "factory catalog reference: %v\n", err)
			return exitUsage
		}
		out = string(b) + "\n"
	}
	if _, err := io.WriteString(stdout, out); err != nil {
		return exitUsage
	}
	return exitValid
}

// referencePart is the part of the reference a topic selects, as a value (for JSON) and as
// text; ok is false for an unknown topic.
func referencePart(ref *catalog.Reference, topic string) (part any, text string, ok bool) {
	var b strings.Builder
	switch t := strings.ToLower(topic); t {
	case "":
		for _, k := range ref.Kinds {
			writeKind(&b, k)
		}
		writePhases(&b, ref.Phases)
		writeCEL(&b, ref)
		writeCodes(&b, ref.Codes)
		return ref, b.String(), true
	case "phases":
		writePhases(&b, ref.Phases)
		return ref.Phases, b.String(), true
	case "cel":
		writeCEL(&b, ref)
		return ref.CEL, b.String(), true
	case "codes":
		writeCodes(&b, ref.Codes)
		return ref.Codes, b.String(), true
	default:
		for _, k := range ref.Kinds {
			if strings.ToLower(k.Kind) == t {
				writeKind(&b, k)
				if k.Kind == "Rule" {
					writePhases(&b, ref.Phases)
				}
				return k, b.String(), true
			}
		}
		for _, c := range ref.Codes {
			if strings.ToLower(c.Code) == t {
				writeCodes(&b, []catalog.CodeDoc{c})
				return c, b.String(), true
			}
		}
	}
	return nil, "", false
}

func writeKind(b *strings.Builder, k catalog.KindDoc) {
	fmt.Fprintf(b, "%s\n  %s\n\n", k.Kind, k.Description)
	for _, f := range k.Fields {
		fmt.Fprintf(b, "  %s  %s", f.Path, f.Type)
		if f.Required {
			b.WriteString("  required")
		}
		if f.Default != nil {
			fmt.Fprintf(b, "  default %v", f.Default)
		}
		b.WriteString("\n")
		if len(f.Enum) > 0 {
			fmt.Fprintf(b, "      one of: %s\n", strings.Join(f.Enum, ", "))
		}
		fmt.Fprintf(b, "      %s\n", f.Description)
	}
	b.WriteString("\n")
}

func writePhases(b *strings.Builder, phases []catalog.PhaseDoc) {
	b.WriteString("Phases (rules run gate, record, act, then notify; priority orders them within a phase)\n\n")
	for _, p := range phases {
		fmt.Fprintf(b, "  %-7s priority %s, default %d\n      %s\n", p.Name, p.Band, p.Default, p.Description)
	}
	b.WriteString("\n")
}

func writeCEL(b *strings.Builder, ref *catalog.Reference) {
	b.WriteString("CEL variables (where, vars and \"=\" values)\n\n")
	for _, v := range ref.CEL.Variables {
		fmt.Fprintf(b, "  %s  %s\n      %s\n", v.Name, v.Type, v.Description)
		if len(v.Fields) > 0 {
			fmt.Fprintf(b, "      fields: %s\n", strings.Join(v.Fields, ", "))
		}
	}
	b.WriteString("\nCEL functions and macros\n\n")
	for _, f := range ref.CEL.Functions {
		fmt.Fprintf(b, "  %s\n", f.Name)
		for _, s := range f.Signatures {
			fmt.Fprintf(b, "      %s\n", s)
		}
		fmt.Fprintf(b, "      %s\n", f.Description)
	}
	b.WriteString("\n")
}

func writeCodes(b *strings.Builder, codes []catalog.CodeDoc) {
	b.WriteString("Validation codes\n\n")
	for _, c := range codes {
		sev := make([]string, len(c.Severities))
		for i, s := range c.Severities {
			sev[i] = string(s)
		}
		fmt.Fprintf(b, "  %s  %s, %s\n      %s\n      Fix: %s\n", c.Code, strings.Join(sev, " or "), c.Phase, c.Summary, c.Fix)
	}
	b.WriteString("\n")
}
