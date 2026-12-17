import { Document, isCollection, isPair, isScalar, visit } from 'yaml';
import type { Schemas } from '@/api/client';
import { unpadSeqs } from './editor';

/**
 * The new-pipeline wizard's model: the base RuleSets that already cover the new pipeline's
 * repos (their rules apply first, by order), the files the wizard's answers make (a RuleSet, its
 * first rule, and a TaskSpec when it is new), and a starter fixture. Nothing here talks to
 * the API, and nothing is written: the files are drafts to validate and copy.
 */

export interface WizardInput {
  provider: string;
  /** The Provider's labels: the RuleSet's providerSelector. */
  providerLabels: Record<string, string>;
  repos: string[];
  /** Rule packs the RuleSet also selects, by their pack label. */
  packs: string[];
  order: number;
  ruleSet: string;
  rule: {
    name: string;
    on: string[];
    where: string;
    taskSpec: string;
    queue: string;
  };
  /** A new TaskSpec, copied from an existing one with another name and environment. */
  newTaskSpec?: {
    basedOn: Schemas['TaskSpec'];
    description: string;
    environmentRef: string;
  };
}

export interface WizardFile {
  path: string;
  yaml: string;
}

/** A repo glob as a regex: `*` is any run of characters. */
function globRe(glob: string): RegExp {
  return new RegExp(
    `^${glob.replace(/[.+?^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '.*')}$`,
  );
}

/** Whether a RuleSet's scope covers a repo (no repos: every repo), excludes aside. */
function covers(rs: Schemas['RuleSet'], repo: string): boolean {
  const s = rs.spec.scope;
  const inRepos =
    !s?.repos?.length || s.repos.some((g) => globRe(g).test(repo));
  return inRepos && !(s?.exclude ?? []).some((g) => globRe(g).test(repo));
}

/**
 * The RuleSets with a gate (a final rule on every event) whose scope covers every one of the
 * repos: the engine evaluates their rules on the new pipeline's work items too, in order.
 */
export function baseRuleSets(
  ruleSets: Schemas['RuleSet'][],
  pipelines: Schemas['CatalogPipeline'][],
  repos: string[],
): { name: string; order: number; rules: string[] }[] {
  const literal = repos.filter((r) => r && !r.includes('*'));
  if (!literal.length) return [];
  return ruleSets
    .filter((rs) => literal.every((r) => covers(rs, r)))
    .map((rs) => {
      const p = pipelines.find((x) => x.ruleSet === rs.metadata.name);
      const own = (p?.rules ?? []).filter((r) => !r.from);
      return {
        name: rs.metadata.name,
        order: rs.spec.order ?? 0,
        rules: own.map((r) => r.name),
        gate: own.some((r) => r.gate),
      };
    })
    .filter((b) => b.gate)
    .map(({ name, order, rules }) => ({ name, order, rules }))
    .sort((a, b) => a.order - b.order || a.name.localeCompare(b.name));
}

/**
 * v as the catalog writes it: a short map or list on one line ({ name: x }, [a, b]), longer
 * ones as blocks, and actions one per line (- dispatch: { … }).
 */
function toYaml(v: unknown): string {
  const doc = new Document(v);
  visit(doc, {
    Collection(_, node, path) {
      const actions = (n: unknown) =>
        isPair(n) && isScalar(n.key) && n.key.value === 'actions';
      if (actions(path[path.length - 1]) || actions(path[path.length - 2]))
        return;
      if (isCollection(node) && JSON.stringify(node.toJSON()).length <= 60) {
        node.flow = true;
        return visit.SKIP;
      }
    },
  });
  return doc.toString({ lineWidth: 0 }).split('\n').map(unpadSeqs).join('\n');
}

/** The files the answers make: the RuleSet, its first rule, and the TaskSpec when new. */
export function wizardFiles(w: WizardInput): WizardFile[] {
  const rules: Record<string, unknown> = { refs: [w.rule.name] };
  if (w.packs.length)
    rules.selector = {
      matchExpressions: [{ key: 'pack', operator: 'In', values: w.packs }],
    };
  const ruleSet = {
    kind: 'RuleSet',
    metadata: { name: w.ruleSet },
    spec: {
      providerSelector: { matchLabels: w.providerLabels },
      scope: { repos: w.repos },
      rules,
      ...(w.order ? { order: w.order } : {}),
    },
  };
  const rule = {
    kind: 'Rule',
    metadata: { name: w.rule.name, labels: { pack: w.ruleSet } },
    spec: {
      on: w.rule.on,
      ...(w.rule.where.trim() ? { where: w.rule.where.trim() } : {}),
      phase: 'act',
      actions: [
        { dispatch: { taskSpec: w.rule.taskSpec, queue: w.rule.queue } },
      ],
    },
  };
  const files: WizardFile[] = [
    {
      path: `rulesets/${w.ruleSet}.yaml`,
      yaml: `# The ${w.ruleSet} pipeline: what it does, and why.\n${toYaml(ruleSet)}`,
    },
    {
      path: `rules/${w.ruleSet}/${w.rule.name}.yaml`,
      yaml: `# What this rule does, and why.\n${toYaml(rule)}`,
    },
  ];
  if (w.newTaskSpec) {
    const { basedOn, description, environmentRef } = w.newTaskSpec;
    const spec = JSON.parse(
      JSON.stringify(basedOn.spec),
    ) as typeof basedOn.spec; // the store's objects are proxies
    if (description) spec.description = description;
    if (environmentRef) {
      spec.workspace = { ...(spec.workspace ?? {}), environmentRef };
      delete spec.workspace.environment;
    }
    const ts = { kind: 'TaskSpec', metadata: { name: w.rule.taskSpec }, spec };
    files.push({
      path: `taskspecs/${w.rule.taskSpec}.yaml`,
      yaml: `# Based on ${basedOn.metadata.name}: change what this task does.\n${toYaml(ts)}`,
    });
  }
  return files;
}

/** The kind of provider object an event type is about, as the catalog's fixtures name it. */
function objectKind(type: string): string {
  return type.startsWith('pr.') ? 'pr' : 'issue';
}

/**
 * A starter fixture case for the first rule: an event on the first literal repo, and the work
 * item it opens (its object linked, no state). `factory rules test --update` writes its
 * expected.json from them.
 */
export function starterFixture(w: WizardInput): {
  dir: string;
  event: Schemas['Event'];
  workItem: Record<string, unknown>;
} {
  const repo = w.repos.find((r) => !r.includes('*')) ?? 'owner/repo';
  const type = w.rule.on[0] ?? 'issue.opened';
  const object = {
    provider: w.provider,
    kind: objectKind(type),
    ref: `${repo}#1`,
  };
  return {
    dir: `testdata/${w.ruleSet}-${w.rule.name}`,
    event: {
      kind: 'Event',
      id: 'gh-1/0',
      source: w.provider,
      type,
      time: '2026-01-01T00:00:00Z',
      data: {
        provider: w.provider,
        actor: { id: `${w.provider}:someone`, tier: 'maintainer' },
        object,
      },
    } as Schemas['Event'],
    workItem: {
      id: `wi-${w.rule.name}`,
      links: [{ ...object, primary: true }],
    },
  };
}
