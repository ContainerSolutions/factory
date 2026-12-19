import { describe, expect, it } from 'vitest';
import {
  defaultPipeline,
  retentionText,
  ruleText,
  totalsText,
  windowOf,
  type PipelineItem,
} from './pipelines';

const item = (
  p: Partial<PipelineItem> & { ruleSet: string },
): PipelineItem => ({
  status: 'idle',
  processing: 0,
  processed: 0,
  ...p,
});

describe('windowOf', () => {
  it.each([
    ['1h', '1h'],
    ['6h', '6h'],
    ['24h', '24h'],
    ['2h', '24h'],
    [undefined, '24h'],
    [['1h'], '24h'],
  ])('%j is %s', (q, want) => expect(windowOf(q)).toBe(want));
});

describe('defaultPipeline', () => {
  it.each([
    {
      name: 'the busiest active pipeline',
      items: [
        item({ ruleSet: 'ccf-base' }),
        item({ ruleSet: 'ccf-bumps', status: 'active', processing: 2 }),
        item({ ruleSet: 'ccf-issue-impl', status: 'active', processing: 3 }),
      ],
      want: 'ccf-issue-impl',
    },
    {
      name: 'with none active, the latest',
      items: [
        item({ ruleSet: 'ccf-base', lastActivity: '2026-12-19T08:00:00Z' }),
        item({ ruleSet: 'ccf-bumps', lastActivity: '2026-12-19T09:00:00Z' }),
        item({ ruleSet: 'ccf-triage' }),
      ],
      want: 'ccf-bumps',
    },
    {
      name: 'with no activity at all, the first',
      items: [item({ ruleSet: 'a' }), item({ ruleSet: 'b' })],
      want: 'a',
    },
    { name: 'none without pipelines', items: [], want: undefined },
  ])('$name', ({ items, want }) => expect(defaultPipeline(items)).toBe(want));
});

describe('texts', () => {
  it('says the totals', () =>
    expect(totalsText({ processing: 2, processed: 5 })).toBe(
      '2 processing · 5 processed',
    ));
  it.each([
    [86400, '24h'],
    [2160 * 3600, '90d'],
    [1800, '30m'],
    [45, '45s'],
  ])('retention %d is %s', (s, want) => expect(retentionText(s)).toBe(want));
  it('names a base RuleSet rule with its RuleSet', () => {
    expect(
      ruleText({ ruleSet: 'ccf-bumps', rule: 'record-bump' }, 'ccf-bumps'),
    ).toBe('record-bump');
    expect(
      ruleText(
        { ruleSet: 'ccf-base', rule: 'escalate-needs-human' },
        'ccf-bumps',
      ),
    ).toBe('ccf-base/escalate-needs-human');
  });
});
