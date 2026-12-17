package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ContainerSolutions/factory/internal/catalog"
)

func TestCatalogDescribe(t *testing.T) {
	out := filepath.Join(t.TempDir(), "PIPELINES.md")
	tests := []struct {
		name string
		args []string
		code int
	}{
		{"markdown", []string{"catalog", "describe", "--catalog", "../../catalog", "--out", out}, exitValid},
		{"json", []string{"catalog", "describe", "--catalog", pocDir, "--format", "json"}, exitValid},
		{"invalid catalog", []string{"catalog", "describe", "--catalog", brokenPoC(t)}, exitInvalid},
		{"bad format", []string{"catalog", "describe", "--format", "svg"}, exitUsage},
		{"no subcommand", []string{"catalog"}, exitUsage},
		{"unknown subcommand", []string{"catalog", "draw"}, exitUsage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, stdout, stderr := runFactory(t, tt.args...)
			if code != tt.code {
				t.Fatalf("exit %d, want %d: %s", code, tt.code, stderr)
			}
			if tt.name == "json" {
				var ps []catalog.Pipeline
				if err := json.Unmarshal([]byte(stdout), &ps); err != nil || len(ps) == 0 {
					t.Errorf("json: %v (%d pipelines)", err, len(ps))
				}
			}
		})
	}
	md, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	blocks := regexp.MustCompile("(?s)```mermaid\n(.*?)```").FindAllStringSubmatch(string(md), -1)
	if len(blocks) == 0 {
		t.Fatal("no mermaid block")
	}
	for _, b := range blocks {
		checkMermaid(t, b[1])
	}
}

// Mermaid flowchart lines as pipelinesMarkdown writes them: a node (stadium, box, hexagon or
// subroutine) with a quoted label, or an edge between declared nodes with an optional quoted
// label. Labels hold no raw quotes or angle brackets (entity codes instead).
var (
	mermaidNodeRE = regexp.MustCompile(`^  ([A-Za-z0-9_]+)(\(\["[^"<>]*"\]\)|\["[^"<>]*"\]|\{\{"[^"<>]*"\}\}|\[\["[^"<>]*"\]\])$`)
	mermaidEdgeRE = regexp.MustCompile(`^  ([A-Za-z0-9_]+) -->(?:\|"[^"<>|]*"\|)? ([A-Za-z0-9_]+)$`)
)

// checkMermaid is a syntax check of a flowchart: its header, then node and edge lines only,
// every node declared once before the edges and every edge between declared nodes.
func checkMermaid(t *testing.T, chart string) {
	t.Helper()
	lines := strings.Split(strings.TrimSuffix(chart, "\n"), "\n")
	if lines[0] != "flowchart LR" {
		t.Fatalf("header %q", lines[0])
	}
	nodes := map[string]bool{}
	edges := 0
	for _, l := range lines[1:] {
		if m := mermaidNodeRE.FindStringSubmatch(l); m != nil {
			if nodes[m[1]] || edges > 0 {
				t.Errorf("node %s declared twice or after an edge", m[1])
			}
			nodes[m[1]] = true
			continue
		}
		m := mermaidEdgeRE.FindStringSubmatch(l)
		if m == nil {
			t.Errorf("not a node or an edge: %q", l)
			continue
		}
		if !nodes[m[1]] || !nodes[m[2]] {
			t.Errorf("edge between undeclared nodes: %q", l)
		}
		edges++
	}
	if edges == 0 {
		t.Error("no edges")
	}
}
