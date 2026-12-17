package main

import (
	"os"
	"strings"
	"testing"
)

// TestCommittedDocsAreFresh requires the committed docs_generated.go to be what docgen
// writes from the package's comments now.
func TestCommittedDocsAreFresh(t *testing.T) {
	docs, err := collect("..")
	if err != nil {
		t.Fatal(err)
	}
	want, err := render(docs)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../docs_generated.go")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Error("docs_generated.go is stale: run make schemas")
	}
}

// TestCollect takes a type's, its fields' and the constants' first comment paragraphs, lines
// joined and without the Go name they start with, and skips unexported names and
// undocumented fields.
func TestCollect(t *testing.T) {
	dir := t.TempDir()
	src := `package x

// Kind is a kind.
//
// More detail that stays out.
type Kind struct {
	// Name is the
	// name.
	Name string
	Bare string
	Tail int // Tail is trailing.
	hidden string // hidden.
}

type hidden struct{}

const (
	// One is one.
	One = 1
	two = 2
)
`
	if err := os.WriteFile(dir+"/x.go", []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	docs, err := collect(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"Kind": "A kind.", "Kind.Name": "The name.", "Kind.Tail": "Trailing.", "One": "One."}
	if len(docs) != len(want) {
		t.Errorf("got %v, want %v", docs, want)
	}
	for k, v := range want {
		if docs[k] != v {
			t.Errorf("%s: got %q, want %q", k, docs[k], v)
		}
	}
	if b, _ := render(docs); !strings.Contains(string(b), `"Kind.Name": "The name.",`) {
		t.Errorf("render: %s", b)
	}
}

// TestForReader drops the leading Go name, and the is or are after it, only when the comment
// starts with it.
func TestForReader(t *testing.T) {
	for _, c := range []struct{ name, in, want string }{
		{"Queue", "Queue names the Queue the task waits in.", "Names the Queue the task waits in."},
		{"Labels", "Labels are key/value pairs.", "Key/value pairs."},
		{"PhaseGate", "PhaseGate rules stop or allow the rest.", "Rules stop or allow the rest."},
		{"Where", "CEL over event and item.", "CEL over event and item."},
		{"On", "Once a day.", "Once a day."},
		{"Name", "Name", "Name"},
		{"APIVersion", "APIVersion is factory.ccf.dev/v1alpha1; omit it.", "factory.ccf.dev/v1alpha1; omit it."},
		{"ID", "ID is provider:login.", "provider:login."},
	} {
		if got := forReader(c.name, c.in); got != c.want {
			t.Errorf("forReader(%q, %q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}
