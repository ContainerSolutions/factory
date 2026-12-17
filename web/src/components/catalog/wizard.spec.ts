import { describe, expect, it } from 'vitest';
import { catalogPipelines, ruleSets, taskSpecs } from '@/mocks/catalog';
import {
  baseRuleSets,
  starterFixture,
  wizardFiles,
  type WizardInput,
} from './wizard';

const input: WizardInput = {
  provider: 'github-public',
  providerLabels: { family: 'github', network: 'public' },
  repos: ['compliance-framework/plugin-x'],
  packs: ['intake'],
  order: 0,
  ruleSet: 'plugin-x',
  rule: {
    name: 'triage-plugin-issues',
    on: ['issue.opened'],
    where: '',
    taskSpec: 'triage-plugin',
    queue: 'default',
  },
  newTaskSpec: {
    basedOn: taskSpecs[0]!,
    description: 'Triage a plugin issue.',
    environmentRef: 'local-dev',
  },
};

describe('the new-pipeline wizard', () => {
  it('finds the base RuleSets with a gate that cover every repo', () => {
    const all = [...ruleSets];
    const pipelines = catalogPipelines.items;
    expect(
      baseRuleSets(all, pipelines, ['compliance-framework/plugin-x']),
    ).toEqual([{ name: 'ccf-base', order: -10, rules: ['closed-gate'] }]);
    // A repo outside its scope, or only globs: no base.
    expect(
      baseRuleSets(all, pipelines, ['compliance-framework/x', 'other/y']),
    ).toEqual([]);
    expect(baseRuleSets(all, pipelines, ['compliance-framework/*'])).toEqual(
      [],
    );
  });

  it('makes the RuleSet, its first act rule and the new TaskSpec, each at its path', () => {
    const files = wizardFiles(input);
    expect(files.map((f) => f.path)).toEqual([
      'rulesets/plugin-x.yaml',
      'rules/plugin-x/triage-plugin-issues.yaml',
      'taskspecs/triage-plugin.yaml',
    ]);
    expect(files[0]!.yaml).toBe(`# The plugin-x pipeline: what it does, and why.
kind: RuleSet
metadata: { name: plugin-x }
spec:
  providerSelector: { matchLabels: { family: github, network: public } }
  scope: { repos: [compliance-framework/plugin-x] }
  rules:
    refs: [triage-plugin-issues]
    selector:
      matchExpressions: [{ key: pack, operator: In, values: [intake] }]
`);
    expect(files[1]!.yaml).toBe(`# What this rule does, and why.
kind: Rule
metadata: { name: triage-plugin-issues, labels: { pack: plugin-x } }
spec:
  on: [issue.opened]
  phase: act
  actions:
    - dispatch: { taskSpec: triage-plugin, queue: default }
`);
    expect(files[2]!.yaml).toContain('description: Triage a plugin issue.');
    expect(files[2]!.yaml).toContain('environmentRef: local-dev');
    expect(files[2]!.yaml).not.toContain('environment:');
    // A picked TaskSpec makes no file; no packs, no selector.
    const picked = wizardFiles({ ...input, packs: [], newTaskSpec: undefined });
    expect(picked).toHaveLength(2);
    expect(picked[0]!.yaml).not.toContain('selector');
  });

  it('offers a starter fixture: the event on the first repo and the work item it opens', () => {
    const f = starterFixture({
      ...input,
      rule: { ...input.rule, on: ['pr.opened'] },
    });
    expect(f.dir).toBe('testdata/plugin-x-triage-plugin-issues');
    expect(f.event.type).toBe('pr.opened');
    expect(f.event.data.object).toEqual({
      provider: 'github-public',
      kind: 'pr',
      ref: 'compliance-framework/plugin-x#1',
    });
    expect(f.workItem).toEqual({
      id: 'wi-triage-plugin-issues',
      links: [{ ...f.event.data.object, primary: true }],
    });
  });
});
