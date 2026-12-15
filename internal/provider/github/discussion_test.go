package github_test

import (
	"strings"
	"testing"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/provider/github"
)

func TestCapDiscussion(t *testing.T) {
	c := func(body string) v1alpha1.DiscussionComment { return v1alpha1.DiscussionComment{Body: body} }
	tests := []struct {
		name      string
		in        []string
		max       int
		want      []string
		truncated bool
	}{
		{"none", nil, 10, nil, false},
		{"all fit", []string{"aaa", "bbb"}, 6, []string{"aaa", "bbb"}, false},
		{"the oldest go first", []string{"aaa", "bbb", "cc"}, 5, []string{"bbb", "cc"}, true},
		{"a newest too big drops all", []string{"a", strings.Repeat("b", 11)}, 10, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var in []v1alpha1.DiscussionComment
			for _, b := range tt.in {
				in = append(in, c(b))
			}
			got, truncated := github.CapDiscussion(in, tt.max)
			var bodies []string
			for _, g := range got {
				bodies = append(bodies, g.Body)
			}
			if strings.Join(bodies, ",") != strings.Join(tt.want, ",") || truncated != tt.truncated {
				t.Errorf("got %v (truncated %v), want %v (truncated %v)", bodies, truncated, tt.want, tt.truncated)
			}
		})
	}
}
