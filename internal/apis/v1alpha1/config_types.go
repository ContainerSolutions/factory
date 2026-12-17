package v1alpha1

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/invopop/jsonschema"
)

// ProviderType is a provider adapter type.
type ProviderType string

// Provider types. "factory" is the reserved built-in provider; the catalog can't declare it.
const (
	ProviderTypeGitHub  ProviderType = "github"
	ProviderTypeSlack   ProviderType = "slack"
	ProviderTypeFactory ProviderType = "factory"
)

// FactoryProvider is the name (and type) of the built-in provider, the only source of factory.* events.
const FactoryProvider = "factory"

// ---- Provider ------------------------------------------------------------------------------

// Provider says how to connect to one provider instance. It never holds secrets inline.
type Provider struct {
	TypeMeta
	// Metadata gives the object its name (metadata.name), which references use, and its
	// labels.
	Metadata ObjectMeta `json:"metadata"`
	// Spec is how the dispatcher connects to the provider, what it covers and whom it trusts.
	Spec ProviderSpec `json:"spec"`
}

// GetName returns metadata.name.
func (p *Provider) GetName() string { return p.Metadata.Name }

// ProviderSpec is the spec of a Provider.
type ProviderSpec struct {
	// Type is the provider adapter: github or slack.
	Type ProviderType `json:"type" jsonschema:"enum=github,enum=slack"`
	// GitHub is the connection to GitHub or GitHub Enterprise, with type github.
	GitHub *GitHubProviderSpec `json:"github,omitzero"`
	// Slack is the connection to a Slack workspace, with type slack (not supported yet).
	Slack *SlackProviderSpec `json:"slack,omitzero"`
	// Scope is the outer bound of what the factory sees; RuleSets can only narrow it.
	Scope *ProviderScope `json:"scope,omitzero"`
	// Trust resolves actor.tier; the first matching rule wins.
	Trust []TrustRule `json:"trust,omitzero"`
	// Resync sets how often the provider's objects are observed again.
	Resync *ResyncPolicy `json:"resync,omitzero"`
}

// GitHubProviderSpec is the connection to a GitHub (or GHE) instance.
type GitHubProviderSpec struct {
	// APIURL is the GitHub API's base URL; empty is api.github.com (set it for GHE).
	APIURL string `json:"apiURL,omitzero"`
	// Webhook is where GitHub's webhook arrives, and the secret that signs it.
	Webhook Webhook `json:"webhook"`
	// Identities are the GitHub Apps this provider can act as, by role (author, reviewer).
	Identities map[string]AppIdentity `json:"identities"`
}

// Webhook is where the provider's webhook is mounted, and the secret that signs it.
type Webhook struct {
	// Path is where the dispatcher mounts the provider's webhook, e.g. /hooks/github-public.
	Path string `json:"path"`
	// SecretRef names the secret that signs the webhook's deliveries, held outside the
	// catalog.
	SecretRef SecretRef `json:"secretRef"`
}

// AppIdentity is a GitHub App.
type AppIdentity struct {
	// AppID is the GitHub App's numeric ID.
	AppID int64 `json:"appID"`
	// PrivateKeyRef names the secret holding the App's private key, outside the catalog.
	PrivateKeyRef SecretRef `json:"privateKeyRef"`
}

// SlackProviderSpec is the connection to a Slack workspace (future).
type SlackProviderSpec struct {
	// Mode is how the dispatcher connects to Slack (future).
	Mode string `json:"mode,omitzero"`
	// AppTokenRef names the secret holding the Slack app-level token.
	AppTokenRef *SecretRef `json:"appTokenRef,omitzero"`
	// BotTokenRef names the secret holding the Slack bot token.
	BotTokenRef *SecretRef `json:"botTokenRef,omitzero"`
}

// ProviderScope bounds what a provider instance covers.
type ProviderScope struct {
	// Orgs are the GitHub orgs the provider covers.
	Orgs []string `json:"orgs,omitzero"`
	// Channels are the Slack channels the provider covers.
	Channels []string `json:"channels,omitzero"`
}

// TrustRule maps actors to a trust tier. The matchers are ANDed; a rule with none matches anyone.
type TrustRule struct {
	// Tier is the actor.tier this rule resolves to, e.g. maintainer, contributor or anyone.
	Tier string `json:"tier"`
	// Group matches the members of this Group.
	Group string `json:"group,omitzero"`
	// AuthorAssociation matches GitHub's author association, e.g. CONTRIBUTOR or COLLABORATOR.
	AuthorAssociation []string `json:"authorAssociation,omitzero"`
	// Bots matches these bot logins, e.g. dependabot[bot].
	Bots []string `json:"bots,omitzero"`
	// WorkspaceMember matches members of the Slack workspace.
	WorkspaceMember bool `json:"workspaceMember,omitzero"`
}

// ResyncPolicy says how often the provider's objects are re-observed.
type ResyncPolicy struct {
	// Every is the interval between two observations, e.g. 10m.
	Every Duration `json:"every"`
}

// ---- Group ---------------------------------------------------------------------------------

// Group is a named set of people, resolved per provider.
type Group struct {
	TypeMeta
	// Metadata gives the object its name (metadata.name), which references use, and its
	// labels.
	Metadata ObjectMeta `json:"metadata"`
	// Spec lists where the group's members come from.
	Spec GroupSpec `json:"spec"`
}

// GetName returns metadata.name.
func (g *Group) GetName() string { return g.Metadata.Name }

// Validate checks that each member source sets exactly one source.
func (g *Group) Validate() error {
	for i := range g.Spec.Members {
		if err := g.Spec.Members[i].Validate(); err != nil {
			return prefixField(fmt.Sprintf("spec.members[%d]", i), err)
		}
	}
	return nil
}

// GroupSpec is the spec of a Group.
type GroupSpec struct {
	// Members are where the group's members come from: each entry is one source on one
	// provider.
	Members []GroupSource `json:"members"`
	// Cache sets how long resolved members are kept.
	Cache *GroupCache `json:"cache,omitzero"`
}

// GroupSource is one source of members on one provider. Set exactly one of the sources.
type GroupSource struct {
	// Provider is the Provider the members are resolved on.
	Provider string `json:"provider"`
	// Team is a GitHub team, org/team-slug.
	Team string `json:"team,omitzero" jsonschema:"minLength=1"`
	// OrgRole takes an org's members with a role, e.g. its admins.
	OrgRole *OrgRole `json:"orgRole,omitzero"`
	// Users are logins, listed by hand.
	Users []string `json:"users,omitzero"`
	// UserGroup is a Slack user group.
	UserGroup string `json:"userGroup,omitzero" jsonschema:"minLength=1"`
}

// groupSources are the member names of GroupSource that are sources, in order.
var groupSources = []string{"team", "orgRole", "users", "userGroup"}

// Validate checks that exactly one source is set.
func (g *GroupSource) Validate() error {
	return exactlyOne("member source", groupSources,
		g.Team != "", g.OrgRole != nil, g.Users != nil, g.UserGroup != "")
}

// JSONSchemaExtend requires exactly one source.
func (GroupSource) JSONSchemaExtend(s *jsonschema.Schema) { s.OneOf = requiredOneOf(groupSources) }

// OrgRole selects the members of an org with a role, e.g. the admins.
type OrgRole struct {
	// Org is the GitHub org.
	Org string `json:"org"`
	// Role is the org role whose members are taken, e.g. admin.
	Role string `json:"role"`
}

// GroupCache says how long resolved members are cached.
type GroupCache struct {
	// TTL is how long resolved members are kept, e.g. 10m.
	TTL Duration `json:"ttl"`
}

// ---- Template ------------------------------------------------------------------------------

// Template is the text of notifications and approval prompts, one body per provider type.
type Template struct {
	TypeMeta
	// Metadata gives the object its name (metadata.name), which references use, and its
	// labels.
	Metadata ObjectMeta `json:"metadata"`
	// Spec is the message text, by provider type.
	Spec TemplateSpec `json:"spec"`
}

// GetName returns metadata.name.
func (t *Template) GetName() string { return t.Metadata.Name }

// TemplateSpec is the spec of a Template.
type TemplateSpec struct {
	// Bodies are the message text by provider type: github or slack.
	Bodies map[ProviderType]TemplateBody `json:"bodies"`
}

// JSONSchemaExtend limits the body keys to the provider types a catalog can use.
func (TemplateSpec) JSONSchemaExtend(s *jsonschema.Schema) {
	if p, ok := s.Properties.Get("bodies"); ok {
		p.PropertyNames = &jsonschema.Schema{Enum: []any{string(ProviderTypeGitHub), string(ProviderTypeSlack)}}
	}
}

// TemplateBody is either an inline Go text/template (written as a string) or, for Slack,
// a Block Kit file ({blocks: path}).
type TemplateBody struct {
	Text   string
	Blocks string
}

type templateBodyObject struct {
	Blocks string `json:"blocks"`
}

// MarshalJSON writes the text as a string, or the object form.
func (b TemplateBody) MarshalJSON() ([]byte, error) {
	if b.Blocks == "" {
		return json.Marshal(b.Text)
	}
	if b.Text != "" {
		return nil, errors.New("template body: set text or blocks, not both")
	}
	return json.Marshal(templateBodyObject{Blocks: b.Blocks})
}

// UnmarshalJSON accepts a string or {blocks: path}.
func (b *TemplateBody) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) > 0 && data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*b = TemplateBody{Text: s}
		return nil
	}
	var o templateBodyObject
	if err := strictJSON(data, &o); err != nil {
		return fmt.Errorf("template body: want a string or {blocks: path}: %w", err)
	}
	if o.Blocks == "" {
		return errors.New("template body: blocks must not be empty")
	}
	*b = TemplateBody{Blocks: o.Blocks}
	return nil
}

// JSONSchema describes TemplateBody as oneOf [string, {blocks}].
func (TemplateBody) JSONSchema() *jsonschema.Schema {
	obj := &jsonschema.Schema{
		Type:                 "object",
		Properties:           jsonschema.NewProperties(),
		Required:             []string{"blocks"},
		AdditionalProperties: jsonschema.FalseSchema,
	}
	obj.Properties.Set("blocks", &jsonschema.Schema{Type: "string", MinLength: ptr(uint64(1)), Description: "Path of a Slack Block Kit JSON file."})
	return &jsonschema.Schema{OneOf: []*jsonschema.Schema{
		{Type: "string", Description: "An inline Go text/template."},
		obj,
	}}
}

// ---- Rule ----------------------------------------------------------------------------------

// Rule is when and what. It has no scope: the RuleSets that select it decide where it applies.
type Rule struct {
	TypeMeta
	// Metadata gives the object its name (metadata.name), which references use, and its
	// labels.
	Metadata ObjectMeta `json:"metadata"`
	// Spec is when the rule fires (on, where) and what it does (actions).
	Spec RuleSpec `json:"spec"`
}

// GetName returns metadata.name.
func (r *Rule) GetName() string { return r.Metadata.Name }

// Validate checks the rule's actions (exactly one member each).
func (r *Rule) Validate() error { return r.Spec.validate("spec") }

// RuleSpec is the spec of a Rule.
type RuleSpec struct {
	// RuleSet ties a standalone rule to one RuleSet, which then selects it; most rules leave it unset and are selected by label.
	RuleSet string `json:"ruleSet,omitzero"`
	// ProviderSelector names the provider types or families the rule is written for
	// (validation only; RuleSets bind instances). Not needed for factory.*-only rules.
	ProviderSelector *LabelSelector `json:"providerSelector,omitzero"`
	// On are the event types the rule listens on. ["*"], alone, is every event type some
	// other rule of the catalog listens on, minus except: a gate such as closed-gate
	// covers new event types without a hand-kept list. A wildcard rule is a candidate only
	// alongside a rule that names the event type, so it never makes an event worth
	// evaluating on its own.
	On []EventType `json:"on"`
	// Except are the event types a wildcard rule (on: ["*"]) does not listen on; only with
	// on: ["*"].
	Except []EventType `json:"except,omitzero"`
	// Where is CEL over event, actor, item, run, approval, provider, params, now.
	Where string `json:"where,omitzero"`
	// Vars are named CEL expressions over the same variables as where, usable as
	// vars.<name> in where and in "=" action values. A var can't use another var.
	Vars map[string]string `json:"vars,omitzero"`
	// Params are the rule's declared params and their defaults, used as {{ params.<name> }}; RuleSets override them.
	Params map[string]any `json:"params,omitzero"`
	// Actions are what the rule does when it matches, in order: each sets exactly one of
	// dispatch, set, notify, cancel, link, effect, redispatch or requestApproval.
	Actions []Action `json:"actions"`
	// Phase places the rule in the evaluation order: gate, record, act, then notify. Each
	// phase is a band of priorities (see factory catalog reference phases); without a
	// priority, the rule gets the band's default.
	Phase Phase `json:"phase,omitzero" jsonschema:"enum=gate,enum=record,enum=act,enum=notify"`
	// Priority orders rules, highest first: with a phase, within the phase's band (0 is unset);
	// without one, as it is.
	Priority int `json:"priority,omitzero"`
	// Final stops the evaluation when the rule matches: the rules after it don't run.
	Final bool `json:"final,omitzero"`
	// Debounce collapses a burst of matching events into one firing.
	Debounce *Debounce `json:"debounce,omitzero"`
	// Schedule is a cron expression, only with on: [factory.schedule.tick].
	Schedule string `json:"schedule,omitzero"`
}

// AnyEvent is the wildcard of a rule's on: every event type, minus the rule's except.
const AnyEvent EventType = "*"

// Wildcard reports whether the rule listens on every event type (on: ["*"]).
func (s *RuleSpec) Wildcard() bool { return slices.Contains(s.On, AnyEvent) }

// ListensOn reports whether the rule listens on t: t is in on, or on is ["*"] and t is not in
// except.
func (s *RuleSpec) ListensOn(t EventType) bool {
	if t == AnyEvent {
		return false
	}
	return slices.Contains(s.On, t) || (s.Wildcard() && !slices.Contains(s.Except, t))
}

// JSONSchemaExtend lets on hold the wildcard "*" besides the event vocabulary.
func (RuleSpec) JSONSchemaExtend(s *jsonschema.Schema) {
	on, ok := s.Properties.Get("on")
	if !ok || on.Items == nil {
		return
	}
	on.Items = &jsonschema.Schema{AnyOf: []*jsonschema.Schema{
		on.Items,
		{Type: "string", Const: string(AnyEvent), Description: "every event type, minus except"},
	}}
}

func (s *RuleSpec) validate(path string) error {
	if err := s.validateOrder(); err != nil {
		return prefixField(path, err)
	}
	for _, name := range sortedKeys(s.Vars) {
		if !varNameRE.MatchString(name) {
			return &ValidationError{Field: path + ".vars." + name, Message: fmt.Sprintf("%q is not a var name (a letter or _, then letters, digits or _)", name)}
		}
	}
	for i := range s.Actions {
		if err := s.Actions[i].Validate(); err != nil {
			return prefixField(fmt.Sprintf("%s.actions[%d]", path, i), err)
		}
	}
	return nil
}

// Debounce collapses bursts of events into one action.
type Debounce struct {
	// Window is how long a burst lasts, e.g. 5m.
	Window Duration `json:"window"`
	// Key is CEL giving what bursts are grouped by; default the work item.
	Key string `json:"key,omitzero"`
}

// Action is a tagged union: exactly one member is set. String values starting with "=" are
// CEL evaluated at runtime; "{{ params.x }}" is substituted at catalog load.
type Action struct {
	// Dispatch creates a task from a TaskSpec, waiting in a queue.
	Dispatch *DispatchAction `json:"dispatch,omitzero"`
	// Set updates work-item state keys; values are literals or "=CEL".
	Set map[string]any `json:"set,omitzero"`
	// Notify sends a message from a Template; no LLM involved.
	Notify *NotifyAction `json:"notify,omitzero"`
	// RequestApproval asks a group to approve (not supported yet): the catalog accepts it,
	// but the rule's evaluation reports it as unsupported and does nothing.
	RequestApproval *ApprovalSpec `json:"requestApproval,omitzero"`
	// Cancel stops the work item's active tasks of one TaskSpec.
	Cancel *CancelAction `json:"cancel,omitzero"`
	// Link adds a provider object to the work item.
	Link *LinkAction `json:"link,omitzero"`
	// Effect makes a direct provider change without an LLM, e.g. { op: label.add, labels:
	// [needs-human] }.
	Effect *EffectAction `json:"effect,omitzero"`
	// Redispatch compiles one of the work item's finished tasks again as a new Pending task,
	// with optional guidance for the model (the redispatch command's path).
	Redispatch *RedispatchAction `json:"redispatch,omitzero"`
}

// ActionTypes are the member names of Action, in order.
var ActionTypes = []string{"dispatch", "set", "notify", "requestApproval", "cancel", "link", "effect", "redispatch"}

// Type returns the name of the member that is set, or "" when none is.
func (a *Action) Type() string {
	set := a.members()
	if len(set) == 1 {
		return set[0]
	}
	return ""
}

func (a *Action) members() []string {
	var set []string
	for i, ok := range []bool{
		a.Dispatch != nil, a.Set != nil, a.Notify != nil, a.RequestApproval != nil,
		a.Cancel != nil, a.Link != nil, a.Effect != nil, a.Redispatch != nil,
	} {
		if ok {
			set = append(set, ActionTypes[i])
		}
	}
	return set
}

// Validate checks that exactly one member is set, and the notify destinations.
func (a *Action) Validate() error {
	switch set := a.members(); len(set) {
	case 1:
	case 0:
		return &ValidationError{Message: fmt.Sprintf("action has no member: set exactly one of %v", ActionTypes)}
	default:
		return &ValidationError{Message: fmt.Sprintf("action has %d members %v: set exactly one", len(set), set)}
	}
	if a.Notify != nil {
		for i := range a.Notify.To {
			if err := a.Notify.To[i].Validate(); err != nil {
				return prefixField(fmt.Sprintf("notify.to[%d]", i), err)
			}
		}
	}
	return nil
}

// exactlyOne returns a *ValidationError unless exactly one of set is true; names labels them.
func exactlyOne(what string, names []string, set ...bool) error {
	var got []string
	for i, ok := range set {
		if ok {
			got = append(got, names[i])
		}
	}
	switch len(got) {
	case 1:
		return nil
	case 0:
		return &ValidationError{Message: fmt.Sprintf("%s sets none of %v: set exactly one", what, names)}
	default:
		return &ValidationError{Message: fmt.Sprintf("%s sets %v: set exactly one of %v", what, got, names)}
	}
}

// requiredOneOf is a schema oneOf that is satisfied when exactly one of names is present.
func requiredOneOf(names []string) []*jsonschema.Schema {
	out := make([]*jsonschema.Schema, len(names))
	for i, n := range names {
		out[i] = &jsonschema.Schema{Required: []string{n}}
	}
	return out
}

// JSONSchemaExtend enforces the one-of in the schema: every property is a member and
// additional properties are refused, so exactly one property means exactly one member.
func (Action) JSONSchemaExtend(s *jsonschema.Schema) {
	s.MinProperties = ptr(uint64(1))
	s.MaxProperties = ptr(uint64(1))
}

// DispatchAction creates a Task (Pending) in a queue.
type DispatchAction struct {
	// TaskSpec names the TaskSpec of the task to create.
	TaskSpec string `json:"taskSpec"`
	// Queue names the Queue the task waits in.
	Queue string `json:"queue"`
	// Inputs must match the TaskSpec's declared inputs.
	Inputs map[string]any `json:"inputs,omitzero"`
	// Harness asks for a harness and config, inside the TaskSpec's constraints: an object or "=CEL".
	Harness *ExprOr[HarnessRequest] `json:"harness,omitzero"`
	// Requires lists agent labels the task needs.
	Requires *Requires `json:"requires,omitzero"`
	// Context lists what the agent is given, e.g. event.object.
	Context []string `json:"context,omitzero"`
	// Target is the repo or object to work on, when it isn't the event's object.
	Target *Target `json:"target,omitzero"`
}

// NotifyAction sends a templated message through the providers; no LLM involved.
type NotifyAction struct {
	// Template names the Template of the message.
	Template string `json:"template"`
	// To are the recipients: each a group, a channel or the work item.
	To []Destination `json:"to"`
}

// Destination is one recipient of a notification. Set one of group, channel or item.
type Destination struct {
	// Group sends to the members of this Group.
	Group string `json:"group,omitzero" jsonschema:"minLength=1"`
	// Via names the Provider the message goes through, e.g. slack-ccf.
	Via string `json:"via,omitzero"`
	// As is how a Group is reached: a mention or a dm.
	As string `json:"as,omitzero" jsonschema:"enum=mention,enum=dm"`
	// Channel sends to a channel on a provider.
	Channel *ChannelRef `json:"channel,omitzero"`
	// Item comments on, or replies in, the work item's linked objects.
	Item string `json:"item,omitzero" jsonschema:"enum=primary,enum=threads,enum=all"`
}

// destinationTargets are the member names of Destination that pick the recipient.
var destinationTargets = []string{"group", "channel", "item"}

// Validate checks that exactly one of group, channel or item is set.
func (d *Destination) Validate() error {
	return exactlyOne("destination", destinationTargets, d.Group != "", d.Channel != nil, d.Item != "")
}

// JSONSchemaExtend requires exactly one of group, channel or item.
func (Destination) JSONSchemaExtend(s *jsonschema.Schema) {
	s.OneOf = requiredOneOf(destinationTargets)
}

// ChannelRef is a channel on a provider.
type ChannelRef struct {
	// Provider names the Provider the channel is on.
	Provider string `json:"provider"`
	// Name is the channel, e.g. #ccf-docs.
	Name string `json:"name"`
}

// CancelAction cancels the active tasks of a task spec for the work item.
type CancelAction struct {
	// TaskSpec names the TaskSpec whose active tasks are cancelled.
	TaskSpec string `json:"taskSpec"`
}

// LinkAction adds a provider object to the work item.
type LinkAction struct {
	// From is CEL giving the object ref.
	From string `json:"from"`
}

// RedispatchAction redispatches one of the rule's work item's tasks, as the redispatch command
// does, with optional guidance.
type RedispatchAction struct {
	// Task is the id of the task to redispatch: a literal id or "=CEL" giving one, e.g.
	// "=item.state.escalatedTask".
	Task string `json:"task" jsonschema:"minLength=1"`
	// Guidance is optional direction for the model: "=CEL" giving a string, or a list of
	// comments shaped like event.comments (author, body, createdAt, url), which the
	// dispatcher renders as the discussion; any other string is the text itself.
	Guidance string `json:"guidance,omitzero"`
}

// EffectAction is a direct, no-LLM provider effect: the op, an optional target and the
// op-specific fields written inline, e.g. { op: label.add, labels: [needs-human] }.
//
// Inline fields keep the catalog readable (design/04-flows.md). The Effector HTTP request is
// {op, target, args, idempotencyKey}; the dispatcher maps Args to args.
type EffectAction struct {
	// Op is the effect, e.g. label.add or comment.
	Op EffectOp `json:"op"`
	// Target is the object to act on: primary, a ref, or "=CEL".
	Target string `json:"target,omitzero"`
	// Args are the op-specific fields, every key other than op and target. The catalog
	// loader checks them per op.
	Args map[string]any `json:"-"`
}

// effectReserved are the keys EffectAction itself owns; args can't use them.
var effectReserved = map[string]bool{"op": true, "target": true, "args": true}

// UnmarshalJSON reads op and target, and collects every other key into Args.
func (e *EffectAction) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if _, ok := fields["args"]; ok {
		return errors.New(`effect: write the op-specific fields inline next to op, not under "args"`)
	}
	raw, ok := fields["op"]
	if !ok {
		return errors.New("effect: op is required")
	}
	var out EffectAction
	if err := json.Unmarshal(raw, &out.Op); err != nil {
		return fmt.Errorf("effect: op: %w", err)
	}
	if raw, ok := fields["target"]; ok {
		if err := json.Unmarshal(raw, &out.Target); err != nil {
			return fmt.Errorf("effect: target: %w", err)
		}
	}
	for k, raw := range fields {
		if effectReserved[k] {
			continue
		}
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			return fmt.Errorf("effect: %s: %w", k, err)
		}
		if out.Args == nil {
			out.Args = make(map[string]any, len(fields))
		}
		out.Args[k] = v
	}
	*e = out
	return nil
}

// MarshalJSON writes op, target, then the op-specific fields inline in sorted key order.
func (e EffectAction) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	write := func(k string, v any) error {
		if b.Len() > 1 {
			b.WriteByte(',')
		}
		kb, err := json.Marshal(k)
		if err != nil {
			return err
		}
		vb, err := json.Marshal(v)
		if err != nil {
			return fmt.Errorf("effect: %s: %w", k, err)
		}
		b.Write(kb)
		b.WriteByte(':')
		b.Write(vb)
		return nil
	}
	b.WriteByte('{')
	if err := write("op", e.Op); err != nil {
		return nil, err
	}
	if e.Target != "" {
		if err := write("target", e.Target); err != nil {
			return nil, err
		}
	}
	keys := make([]string, 0, len(e.Args))
	for k := range e.Args {
		if effectReserved[k] {
			return nil, fmt.Errorf("effect: args key %q collides with a field of the effect", k)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := write(k, e.Args[k]); err != nil {
			return nil, err
		}
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

// JSONSchemaExtend allows the inline op-specific fields.
func (EffectAction) JSONSchemaExtend(s *jsonschema.Schema) {
	s.AdditionalProperties = jsonschema.TrueSchema
	s.Not = &jsonschema.Schema{Required: []string{"args"}}
	s.Description = "A direct provider effect: op, an optional target, and the op-specific fields inline (e.g. labels for label.add). The catalog loader checks those fields per op."
}

// ---- RuleSet -------------------------------------------------------------------------------

// RuleSet is where rules apply: it binds provider instances, sets the scope, selects rules
// and overrides their params. Rules only fire through a RuleSet.
type RuleSet struct {
	TypeMeta
	// Metadata gives the object its name (metadata.name), which references use, and its
	// labels.
	Metadata ObjectMeta `json:"metadata"`
	// Spec is where the RuleSet applies (providers, scope) and which rules it runs there.
	Spec RuleSetSpec `json:"spec"`
}

// GetName returns metadata.name.
func (r *RuleSet) GetName() string { return r.Metadata.Name }

// Validate checks the inline rules' actions.
func (r *RuleSet) Validate() error {
	for i := range r.Spec.InlineRules {
		if err := r.Spec.InlineRules[i].Spec.validate(fmt.Sprintf("spec.inlineRules[%d].spec", i)); err != nil {
			return err
		}
	}
	return nil
}

// RuleSetSpec is the spec of a RuleSet.
type RuleSetSpec struct {
	// ProviderSelector binds provider instances.
	ProviderSelector LabelSelector `json:"providerSelector"`
	// Scope narrows the RuleSet to repos (globs) or channels.
	Scope *Scope `json:"scope,omitzero"`
	// Rules picks the rules the RuleSet runs: refs and selector, minus exclude.
	Rules RuleSelection `json:"rules"`
	// Overrides are per-rule params, by rule name.
	Overrides map[string]map[string]any `json:"overrides,omitzero"`
	// Defaults are params applied to every selected rule unless the rule overrides them.
	Defaults map[string]any `json:"defaults,omitzero"`
	// Budget caps the spend of the tasks the RuleSet dispatches.
	Budget *Budget `json:"budget,omitzero"`
	// Order breaks ties between RuleSets: rules of equal priority are evaluated in the
	// order of their RuleSets' order, lowest first, then by RuleSet name. Default 0.
	Order int `json:"order,omitzero"`
	// StateKeys are the only keys `set` may write, when declared.
	StateKeys []string `json:"stateKeys,omitzero"`
	// StateValues are the values a state key may hold, by key: `set` literals and where
	// comparisons (item.state.<key> == '<value>') must use one of them. A key without
	// declared values is unconstrained. With stateKeys declared, every key here is one of
	// them.
	StateValues map[string][]string `json:"stateValues,omitzero"`
	// InlineRules are rules defined in the RuleSet itself, selected implicitly.
	InlineRules []InlineRule `json:"inlineRules,omitzero"`
}

// InlineRule is a Rule written inside a RuleSet, without apiVersion and kind.
type InlineRule struct {
	// Metadata names the inline rule (metadata.name) and labels it.
	Metadata ObjectMeta `json:"metadata"`
	// Spec is when the rule fires and what it does, as in a Rule.
	Spec RuleSpec `json:"spec"`
}

// Scope narrows a RuleSet to repos (globs) or channels.
type Scope struct {
	// Repos are the repos the RuleSet covers, as owner/repo globs.
	Repos []string `json:"repos,omitzero"`
	// Exclude are repo globs taken out of repos.
	Exclude []string `json:"exclude,omitzero"`
	// Channels are the Slack channels the RuleSet covers.
	Channels []string `json:"channels,omitzero"`
	// Branches are branch globs the RuleSet covers; empty is every branch.
	Branches []string `json:"branches,omitzero"`
}

// RuleSelection picks rules: refs ∪ selector, minus exclude.
type RuleSelection struct {
	// Refs are rules selected by name.
	Refs []string `json:"refs,omitzero"`
	// Selector picks rules by label, e.g. { matchLabels: { pack: intake } }.
	Selector *LabelSelector `json:"selector,omitzero"`
	// Exclude are rule names taken out of the selection.
	Exclude []string `json:"exclude,omitzero"`
}

// Budget caps spend.
type Budget struct {
	// Daily is the limit per day; an unset limit is unlimited.
	Daily *BudgetLimit `json:"daily,omitzero"`
}

// BudgetLimit is one budget window's limits; an unset limit is unlimited.
type BudgetLimit struct {
	// Runs caps the runs per window.
	Runs int `json:"runs,omitzero"`
	// Tokens caps the model tokens per window.
	Tokens int64 `json:"tokens,omitzero"`
	// USD caps the spend per window, in US dollars.
	USD float64 `json:"usd,omitzero"`
}

// ---- TaskSpec ------------------------------------------------------------------------------

// TaskSpec is what and how for one role, with no triggers or transitions.
type TaskSpec struct {
	TypeMeta
	// Metadata gives the object its name (metadata.name), which references use, and its
	// labels.
	Metadata ObjectMeta `json:"metadata"`
	// Spec is what a task of this kind runs: its inputs, prompt, harness, workspace and
	// limits.
	Spec TaskSpecSpec `json:"spec"`
}

// GetName returns metadata.name.
func (t *TaskSpec) GetName() string { return t.Metadata.Name }

// Validate checks the limits (Limits.Validate), the workspace (Workspace.Validate), and that
// an environment's versions.input names one of the spec's inputs.
func (t *TaskSpec) Validate() error {
	if err := t.Spec.Limits.Validate(); err != nil {
		return prefixField("spec.limits", err)
	}
	ws := t.Spec.Workspace
	if ws == nil {
		return nil
	}
	if err := ws.Validate(); err != nil {
		return prefixField("spec.workspace", err)
	}
	if env := ws.Environment; env != nil && env.Versions != nil && env.Versions.Input != "" {
		if _, ok := t.Spec.Inputs[env.Versions.Input]; !ok {
			return &ValidationError{
				Field:   "spec.workspace.environment.versions.input",
				Message: fmt.Sprintf("%q is not one of spec.inputs", env.Versions.Input),
				Err:     ErrEnvVersionsInput,
			}
		}
	}
	return nil
}

// TaskSpecSpec is the spec of a TaskSpec. String fields that depend on inputs may be "=CEL".
type TaskSpecSpec struct {
	// Description says what the task does, for people reading the catalog.
	Description string `json:"description,omitzero"`
	// Inputs are the declared, typed inputs that dispatch.inputs must satisfy.
	Inputs map[string]InputSpec `json:"inputs,omitzero"`
	// Instructions are the prompt template the harness is given.
	Instructions *Instructions `json:"instructions,omitzero"`
	// Skills pins skills from a skills repo for the task.
	Skills []SkillRef `json:"skills,omitzero"`
	// Requires lists agent labels needed; dispatch can add to it.
	Requires *Requires `json:"requires,omitzero"`
	// Harness says which harnesses and models the task may use, and the default.
	Harness *HarnessPolicy `json:"harness,omitzero"`
	// Workspace is what the agent checks out and brings up.
	Workspace *Workspace `json:"workspace,omitzero"`
	// Identity is the factory identity the task acts as: author or reviewer.
	Identity string `json:"identity,omitzero"`
	// Permissions are the provider token's permissions, e.g. contents: write.
	Permissions map[string]string `json:"permissions,omitzero"`
	// Effects lists what the task may do on the provider.
	Effects *EffectsPolicy `json:"effects,omitzero"`
	// Limits bound a run: turns, wall clock, cost, CPUs and memory.
	Limits *Limits `json:"limits,omitzero"`
	// Output is the result the task must return: its schema and outcomes.
	Output *OutputSpec `json:"output,omitzero"`
}

// InputSpec declares one TaskSpec input.
type InputSpec struct {
	// Type is the input's JSON type.
	Type string `json:"type,omitzero" jsonschema:"enum=string,enum=number,enum=integer,enum=boolean,enum=object,enum=array"`
	// Enum are the values the input may take.
	Enum []any `json:"enum,omitzero"`
	// Default is the value an input that isn't given takes.
	Default any `json:"default,omitzero"`
	// Required inputs must be given by every dispatch.
	Required bool `json:"required,omitzero"`
}

// Instructions is the prompt template.
type Instructions struct {
	// Template is the prompt template's path under prompts/, e.g. prompts/implement.md.tmpl.
	Template string `json:"template"`
	// Headless runs the harness without interaction (the default).
	Headless *bool `json:"headless,omitzero"`
}

// SkillRef pins skills from a skills repo. Commit is filled in on a Task.
type SkillRef struct {
	// Source is the skills repository, a name or a URL.
	Source string `json:"source"`
	// Ref is the tag or branch of the skills repository.
	Ref string `json:"ref,omitzero"`
	// Commit is the commit Ref resolved to; the dispatcher fills it on a Task.
	Commit string `json:"commit,omitzero"`
	// Use are the skills the task loads; empty is all of them.
	Use []string `json:"use,omitzero"`
}

// Requires lists the agent labels a task needs.
type Requires struct {
	// Labels are the agent labels the task needs, e.g. arch=arm64.
	Labels []string `json:"labels,omitzero"`
}

// HarnessPolicy is a TaskSpec's harness constraints and default request.
type HarnessPolicy struct {
	// Allowed are constraints: nothing outside them runs for this task spec.
	Allowed []HarnessConstraint `json:"allowed,omitzero"`
	// Default is the harness and config a task gets when its dispatch asks for none.
	Default *HarnessRequest `json:"default,omitzero"`
}

// HarnessConstraint bounds what a harness may run. Strings are patterns.
type HarnessConstraint struct {
	// Name is the harness, e.g. codex or claude; a pattern.
	Name string `json:"name"`
	// Models are the model patterns allowed.
	Models StringOrList `json:"models,omitzero"`
	// ReasoningEffort are the efforts allowed.
	ReasoningEffort StringOrList `json:"reasoningEffort,omitzero"`
}

// HarnessRequest asks for a harness and config. Strings are patterns; it must fall inside the
// TaskSpec's constraints.
type HarnessRequest struct {
	// Name is the harness asked for; a pattern.
	Name string `json:"name"`
	// Config asks for a model and effort.
	Config *HarnessConfig `json:"config,omitzero"`
}

// HarnessConfig is a requested harness config.
type HarnessConfig struct {
	// Model is the model asked for; a pattern or a list of them.
	Model StringOrList `json:"model,omitzero"`
	// ReasoningEffort is the effort asked for, from minimal, low, medium, high and max.
	ReasoningEffort StringOrList `json:"reasoningEffort,omitzero"`
	// Prefer orders candidate models when several match.
	Prefer []string `json:"prefer,omitzero"`
}

// Workspace says what the agent checks out.
type Workspace struct {
	// Repos are mounted repos; at most one is rw.
	Repos []RepoMount `json:"repos,omitzero"`
	// Checkout is how the target repo is checked out when no repo is rw: read-only, or
	// rebase-only (writable, for merges).
	Checkout string `json:"checkout,omitzero"`
	// PublicReads lets the agent clone public repos anonymously at runtime, and says the ro
	// repos are public: they are cloned anonymously and get no read-only token.
	PublicReads *bool `json:"publicReads,omitzero"`
	// Environment is what the task's VM workspace brings up before the harness runs, written
	// here; environmentRef names a shared one instead.
	Environment *EnvironmentSpec `json:"environment,omitzero"`
	// EnvironmentRef names a catalog Environment to use as environment, which it excludes.
	// The catalog loader resolves it, so the Task is the same as with the environment inline.
	EnvironmentRef string `json:"environmentRef,omitzero"`
}

// ---- Environment ---------------------------------------------------------------------------

// Environment is a named workspace environment that TaskSpecs share by
// workspace.environmentRef instead of each repeating it.
type Environment struct {
	TypeMeta
	// Metadata gives the object its name (metadata.name), which references use, and its
	// labels.
	Metadata ObjectMeta `json:"metadata"`
	// Spec is what a task's workspace brings up before the harness runs.
	Spec EnvironmentSpec `json:"spec"`
}

// GetName returns metadata.name.
func (e *Environment) GetName() string { return e.Metadata.Name }

// Validate checks the spec (EnvironmentSpec.Validate).
func (e *Environment) Validate() error {
	if err := e.Spec.Validate(); err != nil {
		return prefixField("spec", err)
	}
	return nil
}

// EnvironmentSpec is what a task's workspace brings up before the harness runs: plain
// commands run as root inside the task's VM workspace, which has its own Docker. It never runs
// on the dispatcher, and the factory knows nothing about what the commands start.
type EnvironmentSpec struct {
	// Versions says where component versions come from; the compiler resolves them into the
	// Task's spec.versions.
	Versions *VersionSource `json:"versions,omitzero"`
	// Setup runs first (install tools the base image lacks); Up brings the environment up;
	// Down runs best effort at the end. Each is a shell script for /bin/bash, at most 64 KiB.
	Setup string `json:"setup,omitzero"`
	// Up brings the environment up, after setup.
	Up string `json:"up,omitzero"`
	// Down runs best effort when the task ends.
	Down string `json:"down,omitzero"`
	// Ready is checked after up; the run fails (environment failure) if it isn't ready in time.
	Ready *ReadyCheck `json:"ready,omitzero"`
	// Exposes are exported to the harness's environment: FACTORY_* names to values, typically
	// URLs inside the workspace (FACTORY_STACK_URL: http://localhost:8000). At most 20; no
	// name the runtime sets itself (FACTORY_API, FACTORY_HARNESS and the like,
	// FACTORY_VERSION_*).
	Exposes map[string]string `json:"exposes,omitzero"`
	// Egress narrows the workspace's network; by default it is open through the gateway.
	// Egress widens what a prompt-injected run could reach, so a catalog change to egress.allow
	// (or a mode away from deny-by-default) needs two approvals (FACTORY-CAT-002).
	Egress *EgressPolicy `json:"egress,omitzero"`
}

// VersionSource is where an environment's component versions come from.
type VersionSource struct {
	// From is latest (each component's latest final release), inputs (a map in the task's
	// inputs) or train (a release-train reference in the task's inputs).
	From string `json:"from" jsonschema:"enum=latest,enum=inputs,enum=train"`
	// Input names the TaskSpec input that holds the map (inputs) or the train reference
	// (train). Required for those two, forbidden for latest.
	Input string `json:"input,omitzero"`
}

// ReadyCheck is how the runtime waits for an environment.
type ReadyCheck struct {
	// HTTP URLs that must each answer 2xx or 3xx; at most 10, http or https.
	HTTP []string `json:"http,omitzero"`
	// Timeout for all of them together; default 15m, at most 60m.
	Timeout Duration `json:"timeout,omitzero"`
}

// EgressPolicy narrows a workspace's network.
type EgressPolicy struct {
	// Mode is default (open through the gateway, except its denied ranges) or deny-by-default
	// (only Allow, plus the git host and the dispatcher).
	Mode string `json:"mode,omitzero" jsonschema:"enum=default,enum=deny-by-default"`
	// Allow are hostnames reachable under deny-by-default: each a lowercase hostname of at
	// least two labels with an optional port and an optional single leading "*." label
	// followed by at least two labels (*.example.com, not *.com); no scheme, path, userinfo,
	// IP literal or localhost; at most 20. Only valid with deny-by-default.
	Allow []string `json:"allow,omitzero"`
}

// RepoMount is one repo in the workspace.
type RepoMount struct {
	// Ref is owner/repo@ref, or "=CEL".
	Ref string `json:"ref"`
	// Mode is ro (read-only) or rw (the task's one writable repo).
	Mode string `json:"mode,omitzero" jsonschema:"enum=ro,enum=rw"`
}

// EffectsPolicy is what a task may do.
type EffectsPolicy struct {
	// Allow are the effect ops the task may run.
	Allow []EffectOp `json:"allow,omitzero"`
	// Labels are globs every label an effect can write is checked against: label.add/remove,
	// and the labels other ops carry (create-issue and pr.open labels, pr.merge's mergeLabel).
	Labels []string `json:"labels,omitzero"`
}

// Limits bound a run.
type Limits struct {
	// MaxTurns caps the harness's turns.
	MaxTurns int `json:"maxTurns,omitzero"`
	// MaxWallClock caps the run's duration.
	MaxWallClock Duration `json:"maxWallClock,omitzero"`
	// MaxCostUSD caps the run's cost, in US dollars.
	MaxCostUSD float64 `json:"maxCostUSD,omitzero"`
	// CPUs is the workspace VM's vCPUs for this task: at least 1, and hard-capped at the
	// agent's workspace.size.cpus. A larger request gets workspace.size.cpus, and the run says
	// so (a warning in the agent's log and a progress message with the requested and the
	// granted size). There is no budget or overcommit, by design: a task that needs more runs
	// on an agent whose workspace.size is that big (requires.labels can pick one). A smaller
	// value is taken as given: on tart the VM gets cpus vCPUs; on kata the container gets
	// max(cpus-1, 1) and Kata adds a vCPU of its own, so cpus 1 and cpus 2 both give a 2-vCPU
	// guest. Unset means the agent's size.
	CPUs int `json:"cpus,omitzero"`
	// Memory is the workspace VM's memory for this task: a whole number of GiB in the form of
	// the agent's workspace.size.memory (e.g. "4Gi"), at least 2Gi on every driver (the minimum
	// workspace.size.memory has too), and hard-capped at the agent's workspace.size.memory as
	// cpus is: a larger request gets workspace.size.memory, and the run says so. A value in
	// between is taken as given. Unset means the agent's size.
	Memory string `json:"memory,omitzero"`
}

// OutputSpec is the expected Result: its spec-specific schema and outcomes.
type OutputSpec struct {
	// Schema is the result's JSON Schema, a path under schemas/.
	Schema string `json:"schema,omitzero"`
	// Outcomes are the values the result's outcome may take; rules read them as run.outcome.
	Outcomes []string `json:"outcomes,omitzero"`
}

// ---- Queue and Pool ------------------------------------------------------------------------

// Queue holds tasks until a pool's agents take them.
type Queue struct {
	TypeMeta
	// Metadata gives the object its name (metadata.name), which references use, and its
	// labels.
	Metadata ObjectMeta `json:"metadata"`
	// Spec is the pool the queue's tasks run on, and its concurrency, priority, budget and
	// retries.
	Spec QueueSpec `json:"spec"`
}

// GetName returns metadata.name.
func (q *Queue) GetName() string { return q.Metadata.Name }

// QueueSpec is the spec of a Queue.
type QueueSpec struct {
	// Pool names the Pool whose agents take the queue's tasks.
	Pool string `json:"pool"`
	// Concurrency caps the queue's running tasks; 0 is unlimited.
	Concurrency int `json:"concurrency,omitzero"`
	// Priority orders queues of one pool, highest first.
	Priority int `json:"priority,omitzero"`
	// Budget caps the spend of the queue's tasks.
	Budget *Budget `json:"budget,omitzero"`
	// Retry says how often, and on what, a task is retried.
	Retry *RetryPolicy `json:"retry,omitzero"`
}

// RetryReason is a failure that may be retried. Throttling never consumes an attempt.
type RetryReason string

// Retry reasons.
const (
	RetryAgentLost    RetryReason = "agent-lost"
	RetryInfraFailure RetryReason = "infra-failure"
)

// RetryPolicy says how often, and on what, a task is retried.
type RetryPolicy struct {
	// Max is how many times a task is retried.
	Max int `json:"max"`
	// On are the failures retried: agent-lost, infra-failure.
	On []RetryReason `json:"on,omitzero"`
}

// PoolMode is how a pool gets agents.
type PoolMode string

// Pool modes.
const (
	PoolRegistered PoolMode = "registered"
	PoolEphemeral  PoolMode = "ephemeral"
)

// Pool is who takes tasks out of queues and how capacity scales.
type Pool struct {
	TypeMeta
	// Metadata gives the object its name (metadata.name), which references use, and its
	// labels.
	Metadata ObjectMeta `json:"metadata"`
	// Spec is which agents may join the pool and, for an ephemeral pool, how it runs them.
	Spec PoolSpec `json:"spec"`
}

// GetName returns metadata.name.
func (p *Pool) GetName() string { return p.Metadata.Name }

// PoolSpec is the spec of a Pool. Backend, Image, Scaling and LLMAuth are for ephemeral pools.
type PoolSpec struct {
	// Mode is registered (agents people lend) or ephemeral (agents a backend starts).
	Mode PoolMode `json:"mode" jsonschema:"enum=registered,enum=ephemeral"`
	// Admission is for a registered pool: who is expected to lend agents to it
	// (informational).
	Admission *Admission `json:"admission,omitzero"`
	// Lease sets how long an agent holds a task and how many it holds at once.
	Lease *LeasePolicy `json:"lease,omitzero"`
	// Require is the minimum an agent must offer to join.
	Require *PoolRequirements `json:"require,omitzero"`
	// Fairness orders agents that can take a task: prefer-limited (default) or prefer-unlimited.
	Fairness string `json:"fairness,omitzero"`
	// Backend runs the agents of an ephemeral pool.
	Backend *PoolBackend `json:"backend,omitzero"`
	// Image is the ephemeral agents' container image.
	Image string `json:"image,omitzero"`
	// Scaling bounds an ephemeral pool's size.
	Scaling *Scaling `json:"scaling,omitzero"`
	// LLMAuth is the model credential an ephemeral pool's agents use.
	LLMAuth *LLMAuth `json:"llmAuth,omitzero"`
}

// Admission marks a registered pool that takes enrollments: an admin creates each one, naming
// the agent's owner. The dispatcher reads neither field: tokenRef named the removed join
// token's secret, and owners, shown in the UI, is informational (who is expected to lend
// agents here).
type Admission struct {
	// TokenRef is no longer read: it named the removed join token's secret.
	TokenRef SecretRef `json:"tokenRef"`
	// Owners is the Group of the people expected to lend agents here (informational: the
	// admin who mints an enrollment names its owner).
	Owners string `json:"owners"`
}

// LeasePolicy sets lease timing.
type LeasePolicy struct {
	// TTL is how long an agent's lease on a task lasts without a heartbeat, e.g. 2m.
	TTL Duration `json:"ttl,omitzero"`
	// Heartbeat is how often the agent renews the lease, e.g. 30s.
	Heartbeat Duration `json:"heartbeat,omitzero"`
	// MaxTasksPerAgent caps the tasks one agent holds at once.
	MaxTasksPerAgent int `json:"maxTasksPerAgent,omitzero"`
}

// PoolRequirements is the minimum an agent must offer to join.
type PoolRequirements struct {
	// Harnesses: any of.
	Harnesses []string `json:"harnesses,omitzero"`
}

// PoolBackend runs ephemeral agents.
type PoolBackend struct {
	// Type is the backend, e.g. github-actions.
	Type string `json:"type"`
	// GitHubActions runs agents as a GitHub Actions workflow.
	GitHubActions *GitHubActionsBackend `json:"githubActions,omitzero"`
}

// GitHubActionsBackend runs agents as a workflow.
type GitHubActionsBackend struct {
	// ProviderRef names the Provider the workflow runs on.
	ProviderRef string `json:"providerRef"`
	// Repo is the owner/repo holding the workflow.
	Repo string `json:"repo"`
	// Workflow is the workflow file, e.g. agent.yml.
	Workflow string `json:"workflow"`
}

// Scaling bounds an ephemeral pool's size.
type Scaling struct {
	// Min is the fewest agents kept running.
	Min int `json:"min"`
	// Max is the most agents running at once.
	Max int `json:"max"`
}

// LLMAuth is the LLM credential ephemeral agents use.
type LLMAuth struct {
	// APIKeyRef names the secret holding the API key, outside the catalog.
	APIKeyRef *SecretRef `json:"apiKeyRef,omitzero"`
}
