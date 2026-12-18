import { describe, expect, it } from 'vitest';
import {
  flowYaml,
  labelValues,
  matches,
  readSelector,
  selectorYaml,
  writeValue,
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

describe('writeValue', () => {
  const text = [
    '# the gate first',
    '- { a: 1 }   # one',
    '- b: |',
    '    two lines',
    '    of text',
    '  c: [x, y]',
    '# then three',
    '- three',
  ].join('\n');

  it('changes only the node whose value changed, comments and layout kept', () => {
    expect(
      writeValue(text, [
        { a: 2 },
        { b: 'two lines\nof text\n', c: ['x', 'y'] },
        'three',
      ]),
    ).toBe(text.replace('{ a: 1 }   # one', '{ a: 2 }   # one'));
  });

  it('moves and removes whole items with their comments', () => {
    expect(
      writeValue(text, ['three', { b: 'two lines\nof text\n', c: ['x', 'y'] }]),
    ).toBe(
      [
        '# then three',
        '- three',
        '- b: |',
        '    two lines',
        '    of text',
        '  c: [x, y]',
      ].join('\n'),
    );
  });

  it('renames a key in its place, and adds new keys and items in the catalog style', () => {
    expect(writeValue('{ a: 1, b: 2 }   # c', { z: 1, b: 2 })).toBe(
      '{ z: 1, b: 2 }   # c',
    );
    expect(writeValue('- x', ['x', { dispatch: { taskSpec: 't' } }])).toBe(
      '- x\n- dispatch: { taskSpec: t }',
    );
    expect(writeValue('', { a: [1] })).toBe('{ a: [1] }');
    // A line it doesn't change keeps its spacing before the comment.
    expect(writeValue('a: 1   # one\nb: 2', { a: 1, b: 3 })).toBe(
      'a: 1   # one\nb: 3',
    );
    expect(writeValue('{ a: 1 }', undefined)).toBe('');
    // An entry the edit didn't touch is as written: aligned values, a folded string's lines.
    const aligned = 'a:    1   # x\nb: >-\n  long\n  text\nc: 3';
    expect(writeValue(aligned, { a: 1, b: 'long text', c: 4 })).toBe(
      'a:    1   # x\nb: >-\n  long\n  text\nc: 4',
    );
  });
});
