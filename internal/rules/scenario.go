package rules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"sort"
	"time"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/catalog"
)

// Scenario files (rules-engine LLD §Scenarios). A scenario is a case directory that holds a
// steps/ directory instead of an event.json:
//
//	workitem.json         the WorkItemView before the first step
//	steps/NN-<name>/      one step, in name order, each with
//	  event.json          the event, or
//	  run.json            a factory.run.completed of a run the steps before dispatched (StepRun)
//	  rails.json          optional, as a case's
//	  expected.json       the step's golden, as a case's
//	  rendered/           the step's rendered goldens, as a case's
const (
	ScenarioSteps = "steps"
	StepRunFile   = "run.json"
)

// Scenario is a sequence of steps on one work item: each step's state after is the next one's
// state before.
type Scenario struct {
	// Name is the scenario's directory, as a Fixture's.
	Name     string
	WorkItem WorkItemView
	Steps    []ScenarioStep
}

// ScenarioStep is one step: an event, or a run that completes.
type ScenarioStep struct {
	// Name is the step's directory under steps/ ("04-review-changes-requested").
	Name string
	// Event is event.json; nil when the step is a run.json.
	Event *v1alpha1.Event
	// Run is run.json; nil when the step is an event.json.
	Run      *StepRun
	Rails    *FakeRails
	Expected []byte
}

// StepRun names how a run the steps before dispatched ends: a factory.run.completed event
// for it, with the dispatch's TaskSpec and inputs.
type StepRun struct {
	// Spec is the run's TaskSpec; it can be left out when one dispatch is waiting for its run.
	Spec    string         `json:"spec,omitzero"`
	Outcome string         `json:"outcome"`
	Result  map[string]any `json:"result,omitzero"`
}

// isScenario reports whether dir holds a steps/ directory.
func isScenario(fsys fs.FS, dir string) (bool, error) {
	info, err := fs.Stat(fsys, path.Join(dir, ScenarioSteps))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, err
	}
	return info.IsDir(), nil
}

// LoadScenarios reads every scenario under fsys: each directory holding a steps/ directory and
// no event.json, at any depth (a scenario's own subdirectories are not searched). The
// scenarios are sorted by name, their steps by directory name.
func LoadScenarios(fsys fs.FS) ([]Scenario, error) {
	var dirs []string
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		if _, err := fs.Stat(fsys, path.Join(p, FixtureEvent)); err == nil {
			return fs.SkipDir // a case
		}
		ok, err := isScenario(fsys, p)
		if ok {
			dirs = append(dirs, p)
			return fs.SkipDir
		}
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("rules: scenarios: %w", err)
	}
	sort.Strings(dirs)
	out := make([]Scenario, 0, len(dirs))
	for _, d := range dirs {
		s, err := readScenario(fsys, d)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func readScenario(fsys fs.FS, dir string) (Scenario, error) {
	s := Scenario{Name: dir}
	if err := readFixtureJSON(fsys, path.Join(dir, FixtureWorkItem), &s.WorkItem); err != nil {
		return Scenario{}, err
	}
	entries, err := fs.ReadDir(fsys, path.Join(dir, ScenarioSteps))
	if err != nil {
		return Scenario{}, fmt.Errorf("rules: scenario %s: %w", dir, err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		st, err := readStep(fsys, path.Join(dir, ScenarioSteps, e.Name()))
		if err != nil {
			return Scenario{}, err
		}
		st.Name = e.Name()
		s.Steps = append(s.Steps, st)
	}
	if len(s.Steps) == 0 {
		return Scenario{}, fmt.Errorf("rules: scenario %s: no steps", dir)
	}
	return s, nil
}

func readStep(fsys fs.FS, dir string) (ScenarioStep, error) {
	var st ScenarioStep
	var ev v1alpha1.Event
	evErr := readFixtureJSON(fsys, path.Join(dir, FixtureEvent), &ev)
	var run StepRun
	runErr := readFixtureJSON(fsys, path.Join(dir, StepRunFile), &run)
	switch {
	case evErr == nil && runErr == nil:
		return st, fmt.Errorf("rules: step %s: both %s and %s", dir, FixtureEvent, StepRunFile)
	case evErr == nil:
		st.Event = &ev
	case runErr == nil:
		if run.Outcome == "" {
			return st, fmt.Errorf("rules: step %s: %s names no outcome", dir, StepRunFile)
		}
		st.Run = &run
	case !errors.Is(evErr, fs.ErrNotExist):
		return st, evErr
	case !errors.Is(runErr, fs.ErrNotExist):
		return st, runErr
	default:
		return st, fmt.Errorf("rules: step %s: no %s or %s", dir, FixtureEvent, StepRunFile)
	}
	switch err := readFixtureJSON(fsys, path.Join(dir, FixtureRails), &st.Rails); {
	case errors.Is(err, fs.ErrNotExist):
		st.Rails = nil
	case err != nil:
		return st, err
	}
	b, err := fs.ReadFile(fsys, path.Join(dir, FixtureExpected))
	switch {
	case err == nil:
		st.Expected = b
	case !errors.Is(err, fs.ErrNotExist):
		return st, fmt.Errorf("rules: step %s: %w", dir, err)
	}
	return st, nil
}

// Walk evaluates the steps in order against c, each as a Fixture named
// "<scenario>/steps/<step>" on the work item the steps before it left, and calls fn with it
// and its evaluation; it stops when fn returns false. Between steps the state is the
// evaluation's StateAfter (the sets the rails allowed, as the engine applies them), and each
// allowed or deferred dispatch counts a run of its TaskSpec (item.count) and waits for a
// run.json step to complete it; that step's run joins item.runs before it is evaluated, as the
// dispatcher's view holds every ended run, the one completing included. Links and
// observations stay as workitem.json has them.
func (s Scenario) Walk(ctx context.Context, c *catalog.Catalog, fn func(Fixture, Evaluation) bool) error {
	wi := s.WorkItem
	wi.State, wi.Counters, wi.RunsBySpec = maps.Clone(wi.State), maps.Clone(wi.Counters), maps.Clone(wi.RunsBySpec)
	var pending []Dispatch
	var last time.Time
	for _, st := range s.Steps {
		name := path.Join(s.Name, ScenarioSteps, st.Name)
		var event v1alpha1.Event
		if st.Event != nil {
			event = *st.Event
		} else {
			ev, run, rest, err := runEvent(name, wi.ID, *st.Run, pending, last.Add(time.Minute))
			if err != nil {
				return err
			}
			event, pending = ev, rest
			if wi.RunsBySpec == nil {
				wi.RunsBySpec = map[string][]RunSummary{}
			}
			wi.RunsBySpec[run.Spec] = append(slices.Clone(wi.RunsBySpec[run.Spec]), run)
		}
		f := Fixture{Name: name, Event: event, WorkItem: wi, Rails: st.Rails, Expected: st.Expected}
		last = f.Event.Time
		ev, err := f.Evaluate(ctx, c)
		if err != nil {
			return err
		}
		if !fn(f, ev) {
			return nil
		}
		wi.State = maps.Clone(ev.StateAfter)
		for _, d := range ev.Decisions {
			if d.Action.Dispatch == nil || (d.Rail.Verdict != VerdictAllowed && d.Rail.Verdict != VerdictDeferred) {
				continue
			}
			if wi.Counters == nil {
				wi.Counters = map[string]int{}
			}
			wi.Counters[d.Action.Dispatch.TaskSpec]++
			pending = append(pending, *d.Action.Dispatch)
		}
	}
	return nil
}

// runEvent is a run.json step's factory.run.completed event: the latest waiting dispatch of the
// run's TaskSpec (the only one waiting when it names none) completes with the outcome. It
// returns the run's summary too, and the dispatches still waiting.
func runEvent(name, workItem string, run StepRun, pending []Dispatch, at time.Time) (v1alpha1.Event, RunSummary, []Dispatch, error) {
	i := -1
	for j := len(pending) - 1; j >= 0; j-- {
		if run.Spec == "" || pending[j].TaskSpec == run.Spec {
			i = j
			break
		}
	}
	switch {
	case run.Spec == "" && len(pending) != 1:
		return v1alpha1.Event{}, RunSummary{}, nil, fmt.Errorf("rules: step %s: %d dispatches wait for a run: name its spec in %s", name, len(pending), StepRunFile)
	case i < 0:
		return v1alpha1.Event{}, RunSummary{}, nil, fmt.Errorf("rules: step %s: no step before dispatched %s", name, run.Spec)
	}
	d := pending[i]
	inputs := d.Inputs
	if inputs == nil {
		inputs = map[string]any{}
	}
	sum := RunSummary{ID: "run-" + path.Base(name), Spec: d.TaskSpec, Outcome: run.Outcome, Status: "done", Inputs: inputs, Result: run.Result}
	r := map[string]any{"id": sum.ID, "spec": sum.Spec, "outcome": sum.Outcome, "status": sum.Status, "inputs": inputs}
	if run.Result != nil {
		r["result"] = run.Result
	}
	facts := map[string]any{"run": r}
	ev := v1alpha1.Event{
		TypeMeta: v1alpha1.TypeMeta{Kind: v1alpha1.KindEvent}, ID: "factory/" + name, Source: v1alpha1.FactoryProvider,
		Type: v1alpha1.EventFactoryRunCompleted, Time: at, WorkItem: workItem,
		Data: v1alpha1.EventData{Provider: v1alpha1.FactoryProvider, Facts: facts},
	}
	// Through JSON, so the facts have the types an event.json decodes to.
	b, err := json.Marshal(ev)
	if err != nil {
		return v1alpha1.Event{}, RunSummary{}, nil, fmt.Errorf("rules: step %s: %w", name, err)
	}
	var out v1alpha1.Event
	if err := json.NewDecoder(bytes.NewReader(b)).Decode(&out); err != nil {
		return v1alpha1.Event{}, RunSummary{}, nil, fmt.Errorf("rules: step %s: %w", name, err)
	}
	return out, sum, slices.Delete(slices.Clone(pending), i, i+1), nil
}
