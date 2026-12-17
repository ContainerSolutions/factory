import { isSeq, parseDocument } from 'yaml';
import type { Schemas } from '@/api/client';
import { FIELDS, type EditKind, type FormValues } from './editor';

/**
 * The editor's pickers: what a field that names another object may name (the loaded catalog's
 * objects, the event types), the references the catalog doesn't hold (as the diagnostic
 * validate would give, before Validate), the state keys and values the rule's RuleSets
 * declare, and the action and where helpers' edits. Nothing here talks to the API.
 */

export type PickKind =
  | 'TaskSpec'
  | 'Queue'
  | 'Template'
  | 'Group'
  | 'Provider'
  | 'Environment'
  | 'RuleSet'
  | 'Rule'
  | 'event';

/** The names a picker offers, by what it picks. */
export type Names = Record<PickKind, string[]>;

/** The code validate gives a reference to a missing object of each kind. */
const UNKNOWN_CODE: Record<Exclude<PickKind, 'event'>, string> = {
  TaskSpec: 'CAT200',
  Queue: 'CAT201',
  Template: 'CAT202',
  Group: 'CAT203',
  RuleSet: 'CAT205',
  Rule: 'CAT205',
  Provider: 'CAT206',
  Environment: 'CAT210',
};

/** A value that isn't a name yet: a params placeholder or a CEL expression. */
const symbolic = (v: string) => v.includes('{{') || v.startsWith('=');

function unknown(
  pick: PickKind,
  value: string,
  field: string,
): Schemas['CatalogDiagnostic'] {
  return pick === 'event'
    ? {
        code: 'CAT100',
        severity: 'error',
        field,
        message: `${field}: "${value}" is not an event type`,
      }
    : {
        code: UNKNOWN_CODE[pick],
        severity: 'error',
        field,
        message: `${field}: ${pick} "${value}" does not exist`,
      };
}

/** The references an action names, with the kind of each. */
function actionRefs(a: unknown): [PickKind, string, string][] {
  if (!a || typeof a !== 'object') return [];
  const { dispatch, notify, cancel } = a as Record<
    string,
    Record<string, unknown> | undefined
  >;
  const out: [PickKind, string, unknown][] = [
    ['TaskSpec', 'dispatch.taskSpec', dispatch?.taskSpec],
    ['Queue', 'dispatch.queue', dispatch?.queue],
    [
      'Provider',
      'dispatch.target.provider',
      (dispatch?.target as Record<string, unknown> | undefined)?.provider,
    ],
    ['Template', 'notify.template', notify?.template],
    ['TaskSpec', 'cancel.taskSpec', cancel?.taskSpec],
  ];
  const to = Array.isArray(notify?.to)
    ? (notify.to as Record<string, unknown>[])
    : [];
  to.forEach((d, i) => {
    out.push(['Group', `notify.to[${i}].group`, d?.group]);
    out.push(['Provider', `notify.to[${i}].via`, d?.via]);
  });
  return out.filter(
    (r): r is [PickKind, string, string] =>
      typeof r[2] === 'string' && r[2] !== '',
  );
}

/**
 * The form's references to objects the loaded catalog doesn't hold, by field key, as
 * diagnostics like validate's: the picker fields, and a Rule's actions. Event types are
 * checked once the reference has loaded them.
 */
export function unknownRefs(
  kind: EditKind,
  form: FormValues,
  names: Names,
): Record<string, Schemas['CatalogDiagnostic'][]> {
  const out: Record<string, Schemas['CatalogDiagnostic'][]> = {};
  const add = (key: string, d: Schemas['CatalogDiagnostic']) =>
    (out[key] ??= []).push(d);
  for (const f of FIELDS[kind]) {
    const raw = form[f.key];
    if (!f.pick || typeof raw !== 'string') continue;
    const values =
      f.type === 'list' ? raw.split(',').map((v) => v.trim()) : [raw.trim()];
    const path = f.path.join('.');
    values.forEach((v, i) => {
      if (
        !v ||
        symbolic(v) ||
        (f.pick === 'event' && (v === '*' || !names.event.length))
      )
        return;
      if (!names[f.pick!].includes(v))
        add(
          f.key,
          unknown(f.pick!, v, f.type === 'list' ? `${path}[${i}]` : path),
        );
    });
  }
  if (
    kind === 'Rule' &&
    typeof form.actions === 'string' &&
    form.actions.trim()
  ) {
    const doc = parseDocument(form.actions);
    const actions: unknown = doc.errors.length ? null : doc.toJS();
    if (Array.isArray(actions))
      actions.forEach((a, i) => {
        for (const [pick, at, v] of actionRefs(a))
          if (!symbolic(v) && !names[pick].includes(v))
            add('actions', unknown(pick, v, `spec.actions[${i}].${at}`));
      });
  }
  return out;
}

/**
 * The state keys and their values a rule may use: those of the RuleSets whose pipelines hold
 * it, else (a new rule no RuleSet selects yet) of every RuleSet. A RuleSet or TaskSpec gets
 * every RuleSet's.
 */
export function stateOf(
  ruleSets: Schemas['RuleSet'][],
  pipelines: Schemas['CatalogPipeline'][],
  rule?: string,
): { keys: string[]; values: Record<string, string[]> } {
  const owners = new Set(
    pipelines
      .filter((p) => p.rules.some((r) => r.name === rule))
      .map((p) => p.ruleSet),
  );
  const owned = ruleSets.filter((r) => owners.has(r.metadata.name));
  const from = owned.length ? owned : ruleSets;
  const keys = new Set<string>();
  const values: Record<string, string[]> = {};
  for (const rs of from) {
    for (const k of rs.spec.stateKeys ?? []) keys.add(k);
    for (const [k, vs] of Object.entries(rs.spec.stateValues ?? {})) {
      keys.add(k);
      values[k] = [...new Set([...(values[k] ?? []), ...vs])].sort();
    }
  }
  return { keys: [...keys].sort(), values };
}

/** The actions block with one more action at its end, in flow style (its comments kept). */
export function appendAction(
  actions: string,
  action: Record<string, unknown>,
): string {
  const doc = parseDocument(actions.trim() ? actions : '[]');
  if (doc.errors.length || !isSeq(doc.contents)) return actions;
  (doc.contents.items as unknown[]).push(
    doc.createNode(action, { flow: true }),
  );
  return doc.toString({ lineWidth: 0 }).trimEnd();
}

/**
 * The where with one more condition, joined by &&. A where with a top-level || or ?: is
 * wrapped in parentheses first: `a || b && c` would read as `a || (b && c)`.
 */
export function andWhere(where: string, clause: string): string {
  const w = where.trim();
  if (!w) return clause;
  return `${loose(w) ? `(${w})` : w} && ${clause}`;
}

/** Whether a CEL expression has a ||, or a ?: , outside parentheses, brackets and strings. */
function loose(cel: string): boolean {
  let depth = 0;
  let quote = '';
  for (let i = 0; i < cel.length; i++) {
    const c = cel[i]!;
    if (quote) {
      if (c === '\\') i++;
      else if (c === quote) quote = '';
    } else if (c === '"' || c === "'") quote = c;
    else if ('([{'.includes(c)) depth++;
    else if (')]}'.includes(c)) depth--;
    else if (depth === 0 && (c === '?' || (c === '|' && cel[i + 1] === '|')))
      return true;
  }
  return false;
}

/**
 * A where condition on a state key's value, guarded by has(): an item without the key would
 * make the comparison an error, not false.
 */
export function stateClause(key: string, value: string): string {
  const k = `item.state.${key}`;
  return `has(${k}) && ${k} == '${value.replace(/'/g, "\\'")}'`;
}
