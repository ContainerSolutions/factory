import { describe, expect, it } from 'vitest';
import { catalogPipelines, ruleSets } from '@/mocks/catalog';
import { readFields, parseFile } from './editor';
import {
  andWhere,
  appendAction,
  stateClause,
  stateOf,
  unknownRefs,
  type Names,
} from './pickers';

const names: Names = {
  TaskSpec: ['implement', 'triage'],
  Queue: ['poc'],
  Template: ['needs-human'],
  Group: ['maintainers'],
  Provider: ['github-public'],
  Environment: ['local-dev'],
  RuleSet: ['docs'],
  Rule: ['triage-outside-issues'],
  event: ['issue.opened', 'pr.opened', '*'],
};

const form = (text: string, kind: 'Rule' | 'RuleSet' | 'TaskSpec') => {
  const p = parseFile(text, kind);
  if (!p.ok) throw new Error(p.error);
  return readFields(p.docs[p.index]!, kind, text);
};

describe('pickers', () => {
  it("names a rule's unknown references as validate would: fields and actions", () => {
    const rule = `kind: Rule
metadata: { name: r }
spec:
  ruleSet: dogs
  on: [issue.opened, issue.opend]
  actions:
    - dispatch: { taskSpec: implemnt, queue: "{{ params.queue }}" }
    - notify: { template: needs-human, to: [{ group: maintainrs, via: slack }] }
    - cancel: { taskSpec: "=inputs.spec" }
`;
    const got = unknownRefs('Rule', form(rule, 'Rule'), names);
    expect(got.ruleSet!.map((d) => `${d.code} ${d.message}`)).toEqual([
      'CAT205 spec.ruleSet: RuleSet "dogs" does not exist',
    ]);
    expect(got.on!.map((d) => `${d.code} ${d.message}`)).toEqual([
      'CAT100 spec.on[1]: "issue.opend" is not an event type',
    ]);
    expect(got.actions!.map((d) => `${d.code} ${d.message}`)).toEqual([
      'CAT200 spec.actions[0].dispatch.taskSpec: TaskSpec "implemnt" does not exist',
      'CAT203 spec.actions[1].notify.to[0].group: Group "maintainrs" does not exist',
      'CAT206 spec.actions[1].notify.to[0].via: Provider "slack" does not exist',
    ]);
  });

  it('accepts known names, * and symbolic values, and checks RuleSet and TaskSpec refs', () => {
    expect(
      unknownRefs(
        'Rule',
        form(
          'kind: Rule\nmetadata: { name: r }\nspec: { on: ["*"], actions: [{ dispatch: { taskSpec: triage, queue: poc } }] }\n',
          'Rule',
        ),
        names,
      ),
    ).toEqual({});
    const rs =
      'kind: RuleSet\nmetadata: { name: x }\nspec: { rules: { refs: [triage-outside-issues, nope] } }\n';
    expect(
      unknownRefs('RuleSet', form(rs, 'RuleSet'), names).refs![0]!.code,
    ).toBe('CAT205');
    const ts =
      'kind: TaskSpec\nmetadata: { name: t }\nspec: { workspace: { environmentRef: local-devv } }\n';
    expect(
      unknownRefs('TaskSpec', form(ts, 'TaskSpec'), names).environmentRef![0]!
        .message,
    ).toBe(
      'spec.workspace.environmentRef: Environment "local-devv" does not exist',
    );
  });

  it("offers a rule its RuleSets' state keys and values, else every RuleSet's", () => {
    const pipelines = [
      {
        ...catalogPipelines.items[0]!,
        ruleSet: 'docs',
        rules: [{ ...catalogPipelines.items[0]!.rules[0]!, name: 'mine' }],
      },
    ];
    expect(stateOf([...ruleSets], pipelines, 'mine')).toEqual({
      keys: ['plan', 'triage'],
      values: { triage: ['done', 'running', 'skipped'] },
    });
    expect(stateOf([...ruleSets], pipelines, 'new-rule').keys).toEqual([
      'plan',
      'triage',
    ]);
    expect(stateOf([], [], 'x')).toEqual({ keys: [], values: {} });
  });

  it('appends an action, keeping the block, and adds a where condition', () => {
    expect(appendAction('', { set: { plan: 'done' } })).toBe(
      '[ { set: { plan: done } } ]',
    );
    expect(
      appendAction('# first\n- dispatch: { taskSpec: implement, queue: poc }', {
        cancel: { taskSpec: 'triage' },
      }),
    ).toBe(
      '# first\n- dispatch: { taskSpec: implement, queue: poc }\n- { cancel: { taskSpec: triage } }',
    );
    expect(appendAction('not: [a list', { set: {} })).toBe('not: [a list');
    expect(andWhere('', stateClause('plan', "it's"))).toBe(
      "has(item.state.plan) && item.state.plan == 'it\\'s'",
    );
    expect(
      andWhere("actor.tier == 'maintainer'", stateClause('plan', 'done')),
    ).toBe(
      "actor.tier == 'maintainer' && has(item.state.plan) && item.state.plan == 'done'",
    );
    // An || (or a ?:) at the top keeps its meaning: the old where is wrapped first.
    expect(andWhere('a == 1 || b == 2', 'c')).toBe('(a == 1 || b == 2) && c');
    expect(andWhere('x ? a : b', 'c')).toBe('(x ? a : b) && c');
    // Not when the || is inside parentheses or a string, or there is only &&.
    expect(andWhere('(a || b) && d', 'c')).toBe('(a || b) && d && c');
    expect(andWhere("a == 'x || y?'", 'c')).toBe("a == 'x || y?' && c");
    expect(andWhere('a && b', 'c')).toBe('a && b && c');
  });
});
