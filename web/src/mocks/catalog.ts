import { http, HttpResponse, type HttpHandler } from 'msw';
import { parseAllDocuments, stringify } from 'yaml';
import { API_BASE, type Schemas } from '@/api/client';
import { examples } from './examples';
import { poolViews, queueViews } from './pools';
import { workItemDetails } from './workitems';

type CatalogObject = Schemas['CatalogObject'];
type Rule = Schemas['Rule'];
type ProviderView = Schemas['ProviderView'];

// The contract's own examples: the summary, the github-public provider and the triage TaskSpec.
const exampleSummary = examples.get('getCatalog') as Schemas['CatalogSummary'];
const exampleProvider = (
  examples.get('listProviders') as Schemas['ProviderList']
).items[0]!;
const triage = examples.get('getCatalogObject') as Schemas['TaskSpec'];

function rule(
  name: string,
  labels: Record<string, string>,
  spec: Schemas['RuleSpec'],
): Rule {
  return { kind: 'Rule', metadata: { name, labels }, spec };
}

const github = { matchLabels: { family: 'github' } };

/** The rules: two intake rules, a merge rule, and the api RuleSet's two. */
export const rules: readonly Rule[] = [
  rule(
    'triage-outside-issues',
    { pack: 'intake' },
    {
      providerSelector: github,
      on: ['issue.opened'],
      where: "actor.tier != 'maintainer' && !actor.isBot",
      params: { queue: 'triage', harness: 'codex' },
      actions: [
        {
          dispatch: {
            taskSpec: 'triage',
            queue: '{{ params.queue }}',
            context: ['event.object'],
          },
        },
        { set: { triage: 'running' } },
      ],
      priority: 50,
    },
  ),
  rule(
    'triage-maintainer-issues',
    { pack: 'intake' },
    {
      providerSelector: github,
      on: ['issue.opened'],
      where: "actor.tier == 'maintainer'",
      actions: [{ set: { triage: 'skipped' } }],
    },
  ),
  rule(
    'merge-approved',
    { pack: 'merge' },
    {
      providerSelector: github,
      on: ['pr.review.submitted'],
      where: "event.data.facts.state == 'approved'",
      params: { mergeMethod: 'squash', minApprovals: 1 },
      actions: [{ effect: { op: 'pr.merge' } }],
      final: true,
    },
  ),
  rule(
    'implement-review-feedback',
    {
      pack: 'review',
      // A long label and a long where must stay inside their boxes.
      owner:
        'compliance-framework.platform-maintainers.release-engineering.oscal-tooling-working-group',
    },
    {
      providerSelector: github,
      on: ['pr.review.submitted'],
      where:
        "item.count('implement') < params.maxRounds && event.data.facts['review.state'] == 'changes_requested' && !event.data.actor.isBot && event.data.object.ref.startsWith('compliance-framework/')",
      params: { maxRounds: 3 },
      actions: [{ dispatch: { taskSpec: 'implement', queue: 'default' } }],
    },
  ),
  rule(
    'review-factory-prs',
    { pack: 'review' },
    {
      providerSelector: github,
      on: ['pr.opened', 'pr.updated'],
      actions: [{ dispatch: { taskSpec: 'review', queue: 'review' } }],
    },
  ),
];

/**
 * The docs RuleSet selects the intake pack minus the maintainer rule, plus merge-approved by ref,
 * with a default and an override, its state keys and values, and one inline rule. ccf-base is
 * the base RuleSet: the shared gate, on the repos its scope lists (as the real one does, so a
 * new repo needs adding there). The api RuleSet picks
 * its two by ref.
 */
export const ruleSets: readonly Schemas['RuleSet'][] = [
  {
    kind: 'RuleSet',
    metadata: { name: 'docs' },
    spec: {
      providerSelector: { matchLabels: { family: 'github' } },
      scope: { repos: ['compliance-framework/docs'] },
      rules: {
        refs: ['merge-approved'],
        selector: { matchLabels: { pack: 'intake' } },
        exclude: ['triage-maintainer-issues'],
      },
      defaults: { harness: 'claude-code', minApprovals: 2 },
      overrides: { 'merge-approved': { mergeMethod: 'rebase' } },
      stateKeys: ['triage', 'plan'],
      stateValues: { triage: ['running', 'skipped', 'done'] },
      inlineRules: [
        {
          metadata: { name: 'label-docs' },
          spec: {
            on: ['issue.opened'],
            providerSelector: github,
            actions: [
              {
                effect: { op: 'label.add', labels: ['area/docs'] },
              },
            ],
          },
        },
      ],
    },
  },
  {
    kind: 'RuleSet',
    metadata: { name: 'api' },
    spec: {
      providerSelector: {
        matchExpressions: [
          { key: 'network', operator: 'In', values: ['public'] },
        ],
      },
      scope: {
        repos: ['compliance-framework/api', 'compliance-framework/factory'],
      },
      rules: { refs: ['implement-review-feedback', 'review-factory-prs'] },
    },
  },
  {
    kind: 'RuleSet',
    metadata: { name: 'ccf-base' },
    spec: {
      providerSelector: { matchLabels: { family: 'github' } },
      scope: {
        repos: [
          'compliance-framework/docs',
          'compliance-framework/api',
          'compliance-framework/factory',
        ],
      },
      rules: { selector: { matchLabels: { pack: 'shared' } } },
      order: -10,
    },
  },
];

function taskSpec(
  name: string,
  spec: Schemas['TaskSpecSpec'],
): Schemas['TaskSpec'] {
  return { kind: 'TaskSpec', metadata: { name }, spec };
}

export const taskSpecs: readonly Schemas['TaskSpec'][] = [
  triage,
  taskSpec('implement', {
    description: 'Address review feedback on a pull request.',
    inputs: {
      mode: { type: 'string', enum: ['new', 'address-review'], default: 'new' },
      issue: { type: 'string' },
      base: { type: 'string', default: 'main' },
    },
    instructions: { template: 'prompts/implement.md.tmpl', headless: true },
    skills: [
      { source: 'ccf-skills', ref: 'v0.9.0', use: ['lisa', 'docs-style'] },
    ],
    harness: {
      default: { name: 'claude-code', config: { model: 'claude-sonnet-5-*' } },
    },
    workspace: {
      repos: [{ ref: "=task.target.repo + '@' + inputs.base", mode: 'rw' }],
      environment: {
        setup: 'corepack enable\nyarn install --immutable\n',
        exposes: { FACTORY_STACK_URL: 'http://localhost:8000' },
      },
    },
    identity: 'author',
    permissions: { contents: 'write', pull_requests: 'write' },
    effects: { allow: ['push-branch', 'pr.comment'] },
    limits: { maxTurns: 120, maxWallClock: '1h', cpus: 4, memory: '8Gi' },
    output: {
      schema: 'schemas/results/implement.json',
      outcomes: ['pr-opened', 'pr-updated', 'blocked'],
    },
  }),
  taskSpec('review', {
    description: 'Review a pull request against the CCF rule catalog.',
    effects: { allow: ['review.comment'] },
  }),
];

/** github-public (the example), a degraded enterprise instance and Slack. */
export const providerViews: readonly ProviderView[] = [
  exampleProvider,
  {
    provider: {
      kind: 'Provider',
      metadata: {
        name: 'github-enterprise',
        labels: { family: 'github', network: 'enterprise' },
      },
      spec: {
        type: 'github',
        github: {
          ...exampleProvider.provider.spec.github!,
          apiURL: 'https://ghe.example.com/api/v3',
        },
        scope: { orgs: ['platform'] },
      },
    },
    health: {
      status: 'degraded',
      message: 'rate limited until 12:30 UTC',
      checkedAt: '2026-10-19T11:58:00Z',
    },
  },
  {
    provider: {
      kind: 'Provider',
      metadata: { name: 'slack-ccf', labels: { family: 'slack' } },
      spec: {
        type: 'slack',
        slack: {
          mode: 'socket',
          appTokenRef: { name: 'slack-ccf', key: 'app-token' },
          botTokenRef: { name: 'slack-ccf', key: 'bot-token' },
        },
      },
    },
    health: { status: 'ok', checkedAt: '2026-10-19T11:59:30Z' },
  },
];

const groups: readonly Schemas['Group'][] = [
  {
    kind: 'Group',
    metadata: { name: 'maintainers' },
    spec: {
      members: [
        {
          provider: 'github-public',
          orgRole: { org: 'compliance-framework', role: 'admin' },
        },
      ],
    },
  },
  {
    kind: 'Group',
    metadata: { name: 'readers' },
    spec: {
      members: [
        {
          provider: 'github-public',
          orgRole: { org: 'compliance-framework', role: 'member' },
        },
      ],
    },
  },
];

const templates: readonly Schemas['Template'][] = [
  {
    kind: 'Template',
    metadata: { name: 'needs-human' },
    spec: {
      bodies: {
        github:
          '🙋 The factory needs a person here.\n\n- **What blocked:** the `{{ .run.spec }}` run ended `{{ .run.outcome }}`{{ with .run.result.summary }}: {{ . }}{{ end }}\n- **Last run:** [{{ .run.id }}]({{ .links.ui }})\n',
        slack: { blocks: 'templates/needs-human.blocks.json' },
      },
    },
  },
];

const environments: readonly Schemas['Environment'][] = [
  {
    kind: 'Environment',
    metadata: { name: 'local-dev-slate' },
    spec: {
      versions: { from: 'inputs', input: 'versions' },
      up: 'cd /work/ro/local-dev\nmake demo-up-slate\n',
      exposes: { FACTORY_STACK_URL: 'http://localhost:8000' },
      ready: { http: ['http://localhost:8000/'], timeout: '20m' },
    },
  },
];

/** Every object of the mock catalog, by kind and name. */
export const catalogObjects: readonly CatalogObject[] = [
  ...providerViews.map((v) => v.provider),
  ...groups,
  ...templates,
  ...ruleSets,
  ...rules,
  ...taskSpecs,
  ...environments,
  ...queueViews.map((v) => v.queue),
  ...poolViews.map((v) => v.pool),
];

const DIRS: Record<CatalogObject['kind'], string> = {
  Provider: 'providers',
  Group: 'groups',
  Template: 'templates',
  RuleSet: 'rulesets',
  Rule: 'rules',
  TaskSpec: 'taskspecs',
  Environment: 'environments',
  Queue: 'queues',
  Pool: 'pools',
};

/** The file a mock object is written in: rules/<pack>/<name>.yaml, <kind dir>/<name>.yaml. */
export function objectFile(o: CatalogObject): string {
  const pack = o.kind === 'Rule' ? o.metadata.labels?.pack : undefined;
  return `${DIRS[o.kind]}/${pack ? `${pack}/` : ''}${o.metadata.name}.yaml`;
}

/** A mock object's file as written: a comment saying why, then the object. */
export function objectSource(o: CatalogObject): string {
  return `# ${o.kind} ${o.metadata.name}: why it exists goes here.\n${stringify(o, { lineWidth: 0 })}`;
}

/** The example's summary, listing every mock object and its file. */
export const catalogSummary: Schemas['CatalogSummary'] = {
  ...exampleSummary,
  objects: catalogObjects.map((o) => ({
    kind: o.kind,
    name: o.metadata.name,
    ...(o.metadata.labels ? { labels: o.metadata.labels } : {}),
    file: objectFile(o),
    line: 2,
  })),
};

/**
 * The contract's example pipelines (the docs-epic pack, as a dispatcher reads it), with what an
 * overlapping catalog adds: closed-gate borrowed from a base RuleSet (`from`), and another flow
 * evaluated on the same repo, collapsed to one entry (`alsoEvaluated`).
 */
export const catalogPipelines = ((): Schemas['CatalogPipelineList'] => {
  const list = structuredClone(
    examples.get('listCatalogPipelines') as Schemas['CatalogPipelineList'],
  );
  const p = list.items[0];
  if (p) {
    p.rules = p.rules.map((r) =>
      r.name === 'closed-gate' ? { ...r, from: 'ccf-base' } : r,
    );
    p.alsoEvaluated = [{ ruleSet: 'poc-docs-human-review', rules: 2 }];
    // The base RuleSet's own pipeline: its gate, every flow's.
    const gate = p.rules.find((r) => r.name === 'closed-gate');
    if (gate) {
      const own = { ...gate };
      delete own.from;
      list.items.push({
        ruleSet: 'ccf-base',
        file: 'rulesets/ccf-base.yaml',
        events: ['*'],
        rules: [own],
        taskSpecs: [],
        edges: [
          {
            from: 'event:*',
            to: 'rule:closed-gate',
            kind: 'trigger',
            label: '*',
          },
        ],
        state: [],
      });
    }
  }
  return list;
})();

type DraftDiagnostic = Schemas['CatalogDiagnostic'];

/**
 * A mock validation of the drafts: a YAML error is CAT003, a dispatch of a TaskSpec the mock
 * catalog lacks CAT200 on its field; otherwise valid, with the example pipelines, a drafted
 * rule added to the first one (so the editor shows where it lands).
 */
export function validateDrafts(
  docs: Schemas['CatalogDraft'][],
): Schemas['CatalogValidation'] {
  const diagnostics: DraftDiagnostic[] = [];
  const pipelines = structuredClone(catalogPipelines.items);
  // A draft RuleSet is a pipeline of its own, holding the draft rules it names; a draft
  // TaskSpec can be dispatched.
  const drafted = docs.flatMap((d) => {
    const all = parseAllDocuments(d.yaml);
    return (Array.isArray(all) ? all : [])
      .filter((x) => !x.errors.length)
      .map((x) => x.toJS() as CatalogObject | null);
  });
  const draftSpecs = drafted.flatMap((o) =>
    o?.kind === 'TaskSpec' ? [o.metadata.name] : [],
  );
  for (const o of drafted)
    if (
      o?.kind === 'RuleSet' &&
      !pipelines.some((p) => p.ruleSet === o.metadata.name)
    )
      pipelines.push({
        ruleSet: o.metadata.name,
        events: [],
        rules: [],
        taskSpecs: [],
        edges: [],
        state: [],
      });
  const pipelineOf = (rule: string) =>
    pipelines.find((p) =>
      drafted.some(
        (o) =>
          o?.kind === 'RuleSet' &&
          o.metadata.name === p.ruleSet &&
          o.spec.rules?.refs?.includes(rule),
      ),
    ) ?? pipelines[0];
  for (const d of docs) {
    const parsed = parseAllDocuments(d.yaml);
    for (const doc of Array.isArray(parsed) ? parsed : []) {
      const err = doc.errors[0];
      if (err) {
        diagnostics.push({
          code: 'CAT003',
          severity: 'error',
          message: err.message.split('\n')[0]!,
          file: d.path,
          line: err.linePos?.[0]?.line,
        });
        continue;
      }
      const o = doc.toJS() as CatalogObject | null;
      if (o?.kind !== 'Rule') continue;
      // As validate's selection phase: a rule on provider events names its provider family.
      const providerEvents = (o.spec.on ?? []).some(
        (e) => e !== '*' && !e.startsWith('factory.'),
      );
      if (providerEvents && !o.spec.providerSelector)
        diagnostics.push({
          code: 'CAT302',
          severity: 'error',
          message:
            'spec.on: provider event types need a providerSelector (only factory.*-only rules may omit it)',
          file: d.path,
          field: 'spec.on',
          object: { kind: 'Rule', name: o.metadata.name },
        });
      o.spec.actions?.forEach((a, i) => {
        const spec = a.dispatch?.taskSpec;
        if (
          spec &&
          !taskSpecs.some((t) => t.metadata.name === spec) &&
          !draftSpecs.includes(spec)
        ) {
          diagnostics.push({
            code: 'CAT200',
            severity: 'error',
            message: `spec.actions[${i}].dispatch.taskSpec: TaskSpec "${spec}" does not exist`,
            file: d.path,
            field: `spec.actions[${i}].dispatch.taskSpec`,
            object: { kind: 'Rule', name: o.metadata.name },
          });
        }
      });
      const p = pipelineOf(o.metadata.name);
      if (!p || p.rules.some((r) => r.name === o.metadata.name)) continue;
      p.rules.push({
        name: o.metadata.name,
        file: d.path,
        on: o.spec.on ?? [],
        where: o.spec.where,
        phase: o.spec.phase ?? 'act',
        priority: o.spec.priority ?? 0,
        final: !!o.spec.final,
        gate: !!o.spec.final && !o.spec.actions?.length,
        actions: (o.spec.actions ?? []).map((a) => {
          const [type, body] = Object.entries(a)[0] ?? ['unknown', {}];
          const spec = (body as { taskSpec?: string }).taskSpec;
          return { type, summary: spec ? `${type} ${spec}` : type };
        }),
      });
      for (const a of o.spec.actions ?? []) {
        const spec = a.dispatch?.taskSpec;
        if (!spec) continue;
        if (!p.taskSpecs.some((t) => t.name === spec))
          p.taskSpecs.push({ name: spec, outcomes: [] });
        p.edges.push({
          from: `rule:${o.metadata.name}`,
          to: `taskspec:${spec}`,
          kind: 'dispatch',
          label: 'dispatch',
        });
      }
      for (const e of o.spec.on ?? []) {
        if (!p.events.includes(e)) p.events.push(e);
        p.edges.push({
          from: `event:${e}`,
          to: `rule:${o.metadata.name}`,
          kind: 'trigger',
          label: e,
        });
      }
    }
  }
  const errors = diagnostics.filter((x) => x.severity === 'error').length;
  return {
    sha: catalogSummary.sha,
    valid: errors === 0,
    errors,
    warnings: diagnostics.length - errors,
    diagnostics,
    pipelines: errors ? [] : pipelines,
  };
}

const exampleFile = examples.get('getCatalogFile') as Schemas['CatalogFile'];

async function digest(text: string): Promise<string> {
  const sum = await crypto.subtle.digest(
    'SHA-256',
    new TextEncoder().encode(text),
  );
  return `sha256:${[...new Uint8Array(sum)].map((b) => b.toString(16).padStart(2, '0')).join('')}`;
}

/** The mock catalog's files: the example's triage prompt, an implement prompt and two schemas. */
export const catalogFiles: readonly Omit<Schemas['CatalogFile'], 'digest'>[] = [
  exampleFile,
  {
    path: 'prompts/implement.md.tmpl',
    kind: 'prompt',
    content: [
      '{{- /* implement: one issue as a PR, or the review fixes on one. */ -}}',
      '# Task: {{ .task.spec }} for {{ .task.target.repo }}',
      '',
      '## Goal',
      '',
      '{{ if eq .inputs.mode "new" -}}',
      'Implement {{ with .inputs.issue }}{{ printf "%q" . }}{{ else }}(none given){{ end }} on a new branch.',
      '{{- else -}}',
      'Address every unresolved review thread on the pull request, and push the fixes.',
      '{{- end }}',
      '',
      '## Inputs',
      '',
      '- mode: {{ printf "%q" .inputs.mode }}',
      '- base: {{ printf "%q" .inputs.base }}',
      '',
    ].join('\n'),
  },
  {
    path: 'schemas/results/implement.json',
    kind: 'schema',
    content: `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "allOf": [{ "$ref": "https://factory.ccf.dev/schemas/v1alpha1/result.schema.json" }],
  "properties": {
    "outcome": { "enum": ["pr-opened", "pr-updated", "blocked"] },
    "data": {
      "type": "object",
      "properties": { "pr": { "type": "string" }, "branch": { "type": "string", "minLength": 1 } }
    }
  }
}
`,
  },
  {
    path: 'schemas/results/triage.json',
    kind: 'schema',
    content: `{
  "$schema": "https://json-schema.org/draft/2020-12/schema",
  "allOf": [{ "$ref": "https://factory.ccf.dev/schemas/v1alpha1/result.schema.json" }],
  "properties": {
    "outcome": { "enum": ["triaged", "needs-info", "duplicate", "not-actionable", "promote"] },
    "data": { "type": "object", "properties": { "labels": { "type": "array", "items": { "type": "string" } } } }
  }
}
`,
  },
];

/** The mock work item whose events the dry-run panel offers first. */
export const recordedWorkItem = workItemDetails[0]!;

function notFound(detail: string): Response {
  return HttpResponse.json<Schemas['Problem']>(
    {
      type: 'about:blank',
      title: 'Not Found',
      status: 404,
      code: 'not-found',
      detail,
    },
    {
      status: 404,
      headers: { 'Content-Type': 'application/problem+json' },
    },
  );
}

function badRequest(detail: string, field: string): Response {
  return HttpResponse.json<Schemas['Problem']>(
    {
      type: 'about:blank',
      title: 'Bad Request',
      status: 400,
      code: 'invalid',
      detail,
      errors: [{ field, message: detail }],
    },
    {
      status: 400,
      headers: { 'Content-Type': 'application/problem+json' },
    },
  );
}

const exampleEvaluation = examples.get(
  'dryRunCatalog',
) as Schemas['Evaluation'];

/**
 * The example evaluation as the drafts would change it, roughly: a drafted Rule whose where
 * differs from the fixture's no longer matches (its decisions go), and one whose first dispatch
 * names another TaskSpec dispatches that one. Enough for "Try it" to show a difference.
 */
function withDrafts(
  evaluation: Schemas['Evaluation'],
  drafts: Schemas['CatalogDraft'][],
  eventType: string,
): Schemas['Evaluation'] {
  let out = structuredClone(evaluation);
  for (const d of drafts) {
    for (const doc of parseAllDocuments(d.yaml)) {
      const draft = doc.toJS() as Rule | null;
      const fixture = rules.find(
        (r) => r.metadata.name === draft?.metadata?.name,
      );
      if (draft?.kind === 'Rule' && !fixture) {
        // A new rule on the event's type dispatches its first dispatch.
        const d = draft.spec?.actions?.find((a) => a.dispatch)?.dispatch;
        const rs = drafts
          .flatMap((x) => parseAllDocuments(x.yaml))
          .map((x) => x.toJS() as Schemas['RuleSet'] | null)
          .find((x) => x?.kind === 'RuleSet');
        if (
          d &&
          (draft.spec?.on as string[] | undefined)?.includes(eventType)
        ) {
          const ruleSet = rs?.metadata.name ?? 'docs';
          out.matches.push({
            ruleSet,
            rule: draft.metadata.name,
            result: 'matched',
          });
          out.decisions.push({
            ruleSet,
            rule: draft.metadata.name,
            action: { type: 'dispatch', taskSpec: d.taskSpec, queue: d.queue },
            rail: { verdict: 'Allowed' },
          } as Schemas['EvaluationDecision']);
        }
        continue;
      }
      if (draft?.kind !== 'Rule' || !fixture) continue;
      const name = fixture.metadata.name;
      if ((draft.spec?.where ?? '') !== (fixture.spec.where ?? '')) {
        out = {
          ...out,
          matches: out.matches.map((m) =>
            m.rule === name ? { ...m, result: 'not-matched' } : m,
          ),
          decisions: out.decisions.filter((x) => x.rule !== name),
        };
        continue;
      }
      const spec = draft.spec?.actions?.find((a) => a.dispatch)?.dispatch
        ?.taskSpec;
      for (const x of out.decisions)
        if (x.rule === name && x.action.type === 'dispatch' && spec)
          (x.action as Record<string, unknown>).taskSpec = spec;
    }
  }
  return out;
}

/**
 * `GET /catalog`, `GET /providers`, `GET /catalog/{kind}/{name}` and the catalog files over the
 * fixtures above (404 for an unknown object or file, 400 for a path outside prompts/ and
 * schemas/), and `POST /catalog/dry-run` answering the example Evaluation for the
 * posted event (400 without one). Registered before the example handlers, which they override.
 */
export const catalogHandlers: HttpHandler[] = [
  http.get(`${API_BASE}/catalog`, () =>
    HttpResponse.json<Schemas['CatalogSummary']>(catalogSummary),
  ),
  http.get(`${API_BASE}/providers`, () =>
    HttpResponse.json<Schemas['ProviderList']>({ items: [...providerViews] }),
  ),
  http.post(`${API_BASE}/catalog/dry-run`, async ({ request }) => {
    const body = (await request.json().catch(() => null)) as {
      event?: { id?: unknown; type?: unknown };
      workItem?: unknown;
    } | null;
    const id = body?.event?.id;
    if (typeof id !== 'string' || !id) {
      return badRequest('event.id: required', 'event.id');
    }
    const evaluation: Schemas['Evaluation'] = {
      ...exampleEvaluation,
      event: id,
    };
    if (typeof body?.workItem === 'string' && body.workItem) {
      evaluation.workItem = body.workItem;
    } else {
      delete evaluation.workItem;
    }
    const drafts = (body as { drafts?: Schemas['CatalogDraft'][] } | null)
      ?.drafts;
    return HttpResponse.json<Schemas['Evaluation']>(
      drafts?.length
        ? withDrafts(evaluation, drafts, String(body?.event?.type ?? ''))
        : evaluation,
    );
  }),
  http.get(`${API_BASE}/catalog/files`, () =>
    HttpResponse.json<Schemas['CatalogFileList']>({
      items: catalogFiles
        .map(({ path, kind }) => ({ path, kind }))
        .sort((a, b) => a.path.localeCompare(b.path)),
    }),
  ),
  http.get(`${API_BASE}/catalog/pipelines`, () =>
    HttpResponse.json<Schemas['CatalogPipelineList']>(catalogPipelines),
  ),
  http.post(`${API_BASE}/catalog/validate`, async ({ request }) => {
    const body = (await request.json().catch(() => null)) as {
      documents?: Schemas['CatalogDraft'][];
    } | null;
    const docs = body?.documents ?? [];
    if (!docs.length) return badRequest('1 to 32 drafts', 'documents');
    const bad = docs.findIndex(
      (d) =>
        !/\.ya?ml$/.test(d.path) ||
        /^(prompts|schemas)\//.test(d.path) ||
        d.path.split('/').some((s) => s === '..' || s === 'testdata'),
    );
    if (bad >= 0)
      return badRequest(
        'not a YAML file of catalog objects',
        `documents[${bad}].path`,
      );
    return HttpResponse.json<Schemas['CatalogValidation']>(
      validateDrafts(docs),
    );
  }),
  http.get(`${API_BASE}/catalog/file`, async ({ request }) => {
    const path = new URL(request.url).searchParams.get('path') ?? '';
    const object = catalogObjects.find((o) => objectFile(o) === path);
    if (object) {
      const content = objectSource(object);
      return HttpResponse.json<Schemas['CatalogFile']>({
        path,
        kind: 'object',
        content,
        digest: await digest(content),
      });
    }
    if (!/^(prompts|schemas)\/./.test(path) || path.includes('..')) {
      return badRequest(
        'path must be a file under prompts/ or schemas/',
        'path',
      );
    }
    const file = catalogFiles.find((f) => f.path === path);
    if (!file) return notFound(`no file "${path}" in the catalog`);
    return HttpResponse.json<Schemas['CatalogFile']>({
      ...file,
      digest:
        file === exampleFile ? exampleFile.digest : await digest(file.content),
    });
  }),
  http.get<{ kind: string; name: string }>(
    `${API_BASE}/catalog/:kind/:name`,
    ({ params }) => {
      const object = catalogObjects.find(
        (o) => o.kind === params.kind && o.metadata.name === params.name,
      );
      return object
        ? HttpResponse.json<CatalogObject>(object)
        : notFound(`no ${params.kind} ${params.name} in the catalog`);
    },
  ),
];
