import {
  Document,
  isCollection,
  isPair,
  isScalar,
  isSeq,
  parseAllDocuments,
  Scalar,
  visit,
} from 'yaml';
import type { Schemas } from '@/api/client';
import { unpadSeqs } from './editor';

/**
 * The new-pipeline wizard's model: the base RuleSets that already cover the new pipeline's
 * repos (their rules apply first, by order), the files the wizard's answers make (a RuleSet, its
 * first rule, and a TaskSpec when it is new, and the base RuleSet's file with the repos added
 * to its scope when it doesn't cover them yet), and a starter fixture. Nothing here talks to
 * the API, and nothing is written: the files are drafts to validate and copy.
 */

export interface WizardInput {
  provider: string;
  /**
   * The Provider's labels: the RuleSet's providerSelector, and the rule's family (a rule
   * names the provider family it is written for, as the catalog's rules do).
   */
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
  /** The base RuleSet's file with the repos added to its scope (addRepos), to copy too. */
  baseEdit?: WizardFile;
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
 * The gated RuleSets (a base: their own rules include a gate) whose scope doesn't cover all
 * the repos yet, with the repos each misses. A repo a base doesn't cover gets no gate
 * (CAT1201) until the base's scope names it.
 */
export function uncoveredBases(
  ruleSets: Schemas['RuleSet'][],
  pipelines: Schemas['CatalogPipeline'][],
  repos: string[],
): { name: string; missing: string[] }[] {
  const literal = repos.filter((r) => r && !r.includes('*'));
  return ruleSets
    .filter((rs) =>
      pipelines.some(
        (p) =>
          p.ruleSet === rs.metadata.name &&
          p.rules.some((r) => !r.from && r.gate),
      ),
    )
    .map((rs) => ({
      name: rs.metadata.name,
      missing: literal.filter((r) => !covers(rs, r)),
    }))
    .filter((b) => b.missing.length)
    .sort((a, b) => a.name.localeCompare(b.name));
}

/**
 * A RuleSet's file with repos appended to its spec.scope.repos, splicing only the new items
 * into the text so its comments, the items' trailing ones included, stay as written. Null
 * when the file has no such list (no scope.repos covers every repo), or the splice doesn't
 * read back as the list plus the repos.
 */
export function addRepos(
  text: string,
  ruleSet: string,
  repos: string[],
): string | null {
  const docs = parseAllDocuments(text);
  if (!Array.isArray(docs) || docs.some((d) => d.errors.length)) return null;
  const doc = docs.find(
    (d) =>
      d.get('kind') === 'RuleSet' && d.getIn(['metadata', 'name']) === ruleSet,
  );
  const seq = doc?.getIn(['spec', 'scope', 'repos'], true);
  if (!isSeq(seq) || !seq.items.length || !seq.range) return null;
  const last = seq.items[seq.items.length - 1];
  if (!isScalar(last) || !last.range) return null;
  const quote = (r: string) =>
    last.type === Scalar.QUOTE_DOUBLE ? JSON.stringify(r) : r;
  let out: string;
  if (seq.flow) {
    const close = text.lastIndexOf(']', seq.range[1]);
    const add = repos.map((r) => `, ${quote(r)}`).join('');
    out = text.slice(0, close) + add + text.slice(close);
  } else {
    const lineStart = text.lastIndexOf('\n', last.range[0]) + 1;
    const dash = text.slice(lineStart, last.range[0]); // "      - "
    const nl = text.indexOf('\n', last.range[1]);
    const at = nl < 0 ? text.length : nl;
    const add = repos.map((r) => `\n${dash}${quote(r)}`).join('');
    out = text.slice(0, at) + add + text.slice(at);
  }
  const back = parseAllDocuments(out);
  const want = [...(seq.toJSON() as string[]), ...repos];
  const got = Array.isArray(back)
    ? back
        .find(
          (d) =>
            d.get('kind') === 'RuleSet' &&
            d.getIn(['metadata', 'name']) === ruleSet,
        )
        ?.getIn(['spec', 'scope', 'repos'])
    : undefined;
  return JSON.stringify(
    (got as { toJSON(): unknown } | undefined)?.toJSON(),
  ) === JSON.stringify(want)
    ? out
    : null;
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
  const family = w.providerLabels.family;
  const rule = {
    kind: 'Rule',
    metadata: { name: w.rule.name, labels: { pack: w.ruleSet } },
    spec: {
      // The provider family the rule is written for: a rule on provider events needs one
      // (CAT302); the RuleSet binds the instances.
      providerSelector: {
        matchLabels: family ? { family } : w.providerLabels,
      },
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
  if (w.baseEdit) files.push(w.baseEdit);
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
