package controllers

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/rules"
	"github.com/ContainerSolutions/factory/internal/store"
)

// redispatch applies a redispatch action: the work item's finished task r.Task compiled again
// against the current catalog (Recompile, the redispatch command's path) as a new Pending
// task, with the action's guidance (source rule). Its id comes from the decision key, so a
// retried reconcile creates it once; its provenance is the rule and the event. A task that
// can't be redispatched (unknown, another work item's, still active, a closed work item) is
// skipped with a note for the decision record, not an error; so is one the current catalog
// can't compile.
func (a *applier) redispatch(ctx context.Context, ac *applyCtx, d applied) (string, error) {
	r := d.action.Redispatch
	if Closed(ac.wi) {
		return fmt.Sprintf("skipped: the work item is closed (%s)", ac.wi.Status.Closed.Reason), nil
	}
	taskID := objectID("tsk", d.key)
	var existing v1alpha1.Task
	switch err := a.s.Get(ctx, store.Key{Kind: v1alpha1.KindTask, Name: taskID}, &existing); {
	case err == nil:
		return "", nil // created by an earlier attempt of this reconcile
	case !errors.Is(err, store.ErrNotFound):
		return "", fmt.Errorf("get task %s: %w", taskID, err)
	}
	var orig v1alpha1.Task
	switch err := a.s.Get(ctx, store.Key{Kind: v1alpha1.KindTask, Name: r.Task}, &orig); {
	case errors.Is(err, store.ErrNotFound):
		return fmt.Sprintf("skipped: task %s is unknown", r.Task), nil
	case err != nil:
		return "", fmt.Errorf("get task %s: %w", r.Task, err)
	}
	if orig.Metadata.WorkItem != ac.wi.Metadata.Name {
		return fmt.Sprintf("skipped: task %s belongs to another work item", r.Task), nil
	}
	if p := taskPhase(&orig); activePhase(p) {
		return fmt.Sprintf("skipped: task %s is still active (%s)", r.Task, p), nil
	}
	var guidance *v1alpha1.TaskGuidance
	if text := guidanceText(r.Guidance, ac.ev.Data.Facts["truncated"] == true); text != "" {
		guidance = &v1alpha1.TaskGuidance{Source: v1alpha1.GuidanceRule, Text: text}
	}
	var label string // the removed label, for the prompt's line on where the guidance came from
	if ac.ev.Type == v1alpha1.EventIssueUnlabeled || ac.ev.Type == v1alpha1.EventPRUnlabeled {
		label, _ = ac.ev.Data.Facts["label"].(string)
	}
	deferred := ""
	if d.verdict.Verdict == rules.VerdictDeferred {
		deferred = ReasonBudget
	}
	task, prompt, err := Recompile(ctx, ac.cat, a.skills, ac.wi, &orig, RecompileOptions{
		TaskID: taskID, Guidance: guidance, GuidanceLabel: label, Deferred: deferred, Now: ac.now,
	})
	if errors.Is(err, ErrInvalidDispatch) {
		return "skipped: " + err.Error(), nil
	}
	if err != nil {
		return "", err
	}
	task.Metadata.Provenance.Event = ac.ev.ID
	task.Metadata.Provenance.RuleSet, task.Metadata.Provenance.Rule = d.ruleSet, d.rule
	if err := a.s.Create(ctx, prompt); err != nil && !errors.Is(err, store.ErrAlreadyExists) {
		return "", fmt.Errorf("store prompt of %s: %w", taskID, err)
	}
	if err := a.s.Create(ctx, task); err != nil && !errors.Is(err, store.ErrAlreadyExists) {
		return "", fmt.Errorf("create task %s: %w", taskID, err)
	}
	a.log.InfoContext(ctx, "task redispatched by a rule", "task", r.Task, "newTask", taskID, "taskSpec", task.Spec.TaskSpec.Name,
		"workItem", ac.wi.Metadata.Name, "rule", d.rule, "guidance", guidance != nil, "reason", deferred)
	return "", nil
}

// guidanceText is a redispatch's evaluated guidance as text: a string as it is; a list of
// comments (event.comments' shape) as "**@login** (time): body" entries in order, newest kept
// when they don't all fit in v1alpha1.MaxGuidanceBytes, with a note when the provider or this
// cap dropped older ones.
func guidanceText(g any, truncated bool) string {
	switch x := g.(type) {
	case string:
		if len(x) > v1alpha1.MaxGuidanceBytes {
			x = strings.ToValidUTF8(x[:v1alpha1.MaxGuidanceBytes], "")
		}
		return x
	case []any:
		const note = "_Older comments were left out to keep the discussion within its size limit._\n\n"
		limit := v1alpha1.MaxGuidanceBytes - len(note)
		var entries []string
		total := 0
		for i := len(x) - 1; i >= 0; i-- {
			e := commentEntry(x[i])
			if e == "" {
				continue
			}
			if total+len(e) > limit {
				truncated = true
				break
			}
			total += len(e)
			entries = append([]string{e}, entries...)
		}
		if len(entries) == 0 {
			return ""
		}
		text := strings.Join(entries, "")
		if truncated {
			text = note + text
		}
		return strings.TrimSpace(text)
	}
	return ""
}

// commentEntry renders one comment map; "" when it has no body.
func commentEntry(c any) string {
	m, _ := c.(map[string]any)
	body, _ := m["body"].(string)
	if strings.TrimSpace(body) == "" {
		return ""
	}
	author, _ := m["author"].(map[string]any)
	login, _ := author["login"].(string)
	if login == "" {
		login = "unknown"
	}
	at, _ := m["createdAt"].(string)
	if t, err := time.Parse(time.RFC3339, at); err == nil {
		at = t.UTC().Format("2006-01-02 15:04 UTC")
	}
	return fmt.Sprintf("**@%s** (%s): %s\n\n", login, at, strings.TrimSpace(body))
}
