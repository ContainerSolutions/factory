import { describe, expect, it } from 'vitest';
import type { Schemas } from '@/api/client';
import { RECENT, type Pipeline } from '@/components/catalog/pipeline';
import baseJSON from '@/components/catalog/testdata/ccf-base.pipeline.json';
import bumpsJSON from '@/components/catalog/testdata/ccf-bumps.pipeline.json';
import issueImplJSON from '@/components/catalog/testdata/ccf-issue-impl.pipeline.json';
import {
  actedOn,
  defaultPipeline,
  MAX_DECISIONS,
  missingRules,
  overlayOf,
  stepsOf,
} from './pipelineOverlay';
import bumpsItemJSON from './testdata/bumps-redispatched.detail.json';
import issueItemJSON from './testdata/issue-impl-review.detail.json';

type Detail = Schemas['WorkItemDetail'];

const base = baseJSON as Pipeline;
const bumps = bumpsJSON as Pipeline;
const issueImpl = issueImplJSON as Pipeline;
const pipelines = [base, bumps, issueImpl];
/** ccf-bumps: a bot PR whose bump-fix failed, was redispatched and is running again. */
const bumpsItem = bumpsItemJSON as unknown as Detail;
/** ccf-issue-impl: an issue through plan-issue → implement, its review running. */
const issueItem = issueItemJSON as unknown as Detail;

const clone = (d: Detail): Detail => structuredClone(d);
/** The `at` of the step for event `id`: the overlay right after it. */
const after = (d: Detail, id: string) =>
  stepsOf(d).steps.find((s) => s.id === id)!.at;

describe('stepsOf', () => {
  it('lists the events in time order, each handled when its last decision or task was', () => {
    const { steps, truncated } = stepsOf(bumpsItem);
    expect(steps.map((s) => [s.type, s.at])).toEqual([
      ['pr.opened', '2026-12-18T08:00:01Z'],
      ['pr.checks.completed', '2026-12-18T08:12:01Z'],
      ['factory.run.failed', '2026-12-18T08:31:01Z'],
      ['pr.labeled', '2026-12-18T08:31:05Z'],
      ['factory.command.redispatch', '2026-12-18T09:40:01Z'],
    ]);
    expect(truncated).toBe(false);
  });

  it.each([
    [
      'an event only a decision still names',
      (d: Detail) => (d.events = d.events.slice(1)),
      'event',
      5,
    ],
    [
      'an item created well before its oldest event',
      (d: Detail) => (d.workItem.metadata.createdAt = '2026-12-17T08:00:00Z'),
      'pr.opened',
      5,
    ],
    [
      'decisions at their cap: steps before the oldest one are left out',
      (d: Detail) => {
        const ds = d.workItem.status!.decisions!;
        const last = ds.at(-1)!;
        d.workItem.status!.decisions = [
          ...ds.slice(2),
          ...Array.from({ length: MAX_DECISIONS }, () => last),
        ];
      },
      'pr.checks.completed',
      4,
    ],
  ])('says history aged out: %s', (_, edit, firstType, count) => {
    const d = clone(bumpsItem);
    edit(d);
    const { steps, truncated } = stepsOf(d);
    expect(truncated).toBe(true);
    expect(steps[0]!.type).toBe(firstType);
    expect(steps).toHaveLength(count);
  });
});

describe('overlayOf', () => {
  it.each([
    {
      name: 'ccf-bumps now: the redispatched dispatch is the latest, the failed run two back',
      detail: bumpsItem,
      pipeline: bumps,
      cutoff: undefined,
      nodes: {
        'provider:github': 1,
        'rule:record-bot-pr': 1,
        'rule:record-bump': 2,
        'rule:unhold-automerge-after-failed-run': 2,
        'rule:escalate-needs-human@taskspec:bump-fix': 2,
        'rule:fix-failing-bump': 3,
      },
      edges: {
        'provider:github -> rule:record-bot-pr': 1,
        'provider:github -> rule:fix-failing-bump': 3,
        'rule:fix-failing-bump -> taskspec:bump-fix': 0,
        'taskspec:bump-fix -> rule:record-bump': 2,
        'taskspec:bump-fix -> rule:unhold-automerge-after-failed-run': 2,
        'taskspec:bump-fix -> rule:escalate-needs-human@taskspec:bump-fix': 2,
      },
      specs: { 'bump-fix': ['active', 'running'] },
    },
    {
      name: 'ccf-bumps right after the run failed: bump-fix failed, nothing redispatched yet',
      detail: bumpsItem,
      pipeline: bumps,
      cutoff: after(bumpsItem, 'factory/run-failed-bump-fix-412-1'),
      nodes: {
        'provider:github': 1,
        'rule:record-bot-pr': 2,
        'rule:fix-failing-bump': 1,
        'rule:record-bump': 0,
        'rule:unhold-automerge-after-failed-run': 0,
        'rule:escalate-needs-human@taskspec:bump-fix': 0,
      },
      edges: {
        'provider:github -> rule:record-bot-pr': 2,
        'provider:github -> rule:fix-failing-bump': 1,
        'rule:fix-failing-bump -> taskspec:bump-fix': 1,
        'taskspec:bump-fix -> rule:record-bump': 0,
        'taskspec:bump-fix -> rule:unhold-automerge-after-failed-run': 0,
        'taskspec:bump-fix -> rule:escalate-needs-human@taskspec:bump-fix': 0,
      },
      specs: { 'bump-fix': ['failed', 'failed'] },
    },
    {
      name: 'ccf-bumps right after the failing checks: bump-fix dispatched, not started',
      detail: bumpsItem,
      pipeline: bumps,
      cutoff: after(bumpsItem, 'github-public/gh-agent-412-checks-1'),
      nodes: {
        'provider:github': 0,
        'rule:record-bot-pr': 1,
        'rule:fix-failing-bump': 0,
      },
      edges: {
        'provider:github -> rule:record-bot-pr': 1,
        'provider:github -> rule:fix-failing-bump': 0,
        'rule:fix-failing-bump -> taskspec:bump-fix': 0,
      },
      specs: { 'bump-fix': ['active', 'pending'] },
    },
    {
      name: 'ccf-issue-impl now: plan-issue → implement → review, the PR event touching nothing',
      detail: issueItem,
      pipeline: issueImpl,
      cutoff: undefined,
      nodes: {
        'provider:github': 2,
        'rule:plan-member-issues': 2,
        'rule:build-single': 1,
        'rule:forget-needs-human-escalation@taskspec:plan-issue': 1,
        'rule:forget-needs-human-escalation@taskspec:implement': 0,
        'rule:review-impl-pr': 0,
      },
      edges: {
        'provider:github -> rule:plan-member-issues': 2,
        'rule:plan-member-issues -> taskspec:plan-issue': 2,
        'taskspec:plan-issue -> rule:build-single': 1,
        'taskspec:plan-issue -> rule:forget-needs-human-escalation@taskspec:plan-issue': 1,
        'rule:build-single -> taskspec:implement': 1,
        'taskspec:implement -> rule:forget-needs-human-escalation@taskspec:implement': 0,
        'taskspec:implement -> rule:review-impl-pr': 0,
        'rule:review-impl-pr -> taskspec:review': 0,
      },
      specs: {
        'plan-issue': ['completed', 'completed', 'single'],
        implement: ['completed', 'completed', 'pr-opened'],
        review: ['active', 'running'],
      },
    },
    {
      name: "ccf-base on the issue: only its own rules, after each TaskSpec's run",
      detail: issueItem,
      pipeline: base,
      cutoff: undefined,
      nodes: {
        'rule:forget-needs-human-escalation@taskspec:plan-issue': 1,
        'rule:forget-needs-human-escalation@taskspec:implement': 0,
      },
      edges: {
        'taskspec:plan-issue -> rule:forget-needs-human-escalation@taskspec:plan-issue': 1,
        'taskspec:implement -> rule:forget-needs-human-escalation@taskspec:implement': 0,
      },
      specs: {},
    },
  ])('$name', ({ detail, pipeline, cutoff, nodes, edges, specs }) => {
    const o = overlayOf(detail, pipeline, cutoff);
    expect(o.nodes).toEqual(nodes);
    expect(o.edges).toEqual(edges);
    expect(
      Object.fromEntries(
        Object.entries(o.taskSpecs).map(([k, s]) => [
          k,
          [s.state, s.label, ...(s.outcome ? [s.outcome] : [])],
        ]),
      ),
    ).toEqual(specs);
  });

  it("lists a TaskSpec's runs newest first, with how they ended and how long they took", () => {
    const now = overlayOf(bumpsItem, bumps).taskSpecs['bump-fix']!.runs;
    expect(now).toEqual([
      {
        name: 'run_01JFB0R2BUMPFIX0000000000B',
        attempt: 1,
        startedAt: '2026-12-18T09:40:30Z',
        status: 'running',
        outcome: undefined,
        durationMs: undefined,
      },
      {
        name: 'run_01JFB0R1BUMPFIX0000000000A',
        attempt: 1,
        startedAt: '2026-12-18T08:12:40Z',
        status: 'failed',
        outcome: undefined,
        durationMs: 18 * 60_000 + 18_000,
      },
    ]);
    // Before the first run ended, it was running.
    const d = clone(bumpsItem);
    const mid = overlayOf(d, bumps, '2026-12-18T08:20:00Z');
    expect(mid.taskSpecs['bump-fix']!.runs.map((r) => r.status)).toEqual([
      'running',
    ]);
    expect(mid.taskSpecs['bump-fix']!.label).toBe('running');
  });

  it.each([
    [
      'the agent reported a failure (end completed, Result failed)',
      { end: 'completed', result: { status: 'failed' } },
      'failed',
    ],
    ['it timed out (end failed, no Result)', { end: 'failed' }, 'failed'],
    ['its lease was lost', { end: 'lost' }, 'lost'],
    [
      'it completed with an outcome',
      { end: 'completed', result: { status: 'done', outcome: 'fixed' } },
      'completed',
    ],
  ] as const)('a past run is read by how it ended: %s', (_, end, want) => {
    const d = clone(bumpsItem);
    const st = d.runs[0]!.status!;
    delete st.result;
    Object.assign(st, structuredClone(end));
    const o = overlayOf(d, bumps, '2026-12-18T08:31:01Z');
    expect(o.taskSpecs['bump-fix']).toMatchObject({ label: want });
    expect(o.taskSpecs['bump-fix']!.runs[0]!.status).toBe(want);
  });

  it.each([
    ['Cancelled', 'cancelled'],
    ['Failed', 'failed'],
  ] as const)(
    'a task %s before it ran reads as it ends at every step',
    (phase, state) => {
      const d = clone(bumpsItem);
      d.runs = [];
      d.tasks = d.tasks.slice(0, 1);
      d.tasks[0]!.status = { ...d.tasks[0]!.status!, phase };
      for (const at of ['2026-12-18T08:12:01Z', '2026-12-18T08:31:05Z'])
        expect(overlayOf(d, bumps, at).taskSpecs['bump-fix']!.state).toBe(
          state,
        );
    },
  );

  it("names the latest task and its latest run, the redispatch's once it runs", () => {
    const pick = (o: ReturnType<typeof overlayOf>) => {
      const st = o.taskSpecs['bump-fix']!;
      return [st.task, st.run];
    };
    expect(pick(overlayOf(bumpsItem, bumps))).toEqual([
      'tsk_7d1c0e5a9b2f4c6d8e10',
      'run_01JFB0R2BUMPFIX0000000000B',
    ]);
    // Before the redispatch, the first task's run.
    expect(
      pick(
        overlayOf(
          bumpsItem,
          bumps,
          after(bumpsItem, 'factory/run-failed-bump-fix-412-1'),
        ),
      ),
    ).toEqual([
      'tsk_01JFB0T1BUMPFIX0000000000A',
      'run_01JFB0R1BUMPFIX0000000000A',
    ]);
    // Redispatched but not run yet: the new task, no run (not the old task's).
    const queued = clone(bumpsItem);
    queued.runs = queued.runs.slice(0, 1);
    queued.tasks[1]!.status = { ...queued.tasks[1]!.status!, phase: 'Pending' };
    expect(pick(overlayOf(queued, bumps))).toEqual([
      'tsk_7d1c0e5a9b2f4c6d8e10',
      undefined,
    ]);
  });

  it('a failed attempt followed by a retry was pending in between', () => {
    const d = clone(bumpsItem);
    const t1 = d.tasks[0]!;
    d.runs.push({
      ...d.runs[0]!,
      metadata: { name: 'run_retry', createdAt: '2026-12-18T08:35:00Z' },
      spec: { ...d.runs[0]!.spec, attempt: 2 },
      status: { startedAt: '2026-12-18T08:35:00Z' },
    });
    t1.status = { ...t1.status!, phase: 'Running', attempts: 2 };
    // Its box says pending, so a click opens the task, not the failed attempt 1.
    expect(
      overlayOf(d, bumps, '2026-12-18T08:31:01Z').taskSpecs['bump-fix'],
    ).toMatchObject({ state: 'active', label: 'pending', run: undefined });
  });

  it('a retry waiting for its next attempt has no run to open, now', () => {
    const d = clone(bumpsItem);
    d.runs = d.runs.slice(0, 2);
    const r2 = d.runs[1]!;
    r2.status = {
      ...r2.status!,
      endedAt: '2026-12-18T09:50:00Z',
      end: 'failed',
    };
    d.tasks[1]!.status = { ...d.tasks[1]!.status!, phase: 'Pending' };
    expect(overlayOf(d, bumps).taskSpecs['bump-fix']).toMatchObject({
      state: 'active',
      label: 'pending',
      task: 'tsk_7d1c0e5a9b2f4c6d8e10',
      run: undefined,
    });
  });

  it.each([
    ['Succeeded', 'completed'],
    ['Failed', 'failed'],
    ['Cancelled', 'cancelled'],
    ['Pending', 'active'],
    ['Leased', 'active'],
    ['Cancelling', 'active'],
  ] as const)('now, a %s task is %s', (phase, state) => {
    const d = clone(bumpsItem);
    d.tasks[1]!.status = { ...d.tasks[1]!.status!, phase };
    expect(overlayOf(d, bumps).taskSpecs['bump-fix']!.state).toBe(state);
  });

  it('grades only the last RECENT steps; older ones share the faintest shade', () => {
    const d = clone(bumpsItem);
    for (const [i, time] of ['10:00:00', '10:05:00'].entries()) {
      const id = `github-public/gh-agent-412-labeled-${i}`;
      d.events.push({
        ...d.events[3]!,
        id,
        time: `2026-12-18T${time}Z`,
      });
      d.workItem.status!.decisions!.push({
        ...d.workItem.status!.decisions![6]!,
        event: id,
        at: `2026-12-18T${time}Z`,
      });
    }
    const o = overlayOf(d, bumps);
    expect(o.nodes['rule:fix-failing-bump']).toBe(RECENT);
    expect(o.nodes['rule:record-bot-pr']).toBe(0);
    expect(o.nodes['rule:record-bump']).toBe(4);
  });

  it("finds a run event's TaskSpec from its run when the event doesn't say", () => {
    const d = clone(bumpsItem);
    const facts = d.events[2]!.data.facts as { run: { spec?: string } };
    delete facts.run.spec;
    expect(overlayOf(d, bumps).nodes).toMatchObject({
      'rule:escalate-needs-human@taskspec:bump-fix': 2,
    });
  });

  it('heats a gate that fired', () => {
    const d = clone(bumpsItem);
    d.workItem.status!.decisions!.push({
      at: '2026-12-18T09:40:01Z',
      event: d.events[4]!.id,
      ruleSet: 'ccf-base',
      rule: 'closed-gate',
      fired: true,
    });
    expect(overlayOf(d, bumps).gates).toEqual({ 'closed-gate': 0 });
  });
});

describe('actedOn and defaultPipeline', () => {
  it.each([
    [
      'ccf-bumps item',
      bumpsItem,
      [
        ['ccf-bumps', '2026-12-18T09:40:01Z', true],
        ['ccf-base', '2026-12-18T08:31:01Z', false],
      ],
      'ccf-bumps',
    ],
    [
      'ccf-issue-impl item: a tie goes to the one with a task in flight',
      issueItem,
      [
        ['ccf-issue-impl', '2026-12-18T10:42:01Z', true],
        ['ccf-base', '2026-12-18T10:42:01Z', false],
      ],
      'ccf-issue-impl',
    ],
    [
      "ccf-issue-impl item after review failed: ccf-base's escalation counts for the pipeline that draws it",
      (() => {
        const d = clone(issueItem);
        d.tasks[2]!.status = { ...d.tasks[2]!.status!, phase: 'Failed' };
        d.workItem.status!.decisions!.push({
          at: '2026-12-18T10:50:01Z',
          event: 'factory/run-failed-review-121',
          ruleSet: 'ccf-base',
          rule: 'escalate-needs-human',
          fired: true,
          actions: ['effect label.add', 'notify needs-human'],
        });
        return d;
      })(),
      [
        ['ccf-issue-impl', '2026-12-18T10:50:01Z', false],
        ['ccf-base', '2026-12-18T10:50:01Z', false],
      ],
      'ccf-issue-impl',
    ],
  ])('%s', (_, detail, want, first) => {
    const acted = actedOn(detail, pipelines);
    expect(acted.map((a) => [a.ruleSet, a.last, a.inFlight])).toEqual(want);
    expect(acted.every((a) => a.pipeline)).toBe(true);
    expect(defaultPipeline(acted)).toBe(first);
  });

  it('keeps a RuleSet the catalog no longer has, but never picks it', () => {
    const acted = actedOn(bumpsItem, [base]);
    expect(acted.map((a) => [a.ruleSet, !!a.pipeline])).toEqual([
      ['ccf-bumps', false],
      ['ccf-base', true],
    ]);
    expect(defaultPipeline(acted)).toBe('ccf-base');
    expect(defaultPipeline([])).toBeUndefined();
  });
});

describe('missingRules', () => {
  it('lists the fired rules and dispatching rules the pipeline no longer has', () => {
    const d = clone(issueItem);
    d.workItem.status!.decisions!.unshift({
      ...d.workItem.status!.decisions![0]!,
      rule: 'plan-new-issues',
    });
    d.tasks[0]!.metadata.provenance!.rule = 'plan-new-issues';
    d.workItem.status!.decisions!.push({
      ...d.workItem.status!.decisions![0]!,
      ruleSet: 'ccf-triage',
      rule: 'triage-outside-issues',
    });
    expect(missingRules(d, issueImpl)).toEqual([
      {
        ruleSet: 'ccf-issue-impl',
        rule: 'plan-new-issues',
        last: '2026-12-18T10:00:01Z',
      },
    ]);
    expect(missingRules(d, issueImpl, '2026-12-18T09:00:00Z')).toEqual([]);
    expect(missingRules(issueItem, issueImpl)).toEqual([]);
  });
});
