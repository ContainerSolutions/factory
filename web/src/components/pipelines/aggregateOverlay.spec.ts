import { describe, expect, it } from 'vitest';
import type { Schemas } from '@/api/client';
import {
  copyId,
  edgeKey,
  RECENT,
  type Pipeline,
} from '@/components/catalog/pipeline';
import bumpsJSON from '@/components/catalog/testdata/ccf-bumps.pipeline.json';
import { aggregateOverlay, countsOf } from './aggregateOverlay';

const bumps = bumpsJSON as Pipeline;

type Counts = Schemas['PipelineTaskSpecCounts'];
const counts = (c: Partial<Counts>): Counts => ({
  name: 'bump-fix',
  queued: 0,
  running: 0,
  done: 0,
  failed: 0,
  cancelled: 0,
  ...c,
});

describe('countsOf', () => {
  it.each([
    {
      c: counts({ running: 1, queued: 1, failed: 1, done: 4 }),
      want: {
        state: 'active',
        text: '1 running · 1 queued · 1 failed · 4 done',
      },
    },
    { c: counts({ queued: 2 }), want: { state: 'active', text: '2 queued' } },
    {
      c: counts({ failed: 1, done: 3 }),
      want: { state: 'failed', text: '1 failed · 3 done' },
    },
    { c: counts({ done: 3 }), want: { state: 'completed', text: '3 done' } },
    {
      c: counts({ cancelled: 2 }),
      want: { state: 'cancelled', text: '2 cancelled' },
    },
  ])('$want.text', ({ c, want }) => expect(countsOf(c)).toEqual(want));
});

const at = (m: number) => new Date(Date.UTC(2026, 11, 19, 10, m)).toISOString();

/** ccf-bumps over 24h, as getPipelineSummary answers: shaped like the local dispatcher's. */
const summary: Schemas['PipelineSummary'] = {
  ruleSet: 'ccf-bumps',
  sha: '33d3287',
  window: '24h',
  from: at(0),
  to: at(59),
  status: 'active',
  processing: 3,
  processed: 3,
  taskSpecs: [
    counts({
      running: 1,
      queued: 1,
      failed: 1,
      done: 2,
      outcomes: { fixed: 1, 'no-impact': 1 },
    }),
    counts({ name: 'review', queued: 1, done: 1, outcomes: { approved: 1 } }),
  ],
  firings: [
    {
      ruleSet: 'ccf-bumps',
      rule: 'fix-failing-bump',
      event: 'pr.checks.completed',
      fired: 5,
      last: at(55),
    },
    {
      ruleSet: 'ccf-bumps',
      rule: 'record-bot-pr',
      event: 'event',
      fired: 1,
      last: at(1),
    },
    {
      ruleSet: 'ccf-bumps',
      rule: 'report-no-impact',
      event: 'factory.run.completed',
      taskSpec: 'bump-fix',
      fired: 1,
      last: at(2),
    },
    {
      ruleSet: 'ccf-bumps',
      rule: 'review-bump-fix',
      event: 'factory.run.completed',
      taskSpec: 'bump-fix',
      fired: 2,
      last: at(40),
    },
    {
      ruleSet: 'ccf-base',
      rule: 'escalate-needs-human',
      event: 'factory.run.failed',
      taskSpec: 'bump-fix',
      fired: 2,
      last: at(50),
    },
    {
      ruleSet: 'ccf-bumps',
      rule: 'gone-rule',
      event: 'pr.opened',
      fired: 1,
      last: at(3),
    },
  ],
  dispatches: [
    {
      ruleSet: 'ccf-bumps',
      rule: 'fix-failing-bump',
      taskSpec: 'bump-fix',
      dispatched: 5,
      last: at(55),
    },
    {
      ruleSet: 'ccf-bumps',
      rule: 'review-bump-fix',
      taskSpec: 'review',
      dispatched: 2,
      last: at(40),
    },
  ],
  events: [
    {
      id: 'gh-415/1',
      type: 'pr.checks.completed',
      time: at(55),
      workItem: 'wi_415',
      title: 'docs#415',
      fired: [{ ruleSet: 'ccf-bumps', rule: 'fix-failing-bump' }],
      dispatched: ['bump-fix'],
    },
    {
      id: 'factory/run_398/failed',
      type: 'factory.run.failed',
      time: at(50),
      workItem: 'wi_398',
      title: 'docs#398',
      taskSpec: 'bump-fix',
      fired: [{ ruleSet: 'ccf-base', rule: 'escalate-needs-human' }],
      dispatched: [],
    },
    {
      id: 'factory/run_409/completed',
      type: 'factory.run.completed',
      time: at(40),
      workItem: 'wi_409',
      title: 'docs#409',
      taskSpec: 'bump-fix',
      fired: [{ ruleSet: 'ccf-bumps', rule: 'review-bump-fix' }],
      dispatched: ['review'],
    },
  ],
  moreEvents: 0,
};

describe('aggregateOverlay', () => {
  const o = aggregateOverlay(summary, bumps);

  it('grades the latest events like a work item, the latest strongest', () => {
    expect(o.nodes['rule:fix-failing-bump']).toBe(0);
    expect(o.nodes['provider:github']).toBe(0);
    expect(
      o.edges[
        edgeKey({ from: 'provider:github', to: 'rule:fix-failing-bump' })
      ],
    ).toBe(0);
    expect(
      o.edges[
        edgeKey({ from: 'rule:fix-failing-bump', to: 'taskspec:bump-fix' })
      ],
    ).toBe(0);
    // ccf-base's escalation reacts to any run: its box after bump-fix is the one lit.
    expect(
      o.nodes[copyId('rule:escalate-needs-human', 'taskspec:bump-fix')],
    ).toBe(1);
    expect(
      o.nodes[copyId('rule:escalate-needs-human', 'taskspec:review')],
    ).toBeUndefined();
    expect(o.nodes['rule:review-bump-fix']).toBe(2);
    expect(
      o.edges[edgeKey({ from: 'rule:review-bump-fix', to: 'taskspec:review' })],
    ).toBe(2);
  });

  it('shades the rest of the window faintest, and leaves what never fired and what the catalog lost', () => {
    expect(o.nodes['rule:report-no-impact']).toBe(RECENT);
    expect(o.nodes['rule:record-bot-pr']).toBe(RECENT);
    // Its event aged out: the rule is lit, no arrow is guessed.
    expect(
      o.edges[edgeKey({ from: 'provider:github', to: 'rule:record-bot-pr' })],
    ).toBeUndefined();
    expect(o.nodes['rule:fix-after-rerun']).toBeUndefined();
    expect(Object.keys(o.nodes).some((k) => k.includes('gone-rule'))).toBe(
      false,
    );
  });

  it('counts each TaskSpec, with no per-item state', () => {
    expect(o.taskSpecs).toEqual({});
    expect(o.counts).toEqual({
      'bump-fix': {
        state: 'active',
        text: '1 running · 1 queued · 1 failed · 2 done',
      },
      review: { state: 'active', text: '1 queued · 1 done' },
    });
  });
});
