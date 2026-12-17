import { describe, expect, it } from 'vitest';
import {
  diagnosticsByField,
  FIELDS,
  mergeLines,
  newRulePath,
  newRuleText,
  parseFile,
  readFields,
  unpadSeqs,
  writeField,
  type EditKind,
} from './editor';

const RULE = `# Fixes a stack's review, at most three rounds.
kind: Rule
metadata: { name: fix-stack-review, labels: { pack: docs-epic } }
spec:
  on: [factory.run.completed]
  # Only the docs-review TaskSpec's verdict.
  where: "run.spec == 'docs-review' && run.outcome == 'changes-requested'"
  priority: 10
  actions:
    - dispatch: { taskSpec: implement, queue: poc } # the fix
`;

const field = (kind: EditKind, key: string) =>
  FIELDS[kind].find((f) => f.key === key)!;

function form(text: string, kind: EditKind = 'Rule', name?: string) {
  const p = parseFile(text, kind, name);
  if (!p.ok) throw new Error(p.error);
  return readFields(p.docs[p.index]!, kind);
}

function write(
  text: string,
  key: string,
  value: string | boolean,
  kind: EditKind = 'Rule',
) {
  const r = writeField(text, kind, undefined, field(kind, key), value);
  if ('error' in r) throw new Error(r.error);
  return r.text;
}

describe('the editor model', () => {
  it('reads the common fields of a rule into the form', () => {
    expect(form(RULE)).toEqual({
      name: 'fix-stack-review',
      pack: 'docs-epic',
      on: 'factory.run.completed',
      except: '',
      where: "run.spec == 'docs-review' && run.outcome == 'changes-requested'",
      priority: '10',
      final: false,
      params: '',
      actions: '- dispatch:\n    taskSpec: implement\n    queue: poc',
    });
  });

  it('writes a field back and keeps every comment and the flow style', () => {
    const out = write(RULE, 'priority', '20');
    expect(out).toBe(RULE.replace('priority: 10', 'priority: 20'));
    const on = write(RULE, 'on', 'factory.run.completed, pr.updated');
    expect(on).toContain('on: [factory.run.completed, pr.updated]');
    expect(on).toContain("# Fixes a stack's review");
    expect(on).toContain('# Only the docs-review');
    expect(on).toContain('# the fix');
  });

  it('changes only the edited lines, keeping the rest of the file as written', () => {
    const odd = RULE.replace(
      'on: [factory.run.completed]',
      'on:   [ factory.run.completed ]  # spaced',
    );
    expect(write(odd, 'priority', '20')).toBe(
      odd.replace('priority: 10', 'priority: 20'),
    );
    expect(unpadSeqs("x: [ a, '[ b ]' ] # [ c ]")).toBe(
      "x: [a, '[ b ]'] # [ c ]",
    );
    expect(mergeLines('a\nb', 'a', 'z')).toBe('z');
    const big = Array.from({ length: 2001 }, (_, i) => `k${i}: v`).join('\n');
    // Past the table's bound the serialized file comes back, its styling and all.
    expect(
      mergeLines(big.replace('k0: v', 'k0:  v'), big, `${big}\nx: y`),
    ).toBe(`${big}\nx: y`);
    expect(mergeLines('k0:  v\nk1: v', 'k0: v\nk1: v', 'k0: v\nk1: w')).toBe(
      'k0:  v\nk1: w',
    );
  });

  it('adds and removes optional fields', () => {
    const fin = write(RULE, 'final', true);
    expect(form(fin).final).toBe(true);
    expect(write(fin, 'final', false)).not.toContain('final');
    const params = write(RULE, 'params', 'maxRounds: 3');
    expect(form(params).params).toBe('maxRounds: 3');
    expect(write(RULE, 'where', '')).not.toContain('where');
  });

  it('refuses a bad value or a file that does not parse', () => {
    expect(
      writeField(RULE, 'Rule', undefined, field('Rule', 'priority'), 'high'),
    ).toEqual({
      error: 'Priority: not a number',
    });
    expect(
      writeField(RULE, 'Rule', undefined, field('Rule', 'params'), 'a: ['),
    ).toHaveProperty('error');
    expect(
      writeField('kind: [', 'Rule', undefined, field('Rule', 'name'), 'x'),
    ).toHaveProperty('error');
    expect(parseFile('', 'Rule')).toEqual({
      ok: false,
      error: 'the file holds no document',
    });
    const bad = parseFile('kind: Rule\n  bad: indent\n', 'Rule');
    expect(bad.ok).toBe(false);
  });

  it('edits the named object of a file with several', () => {
    const two = `${RULE}---\nkind: Rule\nmetadata: { name: other }\nspec: { on: [pr.opened] }\n`;
    expect(form(two, 'Rule', 'other').on).toBe('pr.opened');
    const r = writeField(two, 'Rule', 'other', field('Rule', 'priority'), '5');
    if ('error' in r) throw new Error(r.error);
    expect(r.text).toContain('priority: 10');
    expect(r.text).toContain('spec: { on: [pr.opened], priority: 5 }');
  });

  it('reads a RuleSet and a TaskSpec', () => {
    const rs = form(
      'kind: RuleSet\nmetadata: { name: docs }\nspec:\n  scope: { repos: [a/b] }\n  stateKeys: [review]\n  stateValues: { review: [running, approved] }\n',
      'RuleSet',
    );
    expect(rs.repos).toBe('a/b');
    expect(rs.stateKeys).toBe('review');
    expect(rs.stateValues).toBe('review:\n  - running\n  - approved');
    const ts = form(
      'kind: TaskSpec\nmetadata: { name: triage }\nspec:\n  output: { outcomes: [triaged, promote] }\n',
      'TaskSpec',
    );
    expect(ts.outcomes).toBe('triaged, promote');
  });

  it('puts each diagnostic on the most specific field of the draft it is about', () => {
    const d = (field?: string, file = 'rules/x.yaml') => ({
      code: 'CAT200',
      severity: 'error' as const,
      message: 'm',
      file,
      field,
    });
    expect(
      diagnosticsByField(
        [
          d('spec.actions[0].dispatch.taskSpec'),
          d('metadata.labels.pack'),
          d('spec.on[1]'),
          d(),
          d('spec.where', 'rules/other.yaml'),
        ],
        'rules/x.yaml',
        'Rule',
      ),
    ).toEqual({
      actions: [d('spec.actions[0].dispatch.taskSpec')],
      pack: [d('metadata.labels.pack')],
      on: [d('spec.on[1]')],
      '': [d()],
    });
  });

  it("starts a new rule in its pack's directory", () => {
    expect(newRulePath('docs-epic', 'merge-it')).toBe(
      'rules/docs-epic/merge-it.yaml',
    );
    expect(newRulePath('', '')).toBe('rules/my-pack/new-rule.yaml');
    expect(form(newRuleText('docs-epic'))).toMatchObject({
      name: 'new-rule',
      pack: 'docs-epic',
      on: 'factory.run.completed',
    });
  });
});
