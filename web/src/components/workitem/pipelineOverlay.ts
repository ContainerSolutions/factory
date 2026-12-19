import type { Schemas } from '@/api/client';
import {
  copyId,
  drawnEdges,
  edgeKey,
  nodeOf,
  RECENT,
  type GraphOverlay,
  type OverlayRun,
  type Pipeline,
  type TaskSpecState,
} from '@/components/catalog/pipeline';
import { asRecord } from './board';
import { IN_FLIGHT } from './graph';

type Detail = Schemas['WorkItemDetail'];
type Task = Schemas['Task'];
type Run = Schemas['Run'];

/** How many decisions a work item keeps (v1alpha1.MaxDecisions): older ones are dropped. */
export const MAX_DECISIONS = 200;
/** An item created this long before its oldest event has lost events to retention. */
const CREATED_SLACK_MS = 60_000;

/** One step of the point-in-time slider: an event of the item, in time order. */
export interface Step {
  /** The event's id. */
  id: string;
  /** Its type; `event` when the item no longer holds it (a decision or a task still names it). */
  type: string;
  /** When it happened. */
  time: string;
  /** When it was handled: the latest of its time, its decisions and the tasks it dispatched. */
  at: string;
  held: boolean;
}

/** The slider's steps, oldest first, and whether older history has aged out. */
export interface Steps {
  steps: Step[];
  truncated: boolean;
}

const ms = (t: string | undefined) => (t ? Date.parse(t) : NaN);
const later = (a: string, b: string | undefined) =>
  b && ms(b) > ms(a) ? b : a;

/**
 * The item's events as the slider's steps: the events it holds, plus those only a decision or a
 * task still names. When the decisions are at their cap, steps before the oldest decision are
 * left out (nothing can be drawn for them). `truncated` says history is missing: a step the item
 * no longer holds, a full decision list, or an item older than its oldest event.
 */
export function stepsOf(detail: Detail): Steps {
  const decisions = detail.workItem.status?.decisions ?? [];
  const byId = new Map<string, Step>();
  for (const e of detail.events)
    byId.set(e.id, {
      id: e.id,
      type: e.type,
      time: e.time,
      at: e.time,
      held: true,
    });
  const touch = (id: string, at: string) => {
    const s = byId.get(id);
    if (s) s.at = later(s.at, at);
    else byId.set(id, { id, type: 'event', time: at, at, held: false });
  };
  for (const d of decisions) if (d.event && d.at) touch(d.event, d.at);
  for (const t of detail.tasks) {
    const ev = t.metadata.provenance?.event;
    if (ev && t.metadata.createdAt) touch(ev, t.metadata.createdAt);
  }
  let steps = [...byId.values()].sort(
    (a, b) => ms(a.time) - ms(b.time) || a.id.localeCompare(b.id),
  );
  const capped = decisions.length >= MAX_DECISIONS;
  if (capped) {
    const oldest = Math.min(...decisions.map((d) => ms(d.at)));
    steps = steps.filter((s) => ms(s.at) >= oldest);
  }
  const created = ms(detail.workItem.metadata.createdAt);
  const first = steps.length ? ms(steps[0]!.time) : NaN;
  return {
    steps,
    truncated:
      capped ||
      steps.some((s) => !s.held) ||
      created < first - CREATED_SLACK_MS,
  };
}

/** The RuleSets drawn on a pipeline: its own and those its borrowed rules come from. */
function ruleSetsOf(p: Pipeline): Set<string> {
  return new Set([
    p.ruleSet,
    ...p.rules.flatMap((r) => (r.from ? [r.from] : [])),
  ]);
}

/** The TaskSpec a run event is about: its `facts.run.spec`, else its run's task's. */
function runSpecOf(detail: Detail, eventId: string): string | undefined {
  const e = detail.events.find((x) => x.id === eventId);
  if (!e) return undefined;
  const run = asRecord(asRecord(e.data.facts).run);
  if (typeof run.spec === 'string') return run.spec;
  const r = detail.runs.find((x) => x.metadata.name === (run.id ?? e.subject));
  return detail.tasks.find((t) => t.metadata.id === r?.spec.task)?.spec.taskSpec
    .name;
}

/**
 * How a run that ended ended: `failed` when the agent reported a failure (the run `completed`,
 * its Result `failed`, as RunController.Complete writes it); else its `end` (failed, abandoned
 * or lost when it timed out or its lease went; cancelled; completed).
 */
function endOf(r: Run): string {
  if (r.status?.result?.status === 'failed') return 'failed';
  return r.status?.end ?? 'completed';
}

/** A task's state at `cutoff` (now when undefined), from its phase or its runs then. */
function stateAt(
  task: Task,
  runs: Run[],
  cutoff?: string,
): Omit<TaskSpecState, 'runs' | 'task' | 'run'> {
  const phase = task.status?.phase ?? 'Pending';
  const outcomeOf = (r?: Run) => r?.status?.result?.outcome ?? undefined;
  const last = runs[0];
  if (cutoff === undefined) {
    if (IN_FLIGHT.has(phase))
      return { state: 'active', label: phase.toLowerCase() };
    if (phase === 'Succeeded')
      return {
        state: 'completed',
        label: 'completed',
        outcome: outcomeOf(last),
      };
    if (phase === 'Failed') return { state: 'failed', label: 'failed' };
    return { state: 'cancelled', label: 'cancelled' };
  }
  const c = ms(cutoff);
  const started = runs.filter((r) => ms(r.status?.startedAt) <= c);
  const run = started[0];
  // Never ran and over (cancelled or failed first): nothing says when, so its phase now.
  if (!run && !runs.length && !IN_FLIGHT.has(phase)) return stateAt(task, runs);
  if (!run) return { state: 'active', label: 'pending' };
  const ended = ms(run.status?.endedAt) <= c;
  if (!ended) return { state: 'active', label: 'running' };
  const end = endOf(run);
  const retried = runs.length > started.length;
  if (end === 'completed')
    return { state: 'completed', label: 'completed', outcome: outcomeOf(run) };
  if (end === 'cancelled') return { state: 'cancelled', label: 'cancelled' };
  // failed, abandoned or lost: a later attempt means it was waiting to run again.
  return retried
    ? { state: 'active', label: 'pending' }
    : { state: 'failed', label: end };
}

function overlayRun(r: Run, cutoff?: string): OverlayRun {
  const c = cutoff === undefined ? Infinity : ms(cutoff);
  const ended = ms(r.status?.endedAt) <= c;
  const start = r.status?.startedAt;
  return {
    name: r.metadata.name,
    attempt: r.spec.attempt,
    startedAt: start,
    status: ended ? endOf(r) : 'running',
    outcome: ended ? (r.status?.result?.outcome ?? undefined) : undefined,
    durationMs: ended && start ? ms(r.status!.endedAt) - ms(start) : undefined,
  };
}

/**
 * The item's history on pipeline `p` as it was right after the step handled at `cutoff` (now
 * when undefined): each rule, gate and arrow it went through graded by recency over the last
 * RECENT steps that touched the pipeline (a fired decision of its RuleSets, or a task they
 * dispatched), and each TaskSpec's latest task's state, with its runs.
 */
export function overlayOf(
  detail: Detail,
  p: Pipeline,
  cutoff?: string,
): GraphOverlay {
  const sets = ruleSetsOf(p);
  const until = cutoff === undefined ? Infinity : ms(cutoff);
  const fired = (detail.workItem.status?.decisions ?? []).filter(
    (d) => d.fired && d.event && sets.has(d.ruleSet ?? '') && ms(d.at) <= until,
  );
  const tasks = detail.tasks.filter(
    (t) =>
      sets.has(t.metadata.provenance?.ruleSet ?? '') &&
      ms(t.metadata.createdAt) <= until,
  );
  const touching = stepsOf(detail)
    .steps.filter((s) => ms(s.at) <= until)
    .filter(
      (s) =>
        fired.some((d) => d.event === s.id) ||
        tasks.some((t) => t.metadata.provenance?.event === s.id),
    );
  const rankOf = new Map(
    touching.map((s, i) => [s.id, Math.min(touching.length - 1 - i, RECENT)]),
  );
  const out: GraphOverlay = { nodes: {}, edges: {}, gates: {}, taskSpecs: {} };
  const heat = (m: Record<string, number>, k: string, rank: number) => {
    m[k] = Math.min(m[k] ?? rank, rank);
  };

  const rules = new Map(
    p.rules.map((r) => [`${r.from ?? p.ruleSet}/${r.name}`, r]),
  );
  const gates = new Set((p.gates ?? []).map((g) => g.name));
  const edges = drawnEdges(p);
  const copied = new Set(
    p.edges.filter((e) => e.kind === 'outcome' && e.anyRun).map((e) => e.to),
  );
  const eventType = (id: string) =>
    detail.events.find((e) => e.id === id)?.type ?? '';
  for (const d of fired) {
    const r = rules.get(`${d.ruleSet}/${d.rule}`);
    const rank = rankOf.get(d.event!);
    if (!r || rank === undefined) continue;
    if (gates.has(r.name)) {
      heat(out.gates, r.name, rank);
      continue;
    }
    const type = eventType(d.event!);
    const spec = type.startsWith('factory.run.')
      ? runSpecOf(detail, d.event!)
      : undefined;
    const ruleId = `rule:${r.name}`;
    const node =
      copied.has(ruleId) && spec ? copyId(ruleId, `taskspec:${spec}`) : ruleId;
    heat(out.nodes, node, rank);
    for (const e of edges) {
      if (e.to !== node || e.kind === 'dispatch') continue;
      const events = e.events ?? [];
      const on = events.includes(type) || events.includes('*');
      if (!on) continue;
      if (e.kind === 'outcome' && e.from !== `taskspec:${spec}`) continue;
      heat(out.edges, edgeKey(e), rank);
      if (e.from.startsWith('provider:')) heat(out.nodes, e.from, rank);
    }
  }
  for (const t of tasks) {
    const prov = t.metadata.provenance!;
    const rank = rankOf.get(prov.event ?? '');
    const r = rules.get(`${prov.ruleSet}/${prov.rule}`);
    if (rank === undefined || !r) continue;
    const to = `taskspec:${t.spec.taskSpec.name}`;
    for (const e of edges)
      if (
        e.kind === 'dispatch' &&
        e.to === to &&
        nodeOf(e.from) === `rule:${r.name}`
      )
        heat(out.edges, edgeKey(e), rank);
  }

  for (const ts of p.taskSpecs) {
    const mine = tasks
      .filter((t) => t.spec.taskSpec.name === ts.name)
      .sort(
        (a, b) =>
          ms(b.metadata.createdAt) - ms(a.metadata.createdAt) ||
          b.metadata.id.localeCompare(a.metadata.id),
      );
    const latest = mine[0];
    if (!latest) continue;
    const runsOf = (t: Task) =>
      detail.runs
        .filter((r) => r.spec.task === t.metadata.id)
        .sort((a, b) => b.spec.attempt - a.spec.attempt);
    const c = cutoff === undefined ? Infinity : ms(cutoff);
    const runs = mine
      .flatMap(runsOf)
      .filter((r) => ms(r.status?.startedAt ?? r.metadata.createdAt) <= c)
      .sort((a, b) => ms(b.status?.startedAt) - ms(a.status?.startedAt))
      .map((r) => overlayRun(r, cutoff));
    const latestRun = runsOf(latest).find(
      (r) => ms(r.status?.startedAt ?? r.metadata.createdAt) <= c,
    );
    const state = stateAt(latest, runsOf(latest), cutoff);
    // In flight with its latest run over: a retry waiting for its next attempt. The box says
    // pending, so a click opens the task (no run yet), not the attempt that failed.
    const waiting =
      state.state === 'active' && ms(latestRun?.status?.endedAt) <= c;
    out.taskSpecs[ts.name] = {
      ...state,
      task: latest.metadata.id,
      run: waiting ? undefined : latestRun?.metadata.name,
      runs,
    };
  }
  return out;
}

/** A RuleSet that acted on the item: when it last did, and whether a task of it is in flight. */
export interface Acted {
  ruleSet: string;
  /**
   * The latest fired decision or dispatched task its pipeline draws: of its own RuleSet or of one
   * whose rules it borrows (ccf-base's escalation counts for ccf-issue-impl too).
   */
  last: string;
  /** A task of those RuleSets is in flight. */
  inFlight: boolean;
  /** Its pipeline; none when the catalog no longer has the RuleSet. */
  pipeline?: Pipeline;
}

/**
 * The RuleSets that acted on the item (a fired decision, or a task whose provenance names it),
 * latest first, each credited with what its pipeline draws; at the same time, one with a task in
 * flight first, then one that borrows the other's rules (it draws them both).
 */
export function actedOn(
  detail: Detail,
  pipelines: readonly Pipeline[],
): Acted[] {
  const decisions = (detail.workItem.status?.decisions ?? []).filter(
    (d) => d.fired,
  );
  const names = new Set([
    ...decisions.map((d) => d.ruleSet),
    ...detail.tasks.map((t) => t.metadata.provenance?.ruleSet),
  ]);
  const acted: Acted[] = [];
  for (const ruleSet of names) {
    if (!ruleSet) continue;
    const pipeline = pipelines.find((p) => p.ruleSet === ruleSet);
    const sets = pipeline ? ruleSetsOf(pipeline) : new Set([ruleSet]);
    const tasks = detail.tasks.filter((t) =>
      sets.has(t.metadata.provenance?.ruleSet ?? ''),
    );
    const times = [
      ...decisions.filter((d) => sets.has(d.ruleSet ?? '')).map((d) => d.at),
      ...tasks.map((t) => t.metadata.createdAt),
    ].filter((t): t is string => !!t);
    if (!times.length) continue;
    acted.push({
      ruleSet,
      last: times.reduce(later),
      inFlight: tasks.some((t) => IN_FLIGHT.has(t.status?.phase ?? 'Pending')),
      pipeline,
    });
  }
  const borrows = (a: Acted, b: Acted) =>
    !!a.pipeline?.rules.some((r) => r.from === b.ruleSet);
  return acted.sort(
    (a, b) =>
      ms(b.last) - ms(a.last) ||
      Number(b.inFlight) - Number(a.inFlight) ||
      Number(borrows(b, a)) - Number(borrows(a, b)) ||
      a.ruleSet.localeCompare(b.ruleSet),
  );
}

/** The pipeline to show first: the latest one with a task in flight, else the latest. */
export function defaultPipeline(acted: readonly Acted[]): string | undefined {
  const drawn = acted.filter((a) => a.pipeline);
  return (drawn.find((a) => a.inFlight) ?? drawn[0])?.ruleSet;
}

/** A rule of the pipeline's RuleSets that fired on the item but the catalog no longer has. */
export interface MissingRule {
  ruleSet: string;
  rule: string;
  /** When it last fired (or dispatched). */
  last: string;
}

/** The fired rules (and the rules of dispatched tasks) the pipeline no longer draws, latest first. */
export function missingRules(
  detail: Detail,
  p: Pipeline,
  cutoff?: string,
): MissingRule[] {
  const sets = ruleSetsOf(p);
  const known = new Set(p.rules.map((r) => `${r.from ?? p.ruleSet}/${r.name}`));
  const until = cutoff === undefined ? Infinity : ms(cutoff);
  const seen = new Map<string, MissingRule>();
  const note = (ruleSet?: string, rule?: string, at?: string) => {
    if (!ruleSet || !rule || !at || !sets.has(ruleSet) || ms(at) > until)
      return;
    const k = `${ruleSet}/${rule}`;
    if (known.has(k)) return;
    const m = seen.get(k) ?? { ruleSet, rule, last: at };
    m.last = later(m.last, at);
    seen.set(k, m);
  };
  for (const d of detail.workItem.status?.decisions ?? [])
    if (d.fired) note(d.ruleSet, d.rule, d.at);
  for (const t of detail.tasks)
    note(
      t.metadata.provenance?.ruleSet,
      t.metadata.provenance?.rule,
      t.metadata.createdAt,
    );
  return [...seen.values()].sort((a, b) => ms(b.last) - ms(a.last));
}
