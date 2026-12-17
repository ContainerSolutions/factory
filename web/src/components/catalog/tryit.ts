import type { Schemas } from '@/api/client';

/**
 * The editor's "Try it": what a draft changes in an evaluation, as a compact decision diff
 * (like `factory rules test --base-catalog`'s): each decision keyed by its RuleSet, rule and
 * its place among that rule's decisions, compared by action and rail verdict, then the state
 * keys whose value changes. Nothing here talks to the API.
 */

type Evaluation = Schemas['Evaluation'];
type Decision = Schemas['EvaluationDecision'];

export interface Change {
  kind: 'added' | 'removed' | 'changed' | 'reordered';
  /** `ruleSet/rule`, `state.<key>`, or what is reordered. */
  what: string;
  before?: string;
  after?: string;
}

/** An action in one line: `dispatch implement in poc`, `set plan="planning"`, `effect label.add`. */
export function actionSummary(a: Schemas['ActionIntent']): string {
  const { type, ...rest } = a as Record<string, unknown> & { type: string };
  switch (type) {
    case 'dispatch':
      return `dispatch ${String(rest.taskSpec)} in ${String(rest.queue)}`;
    case 'set':
      return `set ${String(rest.key)}=${JSON.stringify(rest.value)}`;
    default:
      return [type, ...Object.values(rest).filter((v) => typeof v === 'string')]
        .join(' ')
        .trim();
  }
}

function line(d: Decision): string {
  return `${actionSummary(d.action)} (${d.rail.verdict})`;
}

/** The decisions by key: `ruleSet/rule#n`, n counting that rule's decisions. */
function keyed(e: Evaluation): Map<string, Decision> {
  const out = new Map<string, Decision>();
  const seen = new Map<string, number>();
  for (const d of e.decisions) {
    const rule = `${d.ruleSet}/${d.rule}`;
    const n = seen.get(rule) ?? 0;
    seen.set(rule, n + 1);
    out.set(`${rule}#${n}`, d);
  }
  return out;
}

const rule = (key: string) => key.replace(/#\d+$/, '');

/**
 * How the rules that run in both are ordered differently: the decisions' rules, else the
 * candidate rules', each in evaluation order. A draft that only moves a rule (its priority
 * or phase) changes no decision but reorders them.
 */
function reorder(before: Evaluation, after: Evaluation): Change | undefined {
  const pairs: [string, string[], string[]][] = [
    ['decisions', rulesOf(before.decisions), rulesOf(after.decisions)],
    ['candidate rules', rulesOf(before.matches), rulesOf(after.matches)],
  ];
  for (const [what, x, y] of pairs) {
    const a = x.filter((r) => y.includes(r));
    const b = y.filter((r) => x.includes(r));
    if (a.join() !== b.join())
      return {
        kind: 'reordered',
        what,
        before: a.join(', '),
        after: b.join(', '),
      };
  }
  return undefined;
}

/** The rules, each once, in the order they first appear. */
const rulesOf = (ds: { ruleSet: string; rule: string }[]) => [
  ...new Set(ds.map((d) => `${d.ruleSet}/${d.rule}`)),
];

/** What changes from the loaded catalog's evaluation to the draft's. */
export function decisionDiff(before: Evaluation, after: Evaluation): Change[] {
  const a = keyed(before);
  const b = keyed(after);
  const out: Change[] = [];
  for (const [k, d] of a) {
    const e = b.get(k);
    if (!e) out.push({ kind: 'removed', what: rule(k), before: line(d) });
    else if (
      line(d) !== line(e) ||
      JSON.stringify(d.action) !== JSON.stringify(e.action)
    )
      out.push({
        kind: 'changed',
        what: rule(k),
        before: line(d),
        after: line(e),
      });
  }
  for (const [k, e] of b)
    if (!a.has(k)) out.push({ kind: 'added', what: rule(k), after: line(e) });
  const sa = before.stateAfter ?? {};
  const sb = after.stateAfter ?? {};
  for (const key of new Set([...Object.keys(sa), ...Object.keys(sb)])) {
    const x = JSON.stringify(sa[key]);
    const y = JSON.stringify(sb[key]);
    if (x === y) continue;
    out.push({
      kind: x === undefined ? 'added' : y === undefined ? 'removed' : 'changed',
      what: `state.${key}`,
      before: x,
      after: y,
    });
  }
  const r = reorder(before, after);
  if (r) out.push(r);
  return out;
}

/**
 * The indexes of after's decisions that are new or changed from before's, to highlight them:
 * with (before, after) what the draft adds or changes, with (after, before) what it removes or
 * changes in the loaded catalog's.
 */
export function changedIndexes(
  before: Evaluation,
  after: Evaluation,
): number[] {
  const a = keyed(before);
  return [...keyed(after)].flatMap(([k, e], i) => {
    const d = a.get(k);
    return !d ||
      line(d) !== line(e) ||
      JSON.stringify(d.action) !== JSON.stringify(e.action)
      ? [i]
      : [];
  });
}

/**
 * The offline command that replays the catalog's fixtures with a change; ../main/catalog is a
 * checkout of main next to the clone (FIXTURES_BASE).
 */
export const FIXTURES_COMMAND =
  'factory rules test --catalog catalog --base-catalog ../main/catalog';

/** How to get the base the command compares with. */
export const FIXTURES_BASE = 'git worktree add ../main main';
