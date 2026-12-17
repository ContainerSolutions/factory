package v1alpha1

import (
	"time"

	"github.com/invopop/jsonschema"
)

// ResultStatus is how a run ended.
type ResultStatus string

// Result statuses.
const (
	ResultDone       ResultStatus = "done"
	ResultFailed     ResultStatus = "failed"
	ResultNeedsInput ResultStatus = "needs_input"
	ResultNoop       ResultStatus = "noop"
)

// Result is what an agent reports when a run completes. Spec-specific fields go under Data
// and are validated by the TaskSpec's output schema.
type Result struct {
	Task      string         `json:"task"`
	Status    ResultStatus   `json:"status" jsonschema:"enum=done,enum=failed,enum=needs_input,enum=noop"`
	Outcome   string         `json:"outcome,omitzero"`
	Summary   string         `json:"summary,omitzero"`
	Verdict   map[string]any `json:"verdict,omitzero"`
	Artifacts []Artifact     `json:"artifacts,omitzero"`
	Suggest   []Suggestion   `json:"suggest,omitzero"`
	// Question is set when Status is needs_input; null otherwise.
	Question *string        `json:"question" jsonschema:"nullable"`
	Harness  *ResultHarness `json:"harness,omitzero"`
	Data     map[string]any `json:"data,omitzero"`
}

// Artifact is something the run produced.
type Artifact struct {
	Kind string `json:"kind"`
	URL  string `json:"url,omitzero"`
	Ref  string `json:"ref,omitzero"`
}

// Suggestion is a follow-up the agent proposes; rules decide.
type Suggestion struct {
	TaskSpec string         `json:"taskSpec"`
	Reason   string         `json:"reason,omitzero"`
	Inputs   map[string]any `json:"inputs,omitzero"`
}

// ResultHarness is the harness that ran, its effective config and usage.
type ResultHarness struct {
	Name    string `json:"name"`
	Version string `json:"version,omitzero"`
	// Auth is subscription, apiKey, accessToken, cloud or selfHosted.
	Auth            string          `json:"auth,omitzero"`
	EffectiveConfig EffectiveConfig `json:"effectiveConfig"`
	Usage           Usage           `json:"usage"`
	// PlanUsage is the plan's utilisation the harness reported during the run, per window,
	// when it reports one: the dispatcher sums last − first of seven_day into the agent's
	// weekly plan share.
	PlanUsage []PlanUsage `json:"planUsage,omitzero"`
}

// PlanWindow is a plan's rate-limit window.
type PlanWindow string

// Plan windows: the plan's five-hour and seven-day usage windows.
const (
	PlanFiveHour PlanWindow = "five_hour"
	PlanSevenDay PlanWindow = "seven_day"
)

// PlanWindows lists the plan windows.
func PlanWindows() []PlanWindow { return []PlanWindow{PlanFiveHour, PlanSevenDay} }

// JSONSchema makes PlanWindow an enum of PlanWindows.
func (PlanWindow) JSONSchema() *jsonschema.Schema { return enumSchema(PlanWindows()) }

// PlanUsage is one window's utilisation (0–1) at the run's first and last readings.
type PlanUsage struct {
	Window   PlanWindow `json:"window"`
	First    float64    `json:"first"`
	Last     float64    `json:"last"`
	ResetsAt time.Time  `json:"resetsAt"`
}

// EffectiveConfig is the exact config the harness ran with.
type EffectiveConfig struct {
	Model           string `json:"model"`
	ReasoningEffort string `json:"reasoningEffort,omitzero"`
}

// Usage is what a run consumed. CostUSD is null unless the run is billed by an API key
// (subscription and selfHosted runs carry none). EstimatedCostUSD is what a subscription run
// would have cost, when the harness reports it; omitted otherwise.
type Usage struct {
	InputTokens      int64    `json:"inputTokens"`
	OutputTokens     int64    `json:"outputTokens"`
	Turns            int      `json:"turns,omitzero"`
	WallClock        Duration `json:"wallClock,omitzero"`
	CostUSD          *float64 `json:"costUSD" jsonschema:"nullable"`
	EstimatedCostUSD *float64 `json:"estimatedCostUSD,omitzero"`
}

// ---- Capability descriptors ----------------------------------------------------------------

// AdapterCapabilities is published by each harness adapter (static per adapter version).
// `factory validate --capabilities` checks catalog patterns against it.
type AdapterCapabilities struct {
	Harness string `json:"harness"`
	// EffortMapping maps a normalised effort to the harness's native value.
	EffortMapping map[string]string `json:"effortMapping,omitzero"`
	// Features: "structured-output", "mcp", "plugins", "skills-dir".
	Features []string `json:"features,omitzero"`
}

// HarnessOffer is what one agent can actually run with one harness (from the agent's Probe
// and local config): concrete values, not patterns.
type HarnessOffer struct {
	Name    string `json:"name"`
	Version string `json:"version,omitzero"`
	// Auth is subscription, apiKey, accessToken, cloud or selfHosted.
	Auth   string   `json:"auth,omitzero"`
	Models []string `json:"models,omitzero"`
	// DefaultModel is the model the harness uses when none is asked for; resolution prefers
	// it over the highest version (patterns LLD). Empty when the probe can't tell.
	DefaultModel    string   `json:"defaultModel,omitzero"`
	ReasoningEffort []string `json:"reasoningEffort,omitzero"`
	// Quota is the owner's cap on this harness; the scheduler skips the harness once one is
	// reached. Nil: no cap.
	Quota *HarnessQuota `json:"quota,omitzero"`
}

// HarnessQuota caps one harness of one agent. Days are UTC days; an unset key is no cap. A
// cap is checked before a run starts, so a run in flight can pass it.
type HarnessQuota struct {
	MaxRunsPerDay   int   `json:"maxRunsPerDay,omitzero"`
	MaxTokensPerDay int64 `json:"maxTokensPerDay,omitzero"`
	// MaxUSDPerDay counts costUSD, else estimatedCostUSD.
	MaxUSDPerDay float64 `json:"maxUSDPerDay,omitzero"`
	// MaxWeeklyPlanShare is the factory's share (0–1) of the plan's seven-day window.
	MaxWeeklyPlanShare float64 `json:"maxWeeklyPlanShare,omitzero"`
	// MaxConcurrent caps the tasks of this harness leased, running or cancelling on this
	// agent at once. 0 is no cap.
	MaxConcurrent int `json:"maxConcurrent,omitzero"`
}
