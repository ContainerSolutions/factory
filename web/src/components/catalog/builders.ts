import {
  isMap as isYamlMap,
  isNode,
  isScalar,
  isSeq,
  parse,
  parseDocument,
  stringify,
  visit,
  type Document,
  type Node,
  type Pair,
  type YAMLMap,
  type YAMLSeq,
} from 'yaml';
import { unpadSeqs } from './editor';

/**
 * The structured builders' model: a YAML-block field of the editor read as rows, and rows
 * written back as the field's YAML. A builder only takes YAML it can show whole; anything else
 * (an unknown key, a comment-only value, a wrong shape) stays in the YAML box, with a note.
 * A builder never loses or changes what it doesn't edit: its rows are written back through
 * `writeValue`, which changes only the YAML nodes whose value changed, so comments, block or
 * flow layout and multi-line strings stay as written.
 */

/** What a builder makes of a field's YAML: its rows, or why it can't show them. */
export type Read<T> = { ok: true; value: T } | { ok: false; reason: string };

/** The field's YAML as a value: undefined for an empty field, an error for bad YAML. */
export function readYaml(
  text: string,
): { ok: true; value: unknown } | { ok: false; reason: string } {
  if (!text.trim()) return { ok: true, value: undefined };
  try {
    return { ok: true, value: parse(text) };
  } catch (e) {
    return {
      ok: false,
      reason: `the YAML doesn't parse: ${(e as Error).message.split('\n')[0]}`,
    };
  }
}

const isMap = (v: unknown): v is Record<string, unknown> =>
  v !== null && typeof v === 'object' && !Array.isArray(v);

/**
 * A value as one line of flow YAML, as the catalog writes small maps and lists:
 * `{ matchExpressions: [{ key: pack, operator: In, values: [shared] }] }`. Empty is ''.
 */
export function flowYaml(value: unknown): string {
  if (value === undefined) return '';
  const s = stringify(value, {
    collectionStyle: 'flow',
    lineWidth: 0,
  }).trimEnd();
  return unpadSeqs(s);
}

const keyOf = (p: Pair) =>
  isScalar(p.key) ? String(p.key.value) : String(p.key);
const toJS = (n: unknown): unknown => (isNode(n) ? (n.toJSON() as unknown) : n);
const same = (a: unknown, b: unknown) =>
  JSON.stringify(a) === JSON.stringify(b);

/** A new node for v: collections in flow style, as the catalog writes them. */
function created(doc: Document, v: unknown, was?: unknown): Node {
  const n = doc.createNode(v, { flow: true }) as Node;
  visit(n, {
    Map: (_, m) => void (m.flow = true),
    Seq: (_, q) => void (q.flow = true),
  });
  if (isNode(was)) {
    n.comment = was.comment;
    n.commentBefore = was.commentBefore;
  }
  return n;
}

/** Makes `node` hold `next`, changing only what differs; returns the node for its place. */
function reconcile(doc: Document, node: unknown, next: unknown): Node {
  const obj = isMap(next);
  if (isScalar(node) && !obj && !Array.isArray(next)) {
    if (node.value !== next) node.value = next;
    return node;
  }
  if (isYamlMap(node) && obj) {
    reconcileMap(doc, node, next);
    return node;
  }
  if (isSeq(node) && Array.isArray(next)) {
    reconcileSeq(doc, node, next);
    return node;
  }
  return created(doc, next, node);
}

/**
 * A map holding `next`: removed keys go, new ones are added at the end, one key renamed (one
 * gone, one new) keeps its place; each kept key's value is reconciled.
 */
function reconcileMap(
  doc: Document,
  m: YAMLMap,
  next: Record<string, unknown>,
): void {
  const keys = Object.keys(next);
  const old = m.items.map(keyOf);
  const gone = old.filter((k) => !keys.includes(k));
  const added = keys.filter((k) => !old.includes(k));
  if (gone.length === 1 && added.length === 1) {
    const p = m.items.find((x) => keyOf(x) === gone[0])!;
    if (isScalar(p.key)) p.key.value = added[0];
    else p.key = doc.createNode(added[0]);
  } else m.items = m.items.filter((p) => keys.includes(keyOf(p)));
  for (const k of keys) {
    const p = m.items.find((x) => keyOf(x) === k);
    if (p) p.value = reconcile(doc, p.value, next[k]);
    else m.items.push(doc.createPair(k, created(doc, next[k])));
  }
}

/**
 * A list holding `next`: an item equal to an old one is that old node (moved with its
 * comments), an item that changed is the old node nearest its place, edited; the rest are new.
 * A new map item of a block list is a block map with flow values (`- dispatch: { … }`).
 */
function reconcileSeq(doc: Document, s: YAMLSeq, next: unknown[]): void {
  const old = s.items.map(toJS);
  const used = new Set<number>();
  const out: (Node | undefined)[] = next.map((v) => {
    const j = old.findIndex((o, j) => !used.has(j) && same(o, v));
    if (j < 0) return undefined;
    used.add(j);
    return s.items[j] as Node;
  });
  next.forEach((v, i) => {
    if (out[i]) return;
    const free = old
      .map((_, j) => j)
      .filter((j) => !used.has(j))
      .sort((a, b) => Math.abs(a - i) - Math.abs(b - i));
    if (free.length) {
      used.add(free[0]!);
      out[i] = reconcile(doc, s.items[free[0]!], v);
      return;
    }
    const n = created(doc, v);
    if (!s.flow && isYamlMap(n)) n.flow = false;
    out[i] = n;
  });
  s.items = out as Node[];
}

/**
 * A field's YAML holding `next`, changed in place: only the nodes whose value differs change,
 * so every other node keeps its comments and layout. `undefined` (nothing left) is ''.
 */
export function writeValue(text: string, next: unknown): string {
  if (next === undefined) return '';
  const doc = parseDocument(text.trim() ? text : 'null');
  if (doc.errors.length) return flowYaml(next);
  doc.contents = reconcile(doc, doc.contents, next) as typeof doc.contents;
  // A new list of maps is a block list, one item a line (`- dispatch: { … }`).
  if (!text.trim() && isSeq(doc.contents) && doc.contents.items.length) {
    doc.contents.flow = false;
    for (const n of doc.contents.items) if (isYamlMap(n)) n.flow = false;
  }
  return asWritten(text, doc.toString({ lineWidth: 0 }));
}

/**
 * The top-level entries of a field's text (a list's items, a map's keys), each with the
 * comment and blank lines above it; trailing ones go with the last entry.
 */
function entries(text: string): string[] {
  const out: string[][] = [];
  let held: string[] = [];
  for (const l of text.split('\n')) {
    if (/^\s*(#.*)?$/.test(l)) held.push(l);
    else if (/^\S/.test(l) || !out.length) {
      out.push([...held, l]);
      held = [];
    } else {
      out[out.length - 1]!.push(...held, l);
      held = [];
    }
  }
  if (held.length) {
    if (out.length) out[out.length - 1]!.push(...held);
    else out.push(held);
  }
  return out.map((e) => e.join('\n'));
}

const valueOf = (entry: string): unknown => {
  try {
    return parse(entry) as unknown;
  } catch {
    return undefined;
  }
};

/**
 * The yaml library's text of an edited field, with what the edit didn't touch as written: a
 * top-level entry whose value didn't change is its text as written (a folded string keeps its
 * line breaks, aligned values their spaces), a line only re-spaced before a comment is the line
 * as written, and flow lists are unpadded as the catalog writes them.
 */
function asWritten(was: string, out: string): string {
  const norm = (l: string) => unpadSeqs(l).replace(/\s+#/, ' #').trimEnd();
  const lines = new Map(was.split('\n').map((l) => [norm(l), l]));
  // A changed line's comment stays at the column it was at, when the line leaves room.
  const commented = /^(.*?\S)\s+(#.*)$/;
  const columns = new Map<string, number>();
  for (const l of was.split('\n')) {
    const m = commented.exec(l);
    if (m) columns.set(m[2]!, l.length - m[2]!.length);
  }
  const rendered = out
    .trimEnd()
    .split('\n')
    .map((l) => {
      const kept = lines.get(norm(l));
      if (kept !== undefined) return kept;
      const line = unpadSeqs(l);
      const m = commented.exec(line);
      const at = m ? columns.get(m[2]!) : undefined;
      return m && at !== undefined && m[1]!.length < at
        ? m[1]!.padEnd(at) + m[2]
        : line;
    })
    .join('\n');
  const old = entries(was).map((e) => ({ e, v: valueOf(e) }));
  const used = new Set<number>();
  return entries(rendered)
    .map((e) => {
      const v = valueOf(e);
      const j = old.findIndex(
        (o, j) => !used.has(j) && v !== undefined && same(o.v, v),
      );
      if (j < 0) return e;
      used.add(j);
      return old[j]!.e;
    })
    .join('\n');
}

/** The keys of v that aren't in allowed. */
const extra = (v: Record<string, unknown>, allowed: string[]) =>
  Object.keys(v).filter((k) => !allowed.includes(k));

/** The selector operators: In and NotIn take values, Exists and DoesNotExist none. */
export const OPERATORS = ['In', 'NotIn', 'Exists', 'DoesNotExist'] as const;
export type Operator = (typeof OPERATORS)[number];
export const takesValues = (op: string) => op === 'In' || op === 'NotIn';

export interface Expression {
  key: string;
  operator: Operator;
  values: string[];
}

/** A label selector as rows: `matchLabels` pairs and `matchExpressions`. */
export interface Selector {
  labels: { key: string; value: string }[];
  expressions: Expression[];
}

/** Reads a selector field's YAML as rows. */
export function readSelector(text: string): Read<Selector> {
  const y = readYaml(text);
  if (!y.ok) return y;
  const out: Selector = { labels: [], expressions: [] };
  if (y.value === undefined || y.value === null)
    return { ok: true, value: out };
  if (!isMap(y.value)) return { ok: false, reason: 'not a map' };
  const more = extra(y.value, ['matchLabels', 'matchExpressions']);
  if (more.length) return { ok: false, reason: `it has ${more.join(', ')}` };
  const ml = y.value.matchLabels ?? {};
  if (!isMap(ml)) return { ok: false, reason: 'matchLabels is not a map' };
  for (const [key, value] of Object.entries(ml)) {
    if (
      typeof value !== 'string' &&
      typeof value !== 'number' &&
      typeof value !== 'boolean'
    )
      return { ok: false, reason: `matchLabels.${key} is not a value` };
    out.labels.push({ key, value: String(value) });
  }
  const me = y.value.matchExpressions ?? [];
  if (!Array.isArray(me))
    return { ok: false, reason: 'matchExpressions is not a list' };
  for (const [i, e] of me.entries()) {
    if (!isMap(e) || extra(e, ['key', 'operator', 'values']).length)
      return { ok: false, reason: `matchExpressions[${i}] has other fields` };
    const op = String(e.operator ?? '');
    if (!(OPERATORS as readonly string[]).includes(op))
      return {
        ok: false,
        reason: `matchExpressions[${i}]: unknown operator ${op || '(none)'}`,
      };
    const values = e.values ?? [];
    if (!Array.isArray(values))
      return {
        ok: false,
        reason: `matchExpressions[${i}].values is not a list`,
      };
    out.expressions.push({
      key: String(e.key ?? ''),
      operator: op as Operator,
      values: values.map(String),
    });
  }
  return { ok: true, value: out };
}

/**
 * A selector's rows as the field's YAML, written over `was` in place (writeValue): rows without
 * a key are left out; no rows is ''.
 */
export function selectorYaml(s: Selector, was = ''): string {
  const labels = s.labels.filter((l) => l.key);
  const exprs = s.expressions.filter((e) => e.key);
  const v: Record<string, unknown> = {};
  if (labels.length)
    v.matchLabels = Object.fromEntries(labels.map((l) => [l.key, l.value]));
  if (exprs.length)
    v.matchExpressions = exprs.map((e) =>
      takesValues(e.operator)
        ? { key: e.key, operator: e.operator, values: e.values }
        : { key: e.key, operator: e.operator },
    );
  return Object.keys(v).length ? writeValue(was, v) : '';
}

/** Whether labels satisfy the selector, as the catalog reads it (Kubernetes semantics). */
export function matches(
  s: Selector,
  labels: Record<string, string> = {},
): boolean {
  return (
    s.labels.every((l) => !l.key || labels[l.key] === l.value) &&
    s.expressions.every((e) => {
      if (!e.key) return true;
      const has = e.key in labels;
      switch (e.operator) {
        case 'In':
          return has && e.values.includes(labels[e.key]!);
        case 'NotIn':
          return !has || !e.values.includes(labels[e.key]!);
        case 'Exists':
          return has;
        default:
          return !has;
      }
    })
  );
}

/** The label keys of objects, each with the values it takes, sorted. */
export function labelValues(
  objects: readonly { metadata: { labels?: Record<string, string> } }[],
): Record<string, string[]> {
  const out: Record<string, Set<string>> = {};
  for (const o of objects)
    for (const [k, v] of Object.entries(o.metadata.labels ?? {}))
      (out[k] ??= new Set()).add(v);
  return Object.fromEntries(
    Object.keys(out)
      .sort()
      .map((k) => [k, [...out[k]!].sort()]),
  );
}

/**
 * A value typed in a row. Only a number, true, false, null, a quoted string, or a flow list or
 * map (`[a, b]`, `{ a: 1 }`, not `{{ param }}`) is read as YAML; any other text is the string as
 * typed, exactly (`Note: be careful`, `Fix #12`, `- a`, `=run.outcome`).
 */
export function rowValue(text: string): unknown {
  const t = text.trim();
  const yaml =
    /^-?(\d+(\.\d*)?|\.\d+)([eE][-+]?\d+)?$/.test(t) ||
    /^(true|false|null)$/.test(t) ||
    /^("[^]*"|'[^]*')$/.test(t) ||
    /^\[[^]*\]$/.test(t) ||
    (/^\{[^]*\}$/.test(t) && !t.startsWith('{{'));
  if (!yaml) return text;
  try {
    const v: unknown = parse(t);
    return v === undefined ? text : v;
  } catch {
    return text;
  }
}

/** Rows as a map: a row whose text is unchanged keeps its value as the file had it. */
export function rowsMap(
  rows: readonly { key: string; value: string }[],
  was: Record<string, unknown> = {},
): Record<string, unknown> {
  return Object.fromEntries(
    rows.map((r) => [
      r.key,
      r.key in was && rowText(was[r.key]) === r.value
        ? was[r.key]
        : rowValue(r.value),
    ]),
  );
}

/** A map as rows of text. */
export function mapRows(v: unknown): { key: string; value: string }[] {
  return Object.entries(isMap(v) ? v : {}).map(([key, x]) => ({
    key,
    value: rowText(x),
  }));
}

/** A row's value as text: strings as they are, anything else as flow YAML. */
export function rowText(v: unknown): string {
  return typeof v === 'string' ? v : flowYaml(v);
}

/** Reads a map field's YAML as rows: each key with its value as text. */
export function readMap(text: string): Read<{ key: string; value: string }[]> {
  const y = readYaml(text);
  if (!y.ok) return y;
  if (y.value === undefined || y.value === null) return { ok: true, value: [] };
  if (!isMap(y.value)) return { ok: false, reason: 'not a map' };
  return { ok: true, value: mapRows(y.value) };
}

/** Rows as a map field's YAML, written over `was` in place (writeValue); no rows is ''. */
export function mapYaml(
  rows: readonly { key: string; value: string }[],
  was: string,
): string {
  const y = readYaml(was);
  const m = rowsMap(
    rows.filter((r) => r.key),
    y.ok && isMap(y.value) ? y.value : {},
  );
  return Object.keys(m).length ? writeValue(was, m) : '';
}

/** The action types the actions builder shows as cards; any other is YAML on its card. */
export const CARD_TYPES = [
  'dispatch',
  'set',
  'notify',
  'cancel',
  'effect',
] as const;

/**
 * One card of a rule's actions: one action, its type and its fields; consecutive cancels as
 * one card with their TaskSpecs (`cancel: { taskSpec }` each, as close-on-primary-closed
 * writes them); or an action the cards can't show, as YAML (`yaml`, with why).
 */
export interface ActionCard {
  type: string;
  fields: Record<string, unknown>;
  /** A cancel card's TaskSpecs. */
  specs?: string[];
  /** An action the card can't show as fields: its YAML, and why. */
  yaml?: string;
  why?: string;
  /** A YAML card's action as a value: written back as is. */
  raw?: unknown;
}

/**
 * Reads a rule's actions as cards. `known` are each type's fields as the catalog reference
 * lists them (`spec.actions[].<type>.<field>`); set and effect take any key (state keys, an
 * effect's op-specific fields). An action with another type, or a field the reference doesn't
 * list, is a YAML card.
 */
export function readActions(
  text: string,
  known: Record<string, string[]>,
): Read<ActionCard[]> {
  const y = readYaml(text);
  if (!y.ok) return y;
  if (y.value === undefined || y.value === null) return { ok: true, value: [] };
  if (!Array.isArray(y.value)) return { ok: false, reason: 'not a list' };
  const out: ActionCard[] = [];
  for (const item of y.value) {
    const keys = isMap(item) ? Object.keys(item) : [];
    const type = keys[0] ?? '';
    const fields = isMap(item) ? item[type] : undefined;
    let why = '';
    if (keys.length !== 1 || !isMap(fields)) why = 'not one action';
    else if (!(CARD_TYPES as readonly string[]).includes(type))
      why = `${type} has no card`;
    else if (type !== 'set' && type !== 'effect') {
      const more = extra(fields, known[type] ?? []);
      if (more.length) why = `${more.join(', ')} isn't a ${type} field`;
    }
    if (why) {
      out.push({
        type: type || 'action',
        fields: {},
        yaml: actionYaml(item),
        why,
        raw: item,
      });
      continue;
    }
    const f = fields as Record<string, unknown>;
    const prev = out[out.length - 1];
    if (
      type === 'cancel' &&
      typeof f.taskSpec === 'string' &&
      extra(f, ['taskSpec']).length === 0
    ) {
      if (prev?.specs && !prev.yaml) prev.specs.push(f.taskSpec);
      else out.push({ type, fields: {}, specs: [f.taskSpec] });
      continue;
    }
    out.push({ type, fields: f });
  }
  return { ok: true, value: out };
}

/** One action as the catalog writes it: `dispatch: { taskSpec: review, queue: default }`. */
export function actionYaml(action: unknown): string {
  const [k, v] = isMap(action) ? Object.entries(action) : [];
  return isMap(action) && k && !v
    ? `${k[0]}: ${flowYaml(k[1])}`
    : flowYaml(action);
}

/** The cards as the actions they stand for, in order: a cancel card is one action per TaskSpec. */
export function actionsValue(cards: readonly ActionCard[]): unknown[] {
  return cards.flatMap((c) =>
    c.yaml !== undefined
      ? [c.raw]
      : c.specs
        ? c.specs.map((s) => ({ cancel: { taskSpec: s } }))
        : [{ [c.type]: c.fields }],
  );
}

/**
 * The cards as the actions field's YAML, written over `was` in place (writeValue): an action
 * no card changed keeps its node, comments and layout; moved or removed actions take their
 * comments along. No cards is `[]` (the loader requires actions).
 */
export function actionsYaml(cards: readonly ActionCard[], was = ''): string {
  return writeValue(was, actionsValue(cards));
}

/**
 * A map field's YAML with one change made to its document, so the rest keeps its layout and
 * comments (a block map stays a block, a key's line comment stays). Empty is ''.
 */
export function editMap(
  text: string,
  change: (m: YAMLMap, doc: Document) => void,
): string {
  const doc = parseDocument(text.trim() ? text : '{}');
  if (doc.errors.length || !isYamlMap(doc.contents)) return text;
  change(doc.contents, doc);
  if (!doc.contents.items.length) return '';
  return doc
    .toString({ lineWidth: 0, flowCollectionPadding: true })
    .trimEnd()
    .split('\n')
    .map(unpadSeqs)
    .join('\n');
}

/** Each key of a map field with its list of values: a RuleSet's stateValues. */
export function readLists(
  text: string,
): Read<{ key: string; values: string[] }[]> {
  const y = readYaml(text);
  if (!y.ok) return y;
  if (y.value === undefined || y.value === null) return { ok: true, value: [] };
  if (!isMap(y.value)) return { ok: false, reason: 'not a map' };
  const out: { key: string; values: string[] }[] = [];
  for (const [key, v] of Object.entries(y.value)) {
    if (!Array.isArray(v) || v.some((x) => isMap(x) || Array.isArray(x)))
      return { ok: false, reason: `${key} is not a list of values` };
    out.push({ key, values: v.map(String) });
  }
  return { ok: true, value: out };
}

/** Each key of a map field with its own map as rows: a RuleSet's overrides. */
export function readMaps(
  text: string,
): Read<{ key: string; rows: { key: string; value: string }[] }[]> {
  const y = readYaml(text);
  if (!y.ok) return y;
  if (y.value === undefined || y.value === null) return { ok: true, value: [] };
  if (!isMap(y.value)) return { ok: false, reason: 'not a map' };
  const out: { key: string; rows: { key: string; value: string }[] }[] = [];
  for (const [key, v] of Object.entries(y.value)) {
    if (v !== null && !isMap(v))
      return { ok: false, reason: `${key} is not a map` };
    out.push({ key, rows: mapRows(v) });
  }
  return { ok: true, value: out };
}

/** Renames a key of a map, keeping its value and comments. */
export function renameKey(m: YAMLMap, from: string, to: string): void {
  for (const p of m.items)
    if (isScalar(p.key) && String(p.key.value) === from) p.key.value = to;
}

/** A key's list in a map, as a YAML sequence node (undefined when it isn't one). */
export function listOf(m: YAMLMap, key: string) {
  const v = m.get(key, true);
  return isSeq(v) ? v : undefined;
}
