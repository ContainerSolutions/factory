import { describe, expect, it } from 'vitest';
import {
  catalogPipelines,
  ruleSets,
  taskSpecs,
  validateDrafts,
} from '@/mocks/catalog';
import {
  addRepos,
  baseRuleSets,
  starterFixture,
  uncoveredBases,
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
    expect(baseRuleSets(all, pipelines, ['compliance-framework/docs'])).toEqual(
      [{ name: 'ccf-base', order: -10, rules: ['closed-gate'] }],
    );
    // A repo outside its scope, or only globs: no base.
    expect(
      baseRuleSets(all, pipelines, ['compliance-framework/plugin-x']),
    ).toEqual([]);
    expect(baseRuleSets(all, pipelines, ['compliance-framework/*'])).toEqual(
      [],
    );
    // The base that doesn't cover a repo yet, and the repos it misses.
    expect(
      uncoveredBases(all, pipelines, [
        'compliance-framework/docs',
        'compliance-framework/plugin-x',
      ]),
    ).toEqual([
      { name: 'ccf-base', missing: ['compliance-framework/plugin-x'] },
    ]);
    expect(
      uncoveredBases(all, pipelines, ['compliance-framework/docs']),
    ).toEqual([]);
  });

  it("adds repos to a base's scope, keeping every comment", () => {
    const block = `# Why the base exists.
kind: RuleSet
metadata: { name: ccf-base }
spec:
  scope:
    repos:
      - compliance-framework/docs
      - compliance-framework/api     # ccf-bumps-go
  rules:
    selector: { matchLabels: { pack: shared } }  # the shared pack
`;
    expect(addRepos(block, 'ccf-base', ['compliance-framework/plugin-x']))
      .toBe(`# Why the base exists.
kind: RuleSet
metadata: { name: ccf-base }
spec:
  scope:
    repos:
      - compliance-framework/docs
      - compliance-framework/api     # ccf-bumps-go
      - compliance-framework/plugin-x
  rules:
    selector: { matchLabels: { pack: shared } }  # the shared pack
`);
    const flow =
      'kind: RuleSet\nmetadata: { name: b }\nspec:\n  scope: { repos: ["a/x", "a/y"] }  # two\n';
    expect(addRepos(flow, 'b', ['a/z'])).toBe(
      'kind: RuleSet\nmetadata: { name: b }\nspec:\n  scope: { repos: ["a/x", "a/y", "a/z"] }  # two\n',
    );
    // No scope.repos (every repo), another RuleSet, or broken YAML: nothing to splice.
    expect(
      addRepos('kind: RuleSet\nmetadata: { name: b }\nspec: {}\n', 'b', [
        'a/z',
      ]),
    ).toBeNull();
    expect(addRepos(flow, 'c', ['a/z'])).toBeNull();
    expect(addRepos('kind: [', 'b', ['a/z'])).toBeNull();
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
  providerSelector: { matchLabels: { family: github } }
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
    expect(picked[0]!.yaml).not.toContain('selector:');
    // The base's edit, when given, is one more file to copy.
    const edit = { path: 'rulesets/ccf-base.yaml', yaml: 'kind: RuleSet\n' };
    expect(wizardFiles({ ...input, baseEdit: edit }).at(-1)).toEqual(edit);
  });

  it("writes a rule validate accepts: a provider event needs the rule's providerSelector (CAT302)", () => {
    const codes = (files: { path: string; yaml: string }[]) =>
      validateDrafts(files).diagnostics.map((d) => d.code);
    const files = wizardFiles(input);
    expect(codes(files)).not.toContain('CAT302');
    const bare = files.map((f) =>
      f.path.startsWith('rules/')
        ? { ...f, yaml: f.yaml.replace(/^ {2}providerSelector:.*\n/m, '') }
        : f,
    );
    expect(bare[1]!.yaml).not.toContain('providerSelector');
    expect(codes(bare)).toContain('CAT302');
    // A factory.*-only rule may leave it out.
    const factoryOnly = bare.map((f) =>
      f.path.startsWith('rules/')
        ? {
            ...f,
            yaml: f.yaml.replace('issue.opened', 'factory.run.completed'),
          }
        : f,
    );
    expect(codes(factoryOnly)).not.toContain('CAT302');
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
