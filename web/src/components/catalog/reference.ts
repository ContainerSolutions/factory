import type { Schemas } from '@/api/client';

/**
 * The catalog reference (`GET /catalog/reference`): lookups for the editor's "?" and the
 * diagnostics' codes, and the Reference tab's search. Nothing here talks to the API.
 */

export type Reference = Schemas['CatalogReference'];
export type RefField = Schemas['CatalogReferenceField'];
export type RefCode = Schemas['CatalogReferenceCode'];

/** An entry's key in the URL (`?tab=reference&ref=…`): `Rule:spec.on`, `phase:gate`, `cel:glob`, `CAT200`. */
export function fieldKey(kind: string, path: string): string {
  return `${kind}:${path}`;
}

/** The DOM id of an entry, from its key. */
export function refId(key: string): string {
  return `ref-${key.replace(/[^A-Za-z0-9_-]/g, '_')}`;
}

/**
 * The reference of a field, by its path in the document: the field itself, else the nearest
 * parent the reference lists (a label `metadata.labels.pack` is described by `metadata.labels`).
 */
export function findField(
  ref: Reference | null,
  kind: string,
  path: readonly string[],
): RefField | undefined {
  const fields = ref?.kinds.find((k) => k.kind === kind)?.fields ?? [];
  for (let n = path.length; n > 0; n--) {
    const p = path.slice(0, n).join('.');
    const f = fields.find((x) => x.path === p);
    if (f) return f;
  }
  return undefined;
}

export function findCode(
  ref: Reference | null,
  code: string,
): RefCode | undefined {
  return ref?.codes.find((c) => c.code === code);
}

/** The entries that match a search, by section; an empty query matches everything. */
export interface Matches {
  kinds: { kind: string; description: string; fields: RefField[] }[];
  phases: Reference['phases'];
  variables: Reference['cel']['variables'];
  functions: Reference['cel']['functions'];
  codes: RefCode[];
}

function hit(q: string, ...texts: (string | undefined)[]): boolean {
  return texts.some((t) => t?.toLowerCase().includes(q));
}

/**
 * Filters the reference by a case-insensitive substring of an entry's name, path, type,
 * values, signature or text. A kind whose name matches keeps all its fields.
 */
export function search(ref: Reference, query: string): Matches {
  const q = query.trim().toLowerCase();
  return {
    kinds: ref.kinds
      .map((k) => ({
        kind: k.kind,
        description: k.description,
        fields:
          !q || hit(q, k.kind)
            ? k.fields
            : k.fields.filter((f) =>
                hit(q, f.path, f.type, f.description, ...(f.enum ?? [])),
              ),
      }))
      .filter((k) => k.fields.length),
    phases: ref.phases.filter((p) => !q || hit(q, p.name, p.description)),
    variables: ref.cel.variables.filter(
      (v) => !q || hit(q, v.name, v.description, ...v.fields),
    ),
    functions: ref.cel.functions.filter(
      (f) => !q || hit(q, f.name, f.description, ...f.signatures),
    ),
    codes: ref.codes.filter(
      (c) => !q || hit(q, c.code, c.phase, c.summary, c.fix),
    ),
  };
}
