package cel

import (
	"slices"
	"testing"
)

func TestResults(t *testing.T) {
	env, err := NewEnv()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		src     string
		strings []string
		paths   []string
		other   bool
	}{
		{src: "run.outcome", paths: []string{"run.outcome"}},
		{src: "'done'", strings: []string{"done"}},
		{src: "run.outcome == 'cancelled' ? 'cancelled' : 'failed'", strings: []string{"cancelled", "failed"}},
		{src: "has(run.result) ? (run.outcome == 'x' ? 'cancelled' : 'failed') : run.outcome", strings: []string{"cancelled", "failed"}, paths: []string{"run.outcome"}},
		{src: "item.state['review'] == 'a' ? item.state.review : 'b'", strings: []string{"b"}, paths: []string{"item.state.review"}},
		{src: "run.outcome == 'x' ? 'a' : string(item.count('x'))", strings: []string{"a"}, other: true},
	}
	for _, tc := range tests {
		t.Run(tc.src, func(t *testing.T) {
			p, err := env.Compile(tc.src, Value)
			if err != nil {
				t.Fatal(err)
			}
			r := p.Results()
			if !slices.Equal(r.Strings, tc.strings) || !slices.Equal(r.Paths, tc.paths) || r.Other != tc.other {
				t.Errorf("Results() = %+v", r)
			}
		})
	}
}
