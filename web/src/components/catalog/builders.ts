import { parse, stringify } from 'yaml';
import { unpadSeqs } from './editor';

/**
 * The structured builders' model: a YAML-block field of the editor read as rows, and rows
 * written back as the field's YAML. A builder only takes YAML it can show whole; anything else
 * (an unknown key, a comment-only value, a wrong shape) stays in the YAML box, with a note.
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

/** A selector's rows as the field's YAML: rows without a key are left out; no rows is ''. */
export function selectorYaml(s: Selector): string {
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
  return Object.keys(v).length ? flowYaml(v) : '';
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
