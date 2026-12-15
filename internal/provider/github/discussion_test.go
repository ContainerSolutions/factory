package github_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/provider/github"
	"github.com/ContainerSolutions/factory/internal/provider/github/githubtest"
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

// TestDiscussionSince: the comments listing asks only for comments updated since the label
// was last added (the latest labeled event, whatever its case), and asks for all of them when
// the events don't show it.
func TestDiscussionSince(t *testing.T) {
	tests := []struct {
		name   string
		events []githubtest.LabelEvent
		want   string // the comments request's query
	}{
		{"the label's latest add", []githubtest.LabelEvent{
			{Label: "needs-human", At: t0.Add(-5 * time.Hour)},
			{Label: "Needs-Human", At: t0.Add(-3 * time.Hour)},
			{Label: "bug", At: t0.Add(-time.Hour)},
		}, "per_page=100&since=" + url.QueryEscape(t0.Add(-3*time.Hour).UTC().Format(time.RFC3339))},
		{"no labeled event", nil, "per_page=100"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := worldEnv(t)
			e.srv.AddObject(githubtest.Object{Repo: docs, Number: 42, Title: "Broken link", Author: githubtest.User{Login: "someone"}, LabelEvents: tt.events})
			c := e.connect(t)
			if _, err := c.Normalise(context.Background(), rawEvent(t, "issues.unlabeled", "gh-since")); err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range e.srv.Requests() {
				if r.Method == http.MethodGet && strings.HasSuffix(r.Path, "/repos/"+docs+"/issues/42/comments") {
					got = append(got, r.Query)
				}
			}
			if len(got) != 1 || got[0] != tt.want {
				t.Errorf("comments requests %q, want one with %q", got, tt.want)
			}
		})
	}
}
