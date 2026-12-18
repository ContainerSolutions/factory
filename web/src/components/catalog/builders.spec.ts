import { describe, expect, it } from 'vitest';
import {
  flowYaml,
  labelValues,
  matches,
  readSelector,
  selectorYaml,
} from './builders';

describe('selector rows', () => {
  it('reads a selector as the catalog writes it, and writes it back the same', () => {
    const text =
      '{ matchExpressions: [{ key: pack, operator: In, values: [bump-fix] }] }';
    const r = readSelector(text);
    expect(r).toEqual({
      ok: true,
      value: {
        labels: [],
        expressions: [{ key: 'pack', operator: 'In', values: ['bump-fix'] }],
      },
    });
    expect(selectorYaml(r.ok ? r.value : (undefined as never))).toBe(text);
    expect(
      selectorYaml({
        labels: [{ key: 'pack', value: 'shared' }],
        expressions: [{ key: 'tier', operator: 'Exists', values: ['x'] }],
      }),
    ).toBe(
      '{ matchLabels: { pack: shared }, matchExpressions: [{ key: tier, operator: Exists }] }',
    );
    expect(readSelector('')).toEqual({
      ok: true,
      value: { labels: [], expressions: [] },
    });
    expect(selectorYaml({ labels: [], expressions: [] })).toBe('');
  });

  it("leaves YAML the rows can't show to the YAML box, saying why", () => {
    expect(readSelector('{ matchFields: [] }')).toEqual({
      ok: false,
      reason: 'it has matchFields',
    });
    expect(
      readSelector('{ matchExpressions: [{ key: a, operator: Near }] }'),
    ).toEqual({
      ok: false,
      reason: 'matchExpressions[0]: unknown operator Near',
    });
    expect(readSelector('[a').ok).toBe(false);
  });

  it('matches labels as the catalog does', () => {
    const sel = (operator: 'In' | 'NotIn' | 'Exists' | 'DoesNotExist') => ({
      labels: [],
      expressions: [{ key: 'pack', operator, values: ['a'] }],
    });
    expect(matches(sel('In'), { pack: 'a' })).toBe(true);
    expect(matches(sel('In'), {})).toBe(false);
    expect(matches(sel('NotIn'), {})).toBe(true);
    expect(matches(sel('NotIn'), { pack: 'a' })).toBe(false);
    expect(matches(sel('Exists'), { pack: 'b' })).toBe(true);
    expect(matches(sel('DoesNotExist'), { pack: 'b' })).toBe(false);
    expect(
      matches(
        { labels: [{ key: 'pack', value: 'a' }], expressions: [] },
        { pack: 'b' },
      ),
    ).toBe(false);
  });

  it('lists label keys and their values, and writes flow YAML', () => {
    expect(
      labelValues([
        { metadata: { labels: { pack: 'triage' } } },
        { metadata: { labels: { pack: 'shared', tier: 'x' } } },
        { metadata: {} },
      ]),
    ).toEqual({ pack: ['shared', 'triage'], tier: ['x'] });
    expect(flowYaml({ a: [1, 'b c'] })).toBe('{ a: [1, b c] }');
    expect(flowYaml(undefined)).toBe('');
  });
});
