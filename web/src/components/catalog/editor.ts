import {
  isCollection,
  isScalar,
  parse,
  parseAllDocuments,
  stringify,
  type Document,
} from 'yaml';
import type { Schemas } from '@/api/client';

/**
 * The catalog editor's model: a whole catalog file as text, and a form over the common fields of
 * the one object being edited. A form edit changes that field in the parsed document (`yaml`
 * keeps the file's comments and styles); a text edit is kept as typed and only read back into
 * the form. Nothing here talks to the API.
 */

export type EditKind = 'Rule' | 'RuleSet' | 'TaskSpec';

/** How a field is edited: a line, a comma-separated list, a number, a checkbox, CEL, or a YAML block. */
export type FieldType = 'text' | 'list' | 'number' | 'bool' | 'cel' | 'yaml';

export interface Field {
  key: string;
  label: string;
  path: string[];
  type: FieldType;
  hint?: string;
}

const name: Field = {
  key: 'name',
  label: 'Name',
  path: ['metadata', 'name'],
  type: 'text',
};

/** The common fields of each kind, in form order. */
export const FIELDS: Record<EditKind, Field[]> = {
  Rule: [
    name,
    {
      key: 'pack',
      label: 'Pack',
      path: ['metadata', 'labels', 'pack'],
      type: 'text',
      hint: 'RuleSets select rules by this label',
    },
    {
      key: 'on',
      label: 'On',
      path: ['spec', 'on'],
      type: 'list',
      hint: 'event types, comma-separated; * is every event',
    },
    {
      key: 'except',
      label: 'Except',
      path: ['spec', 'except'],
      type: 'list',
      hint: 'only with on: *',
    },
    {
      key: 'where',
      label: 'Where (CEL)',
      path: ['spec', 'where'],
      type: 'cel',
      hint: "e.g. run.spec == 'implement' && run.outcome == 'pr-opened'",
    },
    {
      key: 'priority',
      label: 'Priority',
      path: ['spec', 'priority'],
      type: 'number',
      hint: 'higher runs first',
    },
    {
      key: 'final',
      label: 'Final',
      path: ['spec', 'final'],
      type: 'bool',
      hint: 'stops the rules after it',
    },
    { key: 'params', label: 'Params', path: ['spec', 'params'], type: 'yaml' },
    {
      key: 'actions',
      label: 'Actions',
      path: ['spec', 'actions'],
      type: 'yaml',
      hint: 'dispatch, set, notify, cancel, effect, …',
    },
  ],
  RuleSet: [
    name,
    {
      key: 'repos',
      label: 'Scope: repos',
      path: ['spec', 'scope', 'repos'],
      type: 'list',
      hint: 'globs, comma-separated',
    },
    {
      key: 'scopeExclude',
      label: 'Scope: exclude',
      path: ['spec', 'scope', 'exclude'],
      type: 'list',
    },
    {
      key: 'selector',
      label: 'Rule selector',
      path: ['spec', 'rules', 'selector'],
      type: 'yaml',
    },
    {
      key: 'exclude',
      label: 'Excluded rules',
      path: ['spec', 'rules', 'exclude'],
      type: 'list',
    },
    {
      key: 'defaults',
      label: 'Defaults',
      path: ['spec', 'defaults'],
      type: 'yaml',
      hint: 'params for every selected rule',
    },
    {
      key: 'overrides',
      label: 'Overrides',
      path: ['spec', 'overrides'],
      type: 'yaml',
      hint: 'params by rule name',
    },
    {
      key: 'stateKeys',
      label: 'State keys',
      path: ['spec', 'stateKeys'],
      type: 'list',
    },
    {
      key: 'stateValues',
      label: 'State values',
      path: ['spec', 'stateValues'],
      type: 'yaml',
      hint: 'key: [allowed, values]',
    },
  ],
  TaskSpec: [
    name,
    {
      key: 'description',
      label: 'Description',
      path: ['spec', 'description'],
      type: 'text',
    },
    { key: 'inputs', label: 'Inputs', path: ['spec', 'inputs'], type: 'yaml' },
    {
      key: 'harness',
      label: 'Harness',
      path: ['spec', 'harness'],
      type: 'yaml',
    },
    { key: 'limits', label: 'Limits', path: ['spec', 'limits'], type: 'yaml' },
    {
      key: 'outcomes',
      label: 'Outcomes',
      path: ['spec', 'output', 'outcomes'],
      type: 'list',
    },
  ],
};

/** The form's values, by field key: strings, except a bool field's boolean. */
export type FormValues = Record<string, string | boolean>;

export type Parsed =
  | { ok: true; docs: Document.Parsed[]; index: number }
  | { ok: false; error: string };

/** Output options: no line folding (a long where stays on one line, as written). */
const OUT = { lineWidth: 0 } as const;

function render(docs: Document.Parsed[]): string {
  return docs.map((d) => d.toString(OUT)).join('');
}

const MAX_CELLS = 4_000_000;

/** `[ a, b ]` → `[a, b]` outside quotes: the catalog writes flow sequences unpadded, flow maps padded. */
export function unpadSeqs(line: string): string {
  let out = '';
  let quote = '';
  for (let i = 0; i < line.length; i++) {
    const c = line[i]!;
    if (quote) {
      if (c === quote) quote = '';
    } else if (c === '"' || c === "'") {
      quote = c;
    } else if (c === '#' && (i === 0 || line[i - 1] === ' ')) {
      return out + line.slice(i);
    } else if (c === '[' && line[i + 1] === ' ') {
      out += c;
      i++;
      continue;
    } else if (c === ' ' && line[i + 1] === ']') {
      continue;
    }
    out += c;
  }
  return out;
}

/**
 * The edited file with only the lines the edit changed: `before` and `after` are the file
 * re-serialized without and with the edit, so the lines they share are taken from the original
 * text, as written. When the serializer moved lines about, the serialized file is the answer.
 */
export function mergeLines(
  original: string,
  before: string,
  after: string,
): string {
  const o = original.split('\n');
  const b = before.split('\n');
  const a = after.split('\n');
  const n = b.length;
  const m = a.length;
  // A table past MAX_CELLS (a file of thousands of lines) costs more than the styling saves.
  if (o.length !== n || n * m > MAX_CELLS) return after;
  // Longest common subsequence of b and a, by suffix lengths.
  const lcs = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1));
  for (let i = n - 1; i >= 0; i--)
    for (let j = m - 1; j >= 0; j--)
      lcs[i]![j] =
        b[i] === a[j]
          ? lcs[i + 1]![j + 1]! + 1
          : Math.max(lcs[i + 1]![j]!, lcs[i]![j + 1]!);
  const out: string[] = [];
  let i = 0;
  let j = 0;
  while (i < n || j < m) {
    if (i < n && j < m && b[i] === a[j]) {
      out.push(o[i]!);
      i++;
      j++;
    } else if (j < m && (i >= n || lcs[i]![j + 1]! >= lcs[i + 1]![j]!)) {
      out.push(unpadSeqs(a[j]!));
      j++;
    } else {
      i++;
    }
  }
  return out.join('\n');
}

/**
 * Parses a whole file and finds the object being edited: the document of `kind` named `name`,
 * else the first of `kind`, else the first.
 */
export function parseFile(
  text: string,
  kind: EditKind,
  objName?: string,
): Parsed {
  const parsed = parseAllDocuments(text);
  const docs: Document.Parsed[] = Array.isArray(parsed) ? [...parsed] : [];
  if (!docs.length) return { ok: false, error: 'the file holds no document' };
  for (const d of docs) {
    const e = d.errors[0];
    if (e) {
      const line = e.linePos?.[0]?.line;
      return {
        ok: false,
        error: line ? `line ${line}: ${e.message.split('\n')[0]}` : e.message,
      };
    }
  }
  const of = (d: Document.Parsed) => d.get('kind') === kind;
  let index = docs.findIndex(
    (d) =>
      of(d) &&
      objName !== undefined &&
      d.getIn(['metadata', 'name']) === objName,
  );
  if (index < 0) index = docs.findIndex(of);
  return { ok: true, docs, index: Math.max(index, 0) };
}

/** The form's values for the edited object. */
export function readFields(doc: Document.Parsed, kind: EditKind): FormValues {
  const out: FormValues = {};
  const js: unknown = doc.toJS();
  for (const f of FIELDS[kind]) {
    const v = getIn(js, f.path);
    switch (f.type) {
      case 'bool':
        out[f.key] = v === true;
        break;
      case 'list':
        out[f.key] = Array.isArray(v)
          ? v.map(String).join(', ')
          : v === undefined
            ? ''
            : String(v);
        break;
      case 'yaml':
        out[f.key] = v === undefined ? '' : stringify(v, OUT).trimEnd();
        break;
      default:
        out[f.key] = v === undefined || v === null ? '' : String(v);
    }
  }
  return out;
}

function getIn(v: unknown, path: string[]): unknown {
  let cur = v;
  for (const k of path) {
    if (cur === null || typeof cur !== 'object') return undefined;
    cur = (cur as Record<string, unknown>)[k];
  }
  return cur;
}

/** A form value as the field's YAML value; undefined deletes the field; a string is an error. */
function fieldValue(
  f: Field,
  raw: string | boolean,
): { value: unknown } | { error: string } {
  if (f.type === 'bool') return { value: raw === true ? true : undefined };
  const s = String(raw);
  if (s.trim() === '') return { value: undefined };
  switch (f.type) {
    case 'list':
      return {
        value: s
          .split(',')
          .map((x) => x.trim())
          .filter(Boolean),
      };
    case 'number': {
      const n = Number(s);
      return Number.isFinite(n)
        ? { value: n }
        : { error: `${f.label}: not a number` };
    }
    case 'yaml':
      try {
        return { value: parse(s) };
      } catch (e) {
        return {
          error: `${f.label}: ${e instanceof Error ? e.message.split('\n')[0] : String(e)}`,
        };
      }
    default:
      return { value: s };
  }
}

/**
 * Sets one field of the edited object in the file and returns the whole file. The rest of the
 * file keeps its comments; a changed scalar keeps its style and comments, a changed list or map
 * its flow style and the comments on it.
 */
export function writeField(
  text: string,
  kind: EditKind,
  objName: string | undefined,
  f: Field,
  raw: string | boolean,
): { text: string } | { error: string } {
  const parsed = parseFile(text, kind, objName);
  if (!parsed.ok) return { error: `fix the YAML first: ${parsed.error}` };
  const v = fieldValue(f, raw);
  if ('error' in v) return v;
  const doc = parsed.docs[parsed.index]!;
  if (v.value === undefined) {
    doc.deleteIn(f.path);
  } else {
    const prev = doc.getIn(f.path, true);
    if (isScalar(prev) && !(v.value !== null && typeof v.value === 'object')) {
      prev.value = v.value;
    } else {
      const node = doc.createNode(v.value);
      if (isCollection(prev) && isCollection(node)) {
        node.flow = prev.flow;
        node.comment = prev.comment;
        node.commentBefore = prev.commentBefore;
      }
      doc.setIn(f.path, node);
    }
  }
  const baseline = parseFile(text, kind, objName);
  const before = baseline.ok ? render(baseline.docs) : '';
  return { text: mergeLines(text, before, render(parsed.docs)) };
}

/** The diagnostics about a draft file, by the form field they are about ('' for none). */
export function diagnosticsByField(
  diagnostics: readonly Schemas['CatalogDiagnostic'][],
  path: string,
  kind: EditKind,
): Record<string, Schemas['CatalogDiagnostic'][]> {
  const out: Record<string, Schemas['CatalogDiagnostic'][]> = {};
  for (const d of diagnostics) {
    if (d.file !== path) continue;
    const field = d.field ?? '';
    let best = '';
    let bestLen = 0;
    for (const f of FIELDS[kind]) {
      const p = f.path.join('.');
      if (
        (field === p ||
          field.startsWith(`${p}.`) ||
          field.startsWith(`${p}[`)) &&
        p.length > bestLen
      ) {
        best = f.key;
        bestLen = p.length;
      }
    }
    (out[best] ??= []).push(d);
  }
  return out;
}

/** A new rule's file: the fields a rule needs, with a comment to say why it exists. */
export function newRuleText(pack: string): string {
  return [
    '# What this rule does, and why.',
    'kind: Rule',
    `metadata: { name: new-rule, labels: { pack: ${pack || 'my-pack'} } }`,
    'spec:',
    '  on: [factory.run.completed]',
    `  where: "run.spec == 'implement' && run.outcome == 'pr-opened'"`,
    '  actions: []',
    '',
  ].join('\n');
}

/** Where a new rule's file goes: rules/<pack>/<name>.yaml. */
export function newRulePath(pack: string, ruleName: string): string {
  return `rules/${pack || 'my-pack'}/${ruleName || 'new-rule'}.yaml`;
}
