package controllers

import (
	"time"

	"github.com/ContainerSolutions/factory/internal/apis/v1alpha1"
	"github.com/ContainerSolutions/factory/internal/rules"
	"github.com/ContainerSolutions/factory/internal/store"
)

// Internal kinds the controllers keep in the store. They are not part of v1alpha1 (no API, no
// schema): the store reaches their metadata through store.MetaObject.
const (
	// KindEventStatus marks an Event as processed by the rule controller. v1alpha1.Event has
	// no status, so the mark is a record named by the event id; it is deleted when its Event is.
	KindEventStatus = "EventStatus"
	// KindDebounce is a debounced rule's held actions (the LLD's internal Debounce object).
	KindDebounce = "Debounce"
	// KindTaskPrompt is a Task's rendered prompt (the LLD's blob prompt/<taskID>), named by the
	// task id. The agent fetches it through the API server.
	KindTaskPrompt = "TaskPrompt"
)

// EventStatus records that the rule controller processed an Event.
type EventStatus struct {
	v1alpha1.TypeMeta
	Metadata v1alpha1.ObjectMeta `json:"metadata"`
	// WorkItem is the work item the event was applied to; empty when no rule matched.
	WorkItem    string    `json:"workItem,omitzero"`
	ProcessedAt time.Time `json:"processedAt"`
	// Recorded is how many decision records processing (and replays) appended on WorkItem;
	// nil on a mark older than the count. A replay refuses an event that recorded some when
	// none remain on the item.
	Recorded *int `json:"recorded,omitempty"`
	// View is the work item as the rules read it when the event was evaluated (before its
	// decisions): a rule fixture's workitem.json (getEventFixture). Kept for every event
	// evaluated against a work item; absent when there was none, the item was closed or
	// deleted, the mark predates it, or the view was over MaxEventView (ViewTooLarge).
	View *rules.WorkItemView `json:"view,omitzero"`
	// ViewTooLarge says the view was over MaxEventView, so none was kept.
	ViewTooLarge bool `json:"viewTooLarge,omitzero"`
}

// MaxEventView caps the work item view an event's mark keeps (EventStatus.View). The mark,
// view included, ages out with its event (Retention).
const MaxEventView = 64 << 10

var _ store.MetaObject = (*EventStatus)(nil)

// GetName returns metadata.name (the event id).
func (e *EventStatus) GetName() string { return e.Metadata.Name }

// Retention implements store.Retained: a mark is swept like its Event, by creation time. It is
// created after its event, so it never outlives it by more than a sweep, and a restart only
// replays stored events: no event is processed twice.
func (*EventStatus) Retention() store.Retention { return store.SinceCreated }

// GetObjectMeta implements store.MetaObject.
func (e *EventStatus) GetObjectMeta() *v1alpha1.ObjectMeta { return &e.Metadata }

// DebounceRecord is a pending debounced rule: the first match of Key holds the rule's actions
// until Until; later matches of the same Key change nothing (first wins).
type DebounceRecord struct {
	v1alpha1.TypeMeta
	Metadata v1alpha1.ObjectMeta `json:"metadata"`
	Spec     DebounceSpec        `json:"spec"`
}

// DebounceSpec is what a DebounceRecord holds.
type DebounceSpec struct {
	// Key is the engine's debounce key ("<rule>/<value>").
	Key      string `json:"key"`
	WorkItem string `json:"workItem"`
	// Event, RuleSet and Rule are where the held actions come from (task provenance, records).
	Event   string    `json:"event"`
	RuleSet string    `json:"ruleSet"`
	Rule    string    `json:"rule"`
	Until   time.Time `json:"until"`
	// Then are the rule's materialised actions, in order.
	Then []rules.ActionIntent `json:"then"`
}

var _ store.MetaObject = (*DebounceRecord)(nil)

// GetName returns metadata.name.
func (d *DebounceRecord) GetName() string { return d.Metadata.Name }

// GetObjectMeta implements store.MetaObject.
func (d *DebounceRecord) GetObjectMeta() *v1alpha1.ObjectMeta { return &d.Metadata }

// TaskPrompt is a Task's rendered prompt.
type TaskPrompt struct {
	v1alpha1.TypeMeta
	Metadata v1alpha1.ObjectMeta `json:"metadata"`
	Text     string              `json:"text"`
	Digest   string              `json:"digest"`
}

var _ store.MetaObject = (*TaskPrompt)(nil)

// GetName returns metadata.name (the task id).
func (p *TaskPrompt) GetName() string { return p.Metadata.Name }

// GetObjectMeta implements store.MetaObject.
func (p *TaskPrompt) GetObjectMeta() *v1alpha1.ObjectMeta { return &p.Metadata }
