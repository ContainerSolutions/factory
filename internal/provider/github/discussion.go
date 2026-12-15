package github

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
)

// discussionTiers are the trust tiers whose comments make up an unlabeled event's discussion.
var discussionTiers = []string{"member", "maintainer"}

// maxIssueEventPages bounds the issue events read to find when a label was last added.
const maxIssueEventPages = 10

// ghIssueEvent is one entry of GET …/issues/{number}/events (only what labelAddedAt reads).
type ghIssueEvent struct {
	Event     string    `json:"event"`
	Label     *ghLabel  `json:"label"`
	CreatedAt time.Time `json:"created_at"`
}

// ghDiscussionComment is one issue-conversation comment, as discussion reads it.
type ghDiscussionComment struct {
	Body              string    `json:"body"`
	User              ghUser    `json:"user"`
	AuthorAssociation string    `json:"author_association"`
	HTMLURL           string    `json:"html_url"`
	CreatedAt         time.Time `json:"created_at"`
}

// addDiscussion sets facts["comments"] (and facts["truncated"] when the cap dropped some) for
// an unlabeled event on repo#number: the discussion since label was last added. A failure to
// read it leaves the list empty and is logged; it never drops the event.
func (c *Conn) addDiscussion(ctx context.Context, facts map[string]any, repo string, number int, label string) {
	comments, truncated, err := c.discussion(ctx, repo, number, label)
	if err != nil {
		c.log.WarnContext(ctx, "read the discussion of an unlabeled object", "object", fmt.Sprintf("%s#%d", repo, number), "label", label, "err", err)
		comments, truncated = nil, false
	}
	if comments == nil {
		comments = []v1alpha1.DiscussionComment{}
	}
	facts["comments"] = comments
	if truncated {
		facts["truncated"] = true
	}
}

// discussion reads the issue-conversation comments on repo#number (the issues API, which
// covers PRs too) created after label was last added, oldest first, keeping only people
// whose tier is in discussionTiers: bots (the factory's Apps among them) and outsiders are
// dropped. Bodies total at most v1alpha1.MaxDiscussionBytes; the oldest are dropped first,
// and truncated says some were. Read-only calls with the read identity.
func (c *Conn) discussion(ctx context.Context, repo string, number int, label string) ([]v1alpha1.DiscussionComment, bool, error) {
	tok, err := c.repoToken(ctx, repo, observePerms)
	if err != nil {
		return nil, false, err
	}
	issuePath := fmt.Sprintf("repos/%s/issues/%d", repo, number)
	since, err := c.labelAddedAt(ctx, tok, issuePath, label)
	if err != nil {
		return nil, false, err
	}
	// since filters on updated_at, a superset of the comments created after it: it keeps the
	// page cap from spending itself on older comments; created_at is still checked below.
	var query url.Values
	if !since.IsZero() {
		query = url.Values{"since": {since.UTC().Format(time.RFC3339)}}
	}
	var out []v1alpha1.DiscussionComment
	err = c.list(ctx, tok, issuePath+"/comments", query, maxCommentPages, func(item json.RawMessage) (bool, error) {
		var cm ghDiscussionComment
		if err := json.Unmarshal(item, &cm); err != nil {
			return false, fmt.Errorf("decode comment: %w", err)
		}
		if !cm.CreatedAt.After(since) || cm.User.Login == "" || cm.User.Type == "Bot" {
			return true, nil
		}
		tier, err := c.Tier(ctx, cm.User.Login, cm.AuthorAssociation)
		if err != nil {
			return false, err
		}
		if !slices.Contains(discussionTiers, tier) {
			return true, nil
		}
		out = append(out, v1alpha1.DiscussionComment{
			Author:    v1alpha1.CommentAuthor{Login: cm.User.Login, Tier: tier},
			CreatedAt: cm.CreatedAt.UTC(),
			Body:      cm.Body,
			URL:       cm.HTMLURL,
		})
		return true, nil
	})
	if err != nil {
		return nil, false, fmt.Errorf("list comments: %w", err)
	}
	c.log.DebugContext(ctx, "discussion read", "object", fmt.Sprintf("%s#%d", repo, number), "since", since, "comments", len(out))
	kept, truncated := capDiscussion(out, v1alpha1.MaxDiscussionBytes)
	return kept, truncated, nil
}

// labelAddedAt is when label was last added to the object (its latest labeled event), or the
// zero time when the events don't show it.
func (c *Conn) labelAddedAt(ctx context.Context, tok, issuePath, label string) (time.Time, error) {
	var at time.Time
	err := c.list(ctx, tok, issuePath+"/events", nil, maxIssueEventPages, func(item json.RawMessage) (bool, error) {
		var ev ghIssueEvent
		if err := json.Unmarshal(item, &ev); err != nil {
			return false, fmt.Errorf("decode issue event: %w", err)
		}
		if ev.Event == "labeled" && ev.Label != nil && strings.EqualFold(ev.Label.Name, label) && ev.CreatedAt.After(at) {
			at = ev.CreatedAt
		}
		return true, nil
	})
	if err != nil {
		return time.Time{}, fmt.Errorf("list issue events: %w", err)
	}
	return at, nil
}

// capDiscussion keeps the newest comments whose bodies total at most limit bytes, in order, and
// reports whether it dropped any.
func capDiscussion(comments []v1alpha1.DiscussionComment, limit int) ([]v1alpha1.DiscussionComment, bool) {
	total, first := 0, len(comments)
	for i := len(comments) - 1; i >= 0; i-- {
		if total+len(comments[i].Body) > limit {
			break
		}
		total += len(comments[i].Body)
		first = i
	}
	return comments[first:], first > 0
}
