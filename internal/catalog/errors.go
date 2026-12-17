package catalog

import (
	"cmp"
	"fmt"
	"slices"
)

// Severity says whether a diagnostic fails the catalog.
type Severity string

// Severities. Warnings never fail a load unless Options.Strict is set.
const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Codes are stable: tools, fixtures and the UI match on them. The LLD's table
// (design/workstreams/dispatcher-core/LLD/catalog.md §Validation phases) gives the ranges;
// codeDocs gives each code's phase, severities, meaning and fix (Codes, the reference).
const (
	CodeDuplicate        = "CAT001"
	CodeNotAnObject      = "CAT002"
	CodeSyntax           = "CAT003"
	CodeInvalidAsset     = "CAT004"
	CodeSchema           = "CAT100"
	CodeUnknownTaskSpec  = "CAT200"
	CodeUnknownQueue     = "CAT201"
	CodeUnknownTemplate  = "CAT202"
	CodeUnknownGroup     = "CAT203"
	CodeUnknownPool      = "CAT204"
	CodeUnknownRule      = "CAT205"
	CodeUnknownProvider  = "CAT206"
	CodeMissingPrompt    = "CAT207"
	CodeMissingSchema    = "CAT208"
	CodeMissingFile      = "CAT209"
	CodeUnknownEnv       = "CAT210"
	CodeNoProviders      = "CAT300"
	CodeNoRules          = "CAT301"
	CodeProviderMismatch = "CAT302"
	CodeBadSelector      = "CAT303"
	CodeNotEmittable     = "CAT400"
	CodeFactoryReserved  = "CAT401"
	CodeSchedule         = "CAT402"
	CodeWildcard         = "CAT403"
	CodeUnknownOverride  = "CAT500"
	CodeUnusedDefault    = "CAT501"
	CodePlaceholder      = "CAT502"
	CodeWhere            = "CAT600"
	CodeExpr             = "CAT601"
	CodeField            = "CAT602"
	CodeCost             = "CAT603"
	CodeNowInWhere       = "CAT604"
	CodeRunSpec          = "CAT605"
	CodeRunOutcome       = "CAT606"
	CodeInputMissing     = "CAT700"
	CodeInputUnknown     = "CAT701"
	CodeInputValue       = "CAT702"
	CodeRequires         = "CAT703"
	CodePattern          = "CAT800"
	CodeNotSubsumed      = "CAT801"
	CodeEffort           = "CAT802"
	CodeCapability       = "CAT803"
	CodeDuplicateHarness = "CAT804"
	CodeNoHarness        = "CAT805"
	CodeUnknownOp        = "CAT900"
	CodeEffectAction     = "CAT901"
	CodeReviewOp         = "CAT902"
	CodeGitOp            = "CAT903"
	CodeUnsupportedOp    = "CAT904"
	CodeStateKey         = "CAT1000"
	CodeStateRead        = "CAT1001"
	CodeStateValue       = "CAT1002"
	CodeStateValuesKey   = "CAT1003"
	CodeWorkspaceRW      = "CAT1100"
	CodeWorkspaceExpr    = "CAT1101"
	CodeOverlap          = "CAT1200"
	CodeUngated          = "CAT1201"
	CodeOrderTie         = "CAT1202"
)

// CodeDoc describes one code for the catalog reference: the validation phase that reports it,
// whether it is an error, a warning or either (by case), what it means and how to fix it.
type CodeDoc struct {
	Code       string     `json:"code"`
	Severities []Severity `json:"severities"`
	Phase      string     `json:"phase"`
	Summary    string     `json:"summary"`
	Fix        string     `json:"fix"`
}

var (
	errorOnly   = []Severity{SeverityError}
	warningOnly = []Severity{SeverityWarning}
	either      = []Severity{SeverityError, SeverityWarning}
)

// codeDocs are the codes in order; TestCodeDocs fails when a code lacks one.
var codeDocs = []CodeDoc{
	{CodeDuplicate, errorOnly, "loading", "Two objects have the same kind and name.",
		"Rename one of them, or delete the copy."},
	{CodeNotAnObject, errorOnly, "loading", "A YAML document has no kind, or a kind that isn't a catalog kind.",
		"Give it a catalog kind (Rule, RuleSet, TaskSpec, …), or move a non-object file under prompts/, schemas/ or testdata/."},
	{CodeSyntax, errorOnly, "loading", "A file can't be read, or isn't valid YAML.",
		"Fix the YAML at the line given."},
	{CodeInvalidAsset, errorOnly, "loading", "A prompt or Template body isn't a valid text/template, or a JSON Schema under schemas/ doesn't compile.",
		"Fix the template or schema syntax at the place given."},
	{CodeSchema, errorOnly, "schema", "The document doesn't match its kind's schema: an unknown field, a wrong type or a missing required field.",
		"Check the field against the reference for its kind; the message names the path."},
	{CodeUnknownTaskSpec, errorOnly, "references", "A dispatch or cancel names a TaskSpec that doesn't exist.",
		"Name an existing TaskSpec, or add it to the catalog."},
	{CodeUnknownQueue, errorOnly, "references", "A dispatch names a Queue that doesn't exist.",
		"Name an existing Queue, or add it."},
	{CodeUnknownTemplate, errorOnly, "references", "A notify names a Template that doesn't exist.",
		"Name an existing Template, or add it."},
	{CodeUnknownGroup, errorOnly, "references", "A notify destination, trust rule or pool admission names a Group that doesn't exist.",
		"Name an existing Group, or add it."},
	{CodeUnknownPool, errorOnly, "references", "A Queue names a Pool that doesn't exist.",
		"Name an existing Pool, or add it."},
	{CodeUnknownRule, errorOnly, "references", "A RuleSet's refs, exclude or overrides (or a Rule's spec.ruleSet) name a Rule (or RuleSet) that doesn't exist.",
		"Fix the name, or add the rule."},
	{CodeUnknownProvider, errorOnly, "references", "A Group member, destination, target or pool backend names a Provider that doesn't exist.",
		"Name an existing Provider, or add it."},
	{CodeMissingPrompt, errorOnly, "references", "A TaskSpec's instructions.template isn't a file under prompts/.",
		"Fix the path, or add the prompt file."},
	{CodeMissingSchema, errorOnly, "references", "A TaskSpec's output.schema isn't a file under schemas/.",
		"Fix the path, or add the schema file."},
	{CodeMissingFile, errorOnly, "references", "Another referenced file (a Template's Block Kit file) doesn't exist.",
		"Fix the path, or add the file."},
	{CodeUnknownEnv, errorOnly, "references", "A TaskSpec's workspace.environmentRef names an Environment that doesn't exist.",
		"Name an existing Environment, or add it."},
	{CodeNoProviders, errorOnly, "selection", "A RuleSet's providerSelector matches no Provider.",
		"Fix the selector's labels, or label a Provider to match."},
	{CodeNoRules, errorOnly, "selection", "A RuleSet's rules.selector matches no Rule.",
		"Fix the selector, or label rules to match (usually pack: <name>)."},
	{CodeProviderMismatch, errorOnly, "selection", "A selected rule's providerSelector matches none of the RuleSet's providers.",
		"Exclude the rule from the RuleSet, or widen its providerSelector."},
	{CodeBadSelector, errorOnly, "selection", "A label selector or a scope glob is invalid.",
		"Fix the selector or glob syntax."},
	{CodeNotEmittable, errorOnly, "event vocabulary", "An on type isn't emitted by any of the rule's providers.",
		"Use an event type the providers emit (see the reference's spec.on), or bind a provider that emits it."},
	{CodeFactoryReserved, errorOnly, "event vocabulary", "A catalog Provider is named or typed factory, which is reserved for factory.* events.",
		"Rename the Provider and use type github or slack."},
	{CodeSchedule, errorOnly, "event vocabulary", "A schedule without on: [factory.schedule.tick] (or the reverse), or a malformed cron.",
		"Set both schedule and on: [factory.schedule.tick], with a valid cron expression."},
	{CodeWildcard, errorOnly, "event vocabulary", "\"*\" in on next to other types, or except without on: [\"*\"].",
		"Use on: [\"*\"] alone, and except only with it."},
	{CodeUnknownOverride, errorOnly, "params", "An override key isn't a declared param of the rule.",
		"Declare the param in the rule's params, or fix the key."},
	{CodeUnusedDefault, warningOnly, "params", "A RuleSet default no selected rule declares.",
		"Remove the default, or select a rule that declares it."},
	{CodePlaceholder, errorOnly, "params", "A {{ }} placeholder isn't {{ params.<declared> }}, or a substituted value has the wrong type.",
		"Declare the param, fix its name, or give it a value of the right type."},
	{CodeWhere, errorOnly, "CEL", "A where doesn't compile to a bool.",
		"Fix the expression; the message says where it fails."},
	{CodeExpr, errorOnly, "CEL", "A \"=\" value or a var doesn't compile (or a var uses another var).",
		"Fix the expression; vars can't use vars."},
	{CodeField, errorOnly, "CEL", "An expression selects a field the environment doesn't document, e.g. event.release.tagg.",
		"Use a field from the reference's CEL variables; open maps (item.state, params, …) take any key."},
	{CodeCost, errorOnly, "CEL", "An expression's estimated cost is over the evaluation limit.",
		"Simplify it: fewer nested comprehensions, or narrow the lists first."},
	{CodeNowInWhere, warningOnly, "CEL", "now in a where without a schedule.",
		"Use now only in a scheduled rule (on: [factory.schedule.tick])."},
	{CodeRunSpec, errorOnly, "CEL", "A where compares run.spec with a name that isn't a TaskSpec.",
		"Compare with an existing TaskSpec's name."},
	{CodeRunOutcome, either, "CEL", "A where compares run.outcome with a value the TaskSpecs it reads can't end in (a warning when the where fixes no TaskSpec and one declares no outcomes).",
		"Use one of the TaskSpec's output.outcomes, or add the value to them."},
	{CodeInputMissing, errorOnly, "dispatch", "A required TaskSpec input isn't provided by a dispatch.",
		"Add the input to dispatch.inputs, or give it a default in the TaskSpec."},
	{CodeInputUnknown, errorOnly, "dispatch", "A dispatch gives an input the TaskSpec doesn't declare.",
		"Remove it, or declare it in the TaskSpec's inputs."},
	{CodeInputValue, errorOnly, "dispatch", "A literal input (or input default) has the wrong type or is outside its enum.",
		"Give a value of the declared type and enum."},
	{CodeRequires, errorOnly, "dispatch", "A dispatch.requires label is invalid.",
		"Use key=value agent labels."},
	{CodePattern, errorOnly, "harness", "A harness pattern doesn't compile.",
		"Fix the pattern: *, a glob, re:<regex> or an exact string."},
	{CodeNotSubsumed, errorOnly, "harness", "A harness request can never fit its TaskSpec's constraints (harness, known models or efforts).",
		"Ask for a harness, model and effort inside the TaskSpec's harness.allowed."},
	{CodeEffort, errorOnly, "harness", "An effort outside the normalised set (minimal, low, medium, high, max), or one the harness can't map.",
		"Use a normalised effort the harness maps."},
	{CodeCapability, errorOnly, "harness", "A harness without capabilities, or missing a feature the TaskSpec needs.",
		"Allow a harness that has the feature, or drop the need for it."},
	{CodeDuplicateHarness, errorOnly, "harness", "The same harness twice in a TaskSpec's harness.allowed.",
		"Merge the two entries: only the first is used."},
	{CodeNoHarness, errorOnly, "harness", "A TaskSpec with neither harness.allowed nor harness.default.",
		"Set harness.allowed, harness.default, or both."},
	{CodeUnknownOp, errorOnly, "effects", "An unknown op in a TaskSpec's effects.allow.",
		"Use an effect op the factory knows (see the reference's effects.allow)."},
	{CodeEffectAction, errorOnly, "effects", "An effect action with an unknown op or invalid op fields.",
		"Fix the op, or give it the fields it needs (label.add needs labels)."},
	{CodeReviewOp, errorOnly, "effects", "review.* ops in a TaskSpec whose identity isn't reviewer.",
		"Set identity: reviewer, or drop the review ops."},
	{CodeGitOp, errorOnly, "effects", "push-branch or stack.* ops in a TaskSpec without a writable workspace.",
		"Mount a rw repo (or a writable checkout), or drop the git ops."},
	{CodeUnsupportedOp, warningOnly, "effects", "requestApproval is accepted but not supported yet.",
		"Remove the action: until approvals are supported, the rule's evaluation reports it as unsupported and does nothing."},
	{CodeStateKey, errorOnly, "state", "A set key outside the RuleSet's stateKeys.",
		"Add the key to the RuleSet's stateKeys, or fix its name."},
	{CodeStateRead, warningOnly, "state", "A where reads an item.state key outside the RuleSet's stateKeys.",
		"Add the key to stateKeys, or fix its name."},
	{CodeStateValue, either, "state", "A set literal, or a where comparing item.state.<key> with a literal, is outside the key's stateValues (a warning for a set of =run.outcome whose TaskSpec can end in an undeclared value).",
		"Use one of the key's stateValues, or add the value to them."},
	{CodeStateValuesKey, errorOnly, "state", "A stateValues key outside the RuleSet's stateKeys.",
		"Add the key to stateKeys, or remove it from stateValues."},
	{CodeWorkspaceRW, errorOnly, "workspace", "More than one rw repo in a TaskSpec's workspace.",
		"Keep one repo rw and mount the others ro."},
	{CodeWorkspaceExpr, errorOnly, "workspace", "A TaskSpec \"=\" field uses something other than inputs and task, or an undeclared input.",
		"Use only inputs.<declared> and task in TaskSpec expressions."},
	{CodeOverlap, warningOnly, "overlap", "Two RuleSets select the same rule for overlapping scope and providers, so it can fire twice.",
		"Narrow one RuleSet's scope, or exclude the rule from one of them."},
	{CodeUngated, errorOnly, "overlap", "A repo in a RuleSet's scope that no RuleSet selecting a gate covers, so its work items get no gate.",
		"Add the repo to the scope of a RuleSet that selects a gate (usually the base pack's), or select a gate."},
	{CodeOrderTie, warningOnly, "overlap", "Two RuleSets with overlapping scope and providers and the same order have rules at the same priority on an event: their names decide which runs first.",
		"Set spec.order on one of them to make the order explicit."},
}

// Codes returns every code's description, in code order.
func Codes() []CodeDoc { return slices.Clone(codeDocs) }

// ObjectKey identifies a catalog object. Inline rules are named "<ruleset>/<rule>".
type ObjectKey struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

func (k ObjectKey) String() string { return k.Kind + "/" + k.Name }

// SourcePos is where an object's document starts.
type SourcePos struct {
	File string `json:"file"`
	Line int    `json:"line"`
}

// Error is one validation diagnostic. File is relative to the catalog root; Line is 1-based
// (0 when unknown). Message starts with the field path when there is one.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	File    string `json:"file"`
	Line    int    `json:"line"`
	// Field is the field path within the document (spec.actions[0].set.review), when the
	// diagnostic is about one; Message starts with it.
	Field    string    `json:"field,omitzero"`
	Object   ObjectKey `json:"object,omitzero"`
	Severity Severity  `json:"severity"`
}

// Error formats the diagnostic as `file:line: CODE message`, warnings as
// `file:line: CODE warning: message`.
func (e Error) Error() string {
	pos := e.File
	if e.Line > 0 {
		pos = fmt.Sprintf("%s:%d", e.File, e.Line)
	}
	if e.Severity == SeverityWarning {
		return fmt.Sprintf("%s: %s warning: %s", pos, e.Code, e.Message)
	}
	return fmt.Sprintf("%s: %s %s", pos, e.Code, e.Message)
}

// HasErrors reports whether any diagnostic is an error (warnings don't count).
func HasErrors(errs []Error) bool {
	return slices.ContainsFunc(errs, func(e Error) bool { return e.Severity == SeverityError })
}

// sortErrors orders diagnostics by file, line, code and message, and drops exact duplicates
// (the same rule checked through several RuleSets reports its own problems once).
func sortErrors(errs []Error) []Error {
	slices.SortFunc(errs, func(a, b Error) int {
		return cmp.Or(
			cmp.Compare(a.File, b.File),
			cmp.Compare(a.Line, b.Line),
			cmp.Compare(a.Code, b.Code),
			cmp.Compare(a.Message, b.Message),
			cmp.Compare(a.Severity, b.Severity),
		)
	})
	return slices.CompactFunc(errs, func(a, b Error) bool {
		return a.File == b.File && a.Line == b.Line && a.Code == b.Code && a.Message == b.Message && a.Severity == b.Severity
	})
}
