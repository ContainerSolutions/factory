import { describe, expect, it } from 'vitest';
import {
  actionsYaml,
  editMap,
  listOf,
  readLists,
  readMaps,
  renameKey,
  flowYaml,
  readActions,
  mapRows,
  mapYaml,
  readMap,
  rowsMap,
  rowValue,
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

describe('rows', () => {
  it('reads row text as YAML, keeping expressions, params and unchanged values', () => {
    expect(rowValue('3')).toBe(3);
    expect(rowValue('[a, b]')).toEqual(['a', 'b']);
    expect(rowValue("=vars.x ? 'a' : 'b'")).toBe("=vars.x ? 'a' : 'b'");
    expect(rowValue('{{ params.mode }}')).toBe('{{ params.mode }}');
    expect(rowValue('a: b: c')).toBe('a: b: c');
    // Text that only looks like YAML is the string as typed.
    for (const t of [
      'Note: be careful',
      'Fix #12',
      'a: b # c',
      '- a',
      '&a b',
      'x, y',
    ])
      expect(rowValue(t)).toBe(t);
    expect(rowValue('null')).toBe(null);
    expect(rowValue('-1.5')).toBe(-1.5);
    expect(rowValue("'3'")).toBe('3');
    expect(rowValue('{ a: 1 }')).toEqual({ a: 1 });
    // "true" was a string in the file: unchanged, it stays one.
    expect(
      rowsMap(
        [
          { key: 'flag', value: 'true' },
          { key: 'n', value: '4' },
        ],
        { flag: 'true', n: 3 },
      ),
    ).toEqual({ flag: 'true', n: 4 });
    expect(mapRows({ a: [1], b: 'x' })).toEqual([
      { key: 'a', value: '[1]' },
      { key: 'b', value: 'x' },
    ]);
  });

  it('reads a map field as rows and writes it back as one line', () => {
    expect(readMap('{ repoKind: docs, reviewChecks: [rules] }')).toEqual({
      ok: true,
      value: [
        { key: 'repoKind', value: 'docs' },
        { key: 'reviewChecks', value: '[rules]' },
      ],
    });
    expect(readMap('[a]')).toEqual({ ok: false, reason: 'not a map' });
    expect(
      mapYaml(
        [
          { key: 'repoKind', value: 'docs' },
          { key: 'maxRounds', value: '3' },
          { key: '', value: 'dropped' },
        ],
        '{ repoKind: docs }',
      ),
    ).toBe('{ repoKind: docs, maxRounds: 3 }');
    expect(mapYaml([], '{ a: 1 }')).toBe('');
    // A block map keeps its comments and layout; only the changed line changes, its comment
    // at the column it was at.
    expect(
      mapYaml(
        [
          { key: 'repoKind', value: 'ui' },
          { key: 'checks', value: '[rules]' },
        ],
        'repoKind: docs   # the docs repo\nchecks: [rules]   # what review runs',
      ),
    ).toBe(
      'repoKind: ui     # the docs repo\nchecks: [rules]   # what review runs',
    );
  });
});

describe('action cards', () => {
  const known = {
    dispatch: ['taskSpec', 'queue', 'inputs', 'harness'],
    notify: ['template', 'to'],
    cancel: ['taskSpec'],
  };

  it('reads actions as cards, consecutive cancels as one, and writes them back', () => {
    const text = [
      '- dispatch: { taskSpec: review, queue: default, inputs: { mode: "{{ params.mode }}" } }',
      '- set: { lifecycle: closed, rounds: 2 }',
      '- cancel: { taskSpec: implement }',
      '- cancel: { taskSpec: review }',
      '- link: { from: event.object }',
      '- dispatch: { taskSpec: x, queue: q, nope: 1 }',
    ].join('\n');
    const r = readActions(text, known);
    expect(r.ok && r.value.map((c) => [c.type, c.specs, c.why])).toEqual([
      ['dispatch', undefined, undefined],
      ['set', undefined, undefined],
      ['cancel', ['implement', 'review'], undefined],
      ['link', undefined, 'link has no card'],
      ['dispatch', undefined, "nope isn't a dispatch field"],
    ]);
    expect(actionsYaml(r.ok ? r.value : [])).toBe(
      [
        '- dispatch: { taskSpec: review, queue: default, inputs: { mode: "{{ params.mode }}" } }',
        '- set: { lifecycle: closed, rounds: 2 }',
        '- cancel: { taskSpec: implement }',
        '- cancel: { taskSpec: review }',
        '- link: { from: event.object }',
        '- dispatch: { taskSpec: x, queue: q, nope: 1 }',
      ].join('\n'),
    );
    expect(readActions('{ a: 1 }', known)).toEqual({
      ok: false,
      reason: 'not a list',
    });
  });
});

describe('RuleSet maps', () => {
  const STATE = [
    'bump: [running, fixed]   # what bump-fix sets',
    'lifecycle: [closed]',
  ].join('\n');

  it('reads lists and maps by key, and says when a value is neither', () => {
    expect(readLists(STATE)).toEqual({
      ok: true,
      value: [
        { key: 'bump', values: ['running', 'fixed'] },
        { key: 'lifecycle', values: ['closed'] },
      ],
    });
    expect(readLists('{ a: x }')).toEqual({
      ok: false,
      reason: 'a is not a list of values',
    });
    expect(readMaps('{ review-bump-fix: { repoKind: ui }, x: }')).toEqual({
      ok: true,
      value: [
        { key: 'review-bump-fix', rows: [{ key: 'repoKind', value: 'ui' }] },
        { key: 'x', rows: [] },
      ],
    });
    expect(readMaps('{ a: [1] }')).toEqual({
      ok: false,
      reason: 'a is not a map',
    });
  });

  it('edits a map in place, keeping its block layout and comments', () => {
    expect(
      editMap(STATE, (m, doc) => {
        listOf(m, 'lifecycle')!.add(doc.createNode('open'));
        renameKey(m, 'bump', 'release');
      }),
    ).toBe(
      [
        'release: [running, fixed] # what bump-fix sets',
        'lifecycle: [closed, open]',
      ].join('\n'),
    );
    expect(
      editMap('', (m, doc) => m.set('a', doc.createNode([], { flow: true }))),
    ).toBe('{ a: [] }');
    expect(editMap('{ a: [] }', (m) => m.delete('a'))).toBe('');
  });
});
