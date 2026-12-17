import { afterEach, describe, expect, it } from 'vitest';
import { flushPromises, type VueWrapper } from '@vue/test-utils';
import { http, HttpResponse } from 'msw';
import { mountWithApp } from '@/__tests__/mount';
import { server } from '@/mocks/node';
import CatalogReference from './CatalogReference.vue';

let mounted: VueWrapper | undefined;

async function mountReference(props: Record<string, unknown> = {}) {
  const { wrapper } = await mountWithApp(CatalogReference, {
    props,
    attachTo: document.body,
  });
  mounted = wrapper;
  return wrapper;
}

afterEach(() => {
  mounted?.unmount();
  mounted = undefined;
});

describe('CatalogReference', () => {
  it('lists every kind, the phases, CEL and the codes, and narrows them by a search', async () => {
    const w = await mountReference();
    expect(
      w.findAll('[data-testid="reference-kind"] h3').map((h) => h.text()),
    ).toEqual([
      'Provider',
      'Group',
      'Template',
      'Rule',
      'RuleSet',
      'TaskSpec',
      'Environment',
      'Queue',
      'Pool',
    ]);
    expect(w.find('#ref-phases').exists()).toBe(true);
    expect(w.find('#ref-cel_glob').text()).toContain(
      'glob(string, string) -> bool',
    );
    expect(w.get('#ref-CAT200').text()).toContain(
      'Fix: Name an existing TaskSpec',
    );

    await w.get('[data-testid="reference-search"]').setValue('environmentref');
    expect(
      w
        .findAll('[data-testid="reference-field"]')
        .map((f) => f.find('code').text()),
    ).toEqual(['spec.workspace.environment', 'spec.workspace.environmentRef']);
    expect(
      w
        .findAll('[data-testid="reference-code"]')
        .map((c) => c.find('code').text()),
    ).toEqual(['CAT210']);
    await w.get('[data-testid="reference-search"]').setValue('zzzz');
    expect(w.text()).toContain('Nothing matches “zzzz”.');
  });

  it('marks the focused entry', async () => {
    const w = await mountReference({ focus: 'CAT1202' });
    expect(w.get('#ref-CAT1202').classes()).toContain('ring-2');
    expect(w.get('#ref-CAT200').classes()).not.toContain('ring-2');
  });

  it("says why the reference didn't load", async () => {
    server.use(
      http.get('/api/v1/catalog/reference', () =>
        HttpResponse.json({ title: 'Boom', status: 500 }, { status: 500 }),
      ),
    );
    const w = await mountReference();
    await flushPromises();
    expect(w.get('[role="alert"]').text()).toMatch(
      /^Couldn't load the reference/,
    );
  });
});
