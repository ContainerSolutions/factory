import { describe, expect, it } from 'vitest';
import type { Schemas } from '@/api/client';
import { examples } from '@/mocks/examples';
import { actionSummary, changedIndexes, decisionDiff } from './tryit';

const before = examples.get('dryRunCatalog') as Schemas['Evaluation'];

describe('tryit', () => {
  it('writes an action in one line', () => {
    expect(actionSummary(before.decisions[0]!.action)).toBe(
      'dispatch triage in triage',
    );
    expect(actionSummary(before.decisions[1]!.action)).toBe(
      'set triage="running"',
    );
    expect(
      actionSummary({
        type: 'effect',
        op: 'label.add',
      } as Schemas['ActionIntent']),
    ).toBe('effect label.add');
  });

  it('finds nothing when the evaluations agree', () => {
    expect(decisionDiff(before, structuredClone(before))).toEqual([]);
    expect(changedIndexes(before, before)).toEqual([]);
  });

  it('lists added, removed and changed decisions and state keys', () => {
    const after = structuredClone(before);
    (after.decisions[0]!.action as Record<string, unknown>).taskSpec =
      'implement';
    after.decisions.splice(1, 1);
    after.decisions.push({
      ...before.decisions[0]!,
      rule: 'announce',
      rail: { verdict: 'Suppressed', reason: 'paused' },
    });
    after.stateAfter = { plan: 'planning' };
    expect(decisionDiff(before, after)).toEqual([
      {
        kind: 'changed',
        what: 'docs/triage-outside-issues',
        before: 'dispatch triage in triage (Allowed)',
        after: 'dispatch implement in triage (Allowed)',
      },
      {
        kind: 'removed',
        what: 'docs/triage-outside-issues',
        before: 'set triage="running" (Allowed)',
      },
      {
        kind: 'added',
        what: 'docs/announce',
        after: 'dispatch triage in triage (Suppressed)',
      },
      {
        kind: 'removed',
        what: 'state.triage',
        before: '"running"',
        after: undefined,
      },
      {
        kind: 'added',
        what: 'state.plan',
        before: undefined,
        after: '"planning"',
      },
    ]);
    expect(changedIndexes(before, after)).toEqual([0, 1]);
  });

  it('says when a draft only reorders the rules', () => {
    const after = structuredClone(before);
    after.matches.reverse();
    const [change] = decisionDiff(before, after);
    expect(change).toEqual({
      kind: 'reordered',
      what: 'candidate rules',
      before: before.matches.map((m) => `${m.ruleSet}/${m.rule}`).join(', '),
      after: after.matches.map((m) => `${m.ruleSet}/${m.rule}`).join(', '),
    });
    expect(decisionDiff(before, after)).toHaveLength(1);
  });
});
