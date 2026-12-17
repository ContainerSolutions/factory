import { describe, expect, it } from 'vitest';
import type { Schemas } from '@/api/client';
import { examples } from '@/mocks/examples';
import { fieldKey, findCode, findField, refId, search } from './reference';

// The contract's example is the reference the dispatcher builds.
const ref = examples.get('getCatalogReference') as Schemas['CatalogReference'];

describe('reference', () => {
  it('finds a field by its path, else its nearest listed parent', () => {
    expect(findField(ref, 'Rule', ['spec', 'on'])?.path).toBe('spec.on');
    expect(findField(ref, 'Rule', ['metadata', 'labels', 'pack'])?.path).toBe(
      'metadata.labels',
    );
    expect(findField(ref, 'Nope', ['spec'])).toBeUndefined();
    expect(findField(null, 'Rule', ['spec'])).toBeUndefined();
  });

  it('finds a code', () => {
    expect(findCode(ref, 'CAT200')?.phase).toBe('references');
    expect(findCode(ref, 'CAT999')).toBeUndefined();
  });

  it('keys entries and turns keys into DOM ids', () => {
    expect(fieldKey('Rule', 'spec.actions[].dispatch.taskSpec')).toBe(
      'Rule:spec.actions[].dispatch.taskSpec',
    );
    expect(refId('Rule:spec.actions[].dispatch')).toBe(
      'ref-Rule_spec_actions___dispatch',
    );
  });

  it('searches every section, a kind by name keeping its fields', () => {
    const all = search(ref, '');
    expect(all.kinds).toHaveLength(ref.kinds.length);
    expect(all.codes).toHaveLength(ref.codes.length);

    const glob = search(ref, 'GLOB');
    expect(glob.functions.map((f) => f.name)).toContain('glob');
    expect(glob.codes.map((c) => c.code)).toContain('CAT800');

    const env = search(ref, 'environmentref');
    expect(env.kinds.map((k) => k.kind)).toEqual(['TaskSpec']);
    // By path or description: environment's says environmentRef names a shared one.
    expect(env.kinds[0]!.fields.map((f) => f.path)).toEqual([
      'spec.workspace.environment',
      'spec.workspace.environmentRef',
    ]);

    const queue = search(ref, 'queue');
    const q = queue.kinds.find((k) => k.kind === 'Queue')!;
    expect(q.fields).toHaveLength(
      ref.kinds.find((k) => k.kind === 'Queue')!.fields.length,
    );
  });
});
