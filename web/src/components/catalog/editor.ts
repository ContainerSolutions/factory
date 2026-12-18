import {
  isCollection,
  isMap,
  isNode,
  isScalar,
  parseAllDocuments,
  parseDocument,
  stringify,
  type Document,
  type Node,
  type Pair,
} from 'yaml';
import type { Schemas } from '@/api/client';
import type { PickKind } from './pickers';

/**
 * The catalog editor's model: a whole catalog file as text, and a form over the common fields of
 * the one object being edited. A form edit changes that field in the parsed document (`yaml`
 * keeps the file's comments and styles); a text edit is kept as typed and only read back into
 * the form. Nothing here talks to the API.
 */

export type EditKind = 'Rule' | 'RuleSet' | 'TaskSpec';

/**
 * How a field is edited: a line, a comma-separated list, a number, a checkbox, one of its
 * `options` (none deletes it), CEL, or a YAML block.
 */
export type FieldType =
  | 'text'
  | 'list'
  | 'number'
  | 'bool'
  | 'choice'
  | 'cel'
  | 'yaml';

export interface Field {
  key: string;
  label: string;
  path: string[];
  type: FieldType;
  hint?: string;
  /** A choice field's values. */
  options?: string[];
  /** What a field that names other objects names: it gets a picker (free text stays allowed). */
  pick?: PickKind;
  /** A YAML-block field edited as rows (with an "Edit as YAML" toggle): which builder. */
  builder?:
    | 'selector'
    | 'map'
    | 'actions'
    | 'overrides'
    | 'stateValues'
    | 'typed';
  /** A typed builder's field is a map of objects (TaskSpec inputs): one block per entry. */
  each?: boolean;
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
      key: 'ruleSet',
      label: 'RuleSet',
      path: ['spec', 'ruleSet'],
      type: 'text',
      hint: 'only to tie the rule to one RuleSet',
      pick: 'RuleSet',
    },
    {
      key: 'on',
      label: 'On',
      path: ['spec', 'on'],
      type: 'list',
      hint: 'event types, comma-separated; * is every event',
      pick: 'event',
    },
    {
      key: 'except',
      label: 'Except',
      path: ['spec', 'except'],
      type: 'list',
      hint: 'only with on: *',
      pick: 'event',
    },
    {
      key: 'where',
      label: 'Where (CEL)',
      path: ['spec', 'where'],
      type: 'cel',
      hint: "e.g. run.spec == 'implement' && run.outcome == 'pr-opened'",
    },
    {
      key: 'phase',
      label: 'Phase',
      path: ['spec', 'phase'],
      type: 'choice',
      options: ['gate', 'record', 'act', 'notify'],
      hint: 'gate, then record, act and notify; none is read from the priority',
    },
    {
      key: 'priority',
      label: 'Priority',
      path: ['spec', 'priority'],
      type: 'number',
      hint: "higher runs first; empty is the phase's default",
    },
    {
      key: 'final',
      label: 'Final',
      path: ['spec', 'final'],
      type: 'bool',
      hint: 'stops the rules after it',
    },
    {
      key: 'params',
      label: 'Params',
      path: ['spec', 'params'],
      type: 'yaml',
      builder: 'map',
    },
    {
      key: 'actions',
      label: 'Actions',
      path: ['spec', 'actions'],
      type: 'yaml',
      hint: 'dispatch, set, notify, cancel, effect, …',
      builder: 'actions',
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
      key: 'refs',
      label: 'Rules by name',
      path: ['spec', 'rules', 'refs'],
      type: 'list',
      pick: 'Rule',
    },
    {
      key: 'selector',
      label: 'Rule selector',
      path: ['spec', 'rules', 'selector'],
      type: 'yaml',
      hint: 'rules by their labels',
      builder: 'selector',
    },
    {
      key: 'exclude',
      label: 'Excluded rules',
      path: ['spec', 'rules', 'exclude'],
      type: 'list',
      pick: 'Rule',
    },
    {
      key: 'defaults',
      label: 'Defaults',
      path: ['spec', 'defaults'],
      type: 'yaml',
      hint: 'params for every selected rule',
      builder: 'map',
    },
    {
      key: 'overrides',
      label: 'Overrides',
      path: ['spec', 'overrides'],
      type: 'yaml',
      hint: 'params by rule name',
      builder: 'overrides',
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
      builder: 'stateValues',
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
    {
      key: 'inputs',
      label: 'Inputs',
      path: ['spec', 'inputs'],
      type: 'yaml',
      builder: 'typed',
      each: true,
    },
    {
      key: 'harness',
      label: 'Harness',
      path: ['spec', 'harness'],
      type: 'yaml',
      builder: 'typed',
    },
    {
      key: 'environmentRef',
      label: 'Environment',
      path: ['spec', 'workspace', 'environmentRef'],
      type: 'text',
      hint: 'a shared Environment, instead of workspace.environment',
      pick: 'Environment',
    },
    {
      key: 'limits',
      label: 'Limits',
      path: ['spec', 'limits'],
      type: 'yaml',
      builder: 'typed',
    },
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

/** The column of offset i in text. */
function column(text: string, i: number): number {
  return i - (text.lastIndexOf('\n', i - 1) + 1);
}

/** Moves every line of s but the first by delta columns (a negative delta drops spaces). */
function reindent(s: string, delta: number): string {
  if (delta === 0) return s;
  return s
    .split('\n')
    .map((l, i) => {
      if (i === 0 || l === '') return l;
      if (delta > 0) return ' '.repeat(delta) + l;
      const lead = l.length - l.trimStart().length;
      return l.slice(Math.min(lead, -delta));
    })
    .join('\n');
}

/**
 * A YAML-block field's text as the file writes it, comments included: the node's source
 * outdented to column 0, when it reads back as the same value; else the value re-serialized.
 */
function sourceText(
  node: unknown,
  value: unknown,
  text: string | undefined,
): string {
  if (text !== undefined && isCollection(node) && node.range) {
    const [start, end] = node.range;
    const src = reindent(
      text.slice(start, end),
      -column(text, start),
    ).trimEnd();
    const d = parseDocument(src);
    if (!d.errors.length && sameJS(d.toJS(), value)) return src;
  }
  return stringify(value, OUT).trimEnd();
}

/**
 * The form's values for the edited object. With the file's text, a YAML-block field shows the
 * block as written, its comments included.
 */
export function readFields(
  doc: Document.Parsed,
  kind: EditKind,
  text?: string,
): FormValues {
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
        out[f.key] =
          v === undefined ? '' : sourceText(doc.getIn(f.path, true), v, text);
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

/**
 * A form value as the field's YAML value (a YAML-block field's as the parsed node, with its
 * comments); undefined deletes the field; a string is an error.
 */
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
    case 'yaml': {
      const d = parseDocument(s);
      const e = d.errors[0];
      if (e) return { error: `${f.label}: ${e.message.split('\n')[0]}` };
      return { value: d.contents };
    }
    default:
      return { value: s };
  }
}

/** Deep equality of two lists of plain values (toJS), map key order aside. */
function sameJS(a: unknown, b: unknown): boolean {
  if (a === b) return true;
  if (typeof a !== typeof b || a === null || b === null) return false;
  if (Array.isArray(a) || Array.isArray(b)) {
    if (!Array.isArray(a) || !Array.isArray(b) || a.length !== b.length)
      return false;
    return a.every((x, i) => sameJS(x, b[i]));
  }
  if (a instanceof Map || b instanceof Map) return false;
  if (typeof a === 'object') {
    const ka = Object.keys(a as object);
    const kb = Object.keys(b as object);
    if (ka.length !== kb.length) return false;
    return ka.every(
      (k) =>
        Object.prototype.hasOwnProperty.call(b, k) &&
        sameJS(
          (a as Record<string, unknown>)[k],
          (b as Record<string, unknown>)[k],
        ),
    );
  }
  return Number.isNaN(a) && Number.isNaN(b);
}

/** Whether text parses with no error into documents equal to want. */
function reads(text: string, want: unknown[]): boolean {
  const docs = parseAllDocuments(text);
  if (!Array.isArray(docs) || docs.some((d) => d.errors.length)) return false;
  return sameJS(
    docs.map((d) => d.toJS()),
    want,
  );
}

const isBlock = (n: unknown) => isCollection(n) && !n.flow;

/** The end of the line holding offset i (after its newline), or undefined past text's end. */
function lineEnd(text: string, i: number): number {
  const nl = text.indexOf('\n', i);
  return nl < 0 ? text.length : nl + 1;
}

/** The pair of map at key k. */
function pairOf(map: unknown, k: string): Pair<Node, Node> | undefined {
  if (!isMap(map)) return undefined;
  return map.items.find(
    (p): p is Pair<Node, Node> =>
      isScalar(p.key) && String(p.key.value) === k && isNode(p.value),
  );
}

/**
 * The splices that make the edit in the original text: each replaces only the edited value
 * (or adds or removes its key), taking the new value's text from after (the file
 * re-serialized with the edit) or, for a YAML-block field, from what was typed. The caller
 * keeps the first that reads back as the edited file.
 */
function splices(
  text: string,
  orig: Document.Parsed,
  after: string,
  edited: Document.Parsed,
  path: string[],
  typed: string | undefined,
): string[] {
  const out: string[] = [];
  const replace = (from: number, to: number, frag: string) => {
    out.push(text.slice(0, from) + frag + text.slice(to));
  };
  const was = orig.getIn(path, true);
  const now = edited.getIn(path, true);
  const last = path[path.length - 1]!;
  if (!isNode(now)) {
    // Removed: drop the key and its value.
    if (!isNode(was)) return [text];
    const map = orig.getIn(path.slice(0, -1), true);
    const pair = pairOf(map, last);
    if (!isMap(map) || !pair?.key.range || !pair.value?.range) return out;
    const i = map.items.indexOf(pair);
    if (!map.flow) {
      const from = pair.key.range[0] - column(text, pair.key.range[0]);
      replace(from, lineEnd(text, pair.value.range[1] - 1), '');
    } else if (i > 0) {
      const prev = map.items[i - 1] as Pair<Node, Node>;
      if (prev.value?.range)
        replace(prev.value.range[1], pair.value.range[1], '');
    } else {
      const next = map.items[i + 1] as Pair<Node, Node> | undefined;
      if (next?.key.range) replace(pair.key.range[0], next.key.range[0], '');
    }
    return out;
  }
  if (!now.range) return out;
  const frags = (frag: string): string[] => [
    ...new Set([frag.split('\n').map(unpadSeqs).join('\n'), frag]),
  ];
  if (isNode(was) && was.range) {
    // Changed: replace the value's text, or from the key's end when it moves between a block
    // and the key's line.
    let from = was.range[0];
    let to = was.range[1];
    let frag = after.slice(now.range[0], now.range[1]);
    let delta = column(text, from) - column(after, now.range[0]);
    const typedFrags: string[] = [];
    if (isBlock(was) !== isBlock(now)) {
      const op = pairOf(orig.getIn(path.slice(0, -1), true), last);
      const np = pairOf(edited.getIn(path.slice(0, -1), true), last);
      if (!op?.key.range || !np?.key.range) return out;
      from = op.key.range[1];
      frag = after.slice(np.key.range[1], now.range[1]);
      delta = column(text, op.key.range[0]) - column(after, np.key.range[0]);
    } else if (typed !== undefined && isBlock(was)) {
      typedFrags.push(
        reindent(typed.trimEnd(), column(text, from)).trimStart() + '\n',
      );
    } else if (typed !== undefined && !typed.trim().includes('\n')) {
      typedFrags.push(typed.trim());
    }
    if (frag.endsWith('\n') && !text.slice(from, to).endsWith('\n')) {
      const end = lineEnd(text, to);
      if (text.slice(to, end).trim() !== '') return out;
      to = end;
    } else if (!frag.endsWith('\n') && text.slice(from, to).endsWith('\n')) {
      frag += '\n';
    }
    for (const f of typedFrags) replace(from, to, f);
    for (const f of frags(reindent(frag, delta))) replace(from, to, f);
    return out;
  }
  // Added: a new key in the deepest map of the path the file has.
  for (let i = path.length - 1; i >= 1; i--) {
    const map = orig.getIn(path.slice(0, i), true);
    if (map === undefined) continue;
    const pair = pairOf(edited.getIn(path.slice(0, i), true), path[i]!);
    const lastPair = isMap(map)
      ? (map.items[map.items.length - 1] as Pair<Node, Node>)
      : undefined;
    if (!pair?.key.range || !pair.value?.range || !lastPair?.key.range)
      return out;
    if (!lastPair.value?.range || !isMap(map)) return out;
    let frag = after.slice(pair.key.range[0], pair.value.range[1]);
    if (map.flow) {
      if (frag.includes('\n')) return out;
      for (const f of frags(frag))
        replace(lastPair.value.range[1], lastPair.value.range[1], `, ${f}`);
      return out;
    }
    const col = column(text, lastPair.key.range[0]);
    frag = reindent(frag, col - column(after, pair.key.range[0])).replace(
      /\n+$/,
      '',
    );
    let at = lastPair.value.range[2];
    if (text[at - 1] !== '\n') at = lineEnd(text, at);
    const nl = at > 0 && text[at - 1] !== '\n' ? '\n' : '';
    for (const f of frags(frag))
      replace(at, at, `${nl}${' '.repeat(col)}${f}\n`);
    return out;
  }
  return out;
}

/**
 * Sets one field of the edited object in the file and returns the whole file. Only the edited
 * value's text changes (or its key is added or removed): the rest of the file stays as written,
 * byte for byte. A YAML-block field is written as typed, its comments included. When no splice
 * reads back as the edited file, the file comes back re-serialized (comments kept, layout not).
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
  } else if (isNode(v.value)) {
    doc.setIn(f.path, v.value);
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
      } else if (isCollection(node)) {
        // A new list is written as the catalog writes them: [a, b].
        node.flow = true;
      }
      doc.setIn(f.path, node);
    }
  }
  const after = render(parsed.docs);
  const want = parsed.docs.map((d) => d.toJS());
  const orig = parseFile(text, kind, objName);
  const edited = parseAllDocuments(after);
  if (orig.ok && Array.isArray(edited) && edited[parsed.index]) {
    const typed =
      f.type === 'yaml' && typeof raw === 'string' ? raw : undefined;
    for (const t of splices(
      text,
      orig.docs[orig.index]!,
      after,
      edited[parsed.index]!,
      f.path,
      typed,
    ))
      if (reads(t, want)) return { text: t };
  }
  return { text: after };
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
