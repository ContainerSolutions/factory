package catalog

import (
	"reflect"
	"strings"
	"testing"
)

// TestEnvironmentRef: a TaskSpec naming an Environment compiles to the same TaskSpec, digest
// included, as one with the environment written inline, so the Tasks it makes don't change.
func TestEnvironmentRef(t *testing.T) {
	const env = "{ setup: \"corepack enable\\n\", up: \"make up\\n\", exposes: { FACTORY_STACK_URL: \"http://localhost:8000\" } }"
	ws := "  workspace: { repos: [{ ref: \"=task.target.repo + '@main'\", mode: rw }] }\n"
	inline, errs := LoadDir(fsWith(map[string]string{
		"taskspecs/work.yaml": strings.Replace(base["taskspecs/work.yaml"], ws, "  workspace: { repos: [{ ref: \"=task.target.repo + '@main'\", mode: rw }], environment: "+env+" }\n", 1),
	}), Options{})
	if inline == nil {
		t.Fatalf("inline: %v", errs)
	}
	shared, errs := LoadDir(fsWith(map[string]string{
		"environments/stack.yaml": "kind: Environment\nmetadata: { name: stack }\nspec: " + env + "\n",
		"taskspecs/work.yaml":     strings.Replace(base["taskspecs/work.yaml"], ws, "  workspace: { repos: [{ ref: \"=task.target.repo + '@main'\", mode: rw }], environmentRef: stack }\n", 1),
	}), Options{})
	if shared == nil {
		t.Fatalf("shared: %v", errs)
	}
	a, b := inline.TaskSpecs["work"], shared.TaskSpecs["work"]
	if !reflect.DeepEqual(a.Spec, b.Spec) || a.Digest != b.Digest {
		t.Errorf("the TaskSpecs differ:\ninline %+v %s\nshared %+v %s", a.Spec.Spec.Workspace, a.Digest, b.Spec.Spec.Workspace, b.Digest)
	}
	if a.EnvironmentRef != "" || b.EnvironmentRef != "stack" {
		t.Errorf("EnvironmentRef: inline %q, shared %q, want none and stack", a.EnvironmentRef, b.EnvironmentRef)
	}
	if shared.Environments["stack"] == nil || shared.Environments["stack"].Spec.Up != "make up\n" {
		t.Errorf("Environments %+v", shared.Environments)
	}
	if b.Spec.Spec.Workspace.Environment == &shared.Environments["stack"].Spec {
		t.Error("the TaskSpec shares the Environment's spec instead of a copy")
	}
}
