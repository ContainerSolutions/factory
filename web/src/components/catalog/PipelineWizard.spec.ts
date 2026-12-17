import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, type VueWrapper } from '@vue/test-utils';
import { http, HttpResponse } from 'msw';
import Select from 'primevue/select';
import type { Schemas } from '@/api/client';
import { mountWithApp } from '@/__tests__/mount';
import { server } from '@/mocks/node';
import { useCatalogStore } from '@/stores/catalog';
import PipelineWizard from './PipelineWizard.vue';

let mounted: VueWrapper | undefined;

async function mountWizard() {
  const { wrapper } = await mountWithApp(PipelineWizard, {
    attachTo: document.body,
  });
  await useCatalogStore().load();
  await flushPromises();
  mounted = wrapper;
  return wrapper;
}

const pick = async (w: VueWrapper, id: string, v: string) => {
  w.findAllComponents(Select)
    .find((c) => c.attributes('data-testid') === id && c.props('options'))!
    .vm.$emit('update:modelValue', v);
  await flushPromises();
};
const next = async (w: VueWrapper) => {
  await w.get('[data-testid="wizard-next"]').trigger('click');
  await flushPromises();
};

afterEach(() => {
  mounted?.unmount();
  mounted = undefined;
  vi.restoreAllMocks();
});

describe('PipelineWizard', () => {
  it('walks provider and repos, the base and packs, the first rule with a new TaskSpec, then validates the files together', async () => {
    const validated: Schemas['CatalogDraft'][][] = [];
    const tried: Schemas['DryRunRequest'][] = [];
    server.use(
      http.post('/api/v1/catalog/validate', async ({ request }) => {
        validated.push(
          (
            (await request.clone().json()) as {
              documents: Schemas['CatalogDraft'][];
            }
          ).documents,
        );
        return undefined;
      }),
      http.post('/api/v1/catalog/dry-run', async ({ request }) => {
        tried.push((await request.clone().json()) as Schemas['DryRunRequest']);
        return undefined;
      }),
    );
    const w = await mountWizard();
    const nextButton = () => w.get('[data-testid="wizard-next"]');
    expect(nextButton().attributes('disabled')).toBeDefined();
    await pick(w, 'wizard-provider', 'github-public');
    await w
      .get('[data-testid="wizard-repos"]')
      .setValue('compliance-framework/plugin-x');
    await next(w);
    // The base RuleSet that already covers the repo, and what it brings.
    expect(w.get('[data-testid="wizard-bases"]').text()).toBe(
      'ccf-base (order -10) already applies here and brings closed-gate.',
    );
    await w.get('[data-testid="wizard-pack-intake"]').setValue(true);
    await next(w);
    await w.get('[data-testid="wizard-ruleset"]').setValue('plugin-x');
    await w.get('[data-testid="wizard-rule"]').setValue('triage-plugin-issues');
    await pick(w, 'wizard-taskspec', 'triage-plugin');
    await pick(w, 'wizard-queue', 'default');
    expect(w.text()).toContain('Pick a TaskSpec to base the new one on.');
    await pick(w, 'wizard-basedon', 'implement');
    await pick(w, 'wizard-environment', 'local-dev');
    await next(w);

    expect(validated).toHaveLength(1);
    expect(validated[0]!.map((d) => d.path)).toEqual([
      'rulesets/plugin-x.yaml',
      'rules/plugin-x/triage-plugin-issues.yaml',
      'taskspecs/triage-plugin.yaml',
    ]);
    expect(w.get('[data-testid="wizard-verdict"]').text()).toBe(
      'The files validate together with the catalog.',
    );
    expect(
      w.findAll('[data-testid="wizard-file"] code').map((c) => c.text()),
    ).toEqual([
      'rulesets/plugin-x.yaml',
      'rules/plugin-x/triage-plugin-issues.yaml',
      'taskspecs/triage-plugin.yaml',
    ]);
    expect(w.find('[data-testid="pipeline"]').exists()).toBe(true);
    // The starter fixture's event, tried with the drafts.
    expect(tried[0]!.event.type).toBe('issue.opened');
    expect(tried[0]!.drafts).toEqual(validated[0]);
    expect(w.get('[data-testid="wizard-decisions"]').text()).toContain(
      'plugin-x/triage-plugin-issues: dispatch triage-plugin → default (Allowed)',
    );
    const write = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, { clipboard: { writeText: write } });
    await w.findAll('[data-testid="wizard-file"] button')[0]!.trigger('click');
    await flushPromises();
    expect(write).toHaveBeenCalledWith(validated[0]![0]!.yaml);
    expect(w.text()).toContain('Copied rulesets/plugin-x.yaml.');
  });

  it('shows the diagnostics when the files do not validate', async () => {
    server.use(
      http.post('/api/v1/catalog/validate', () =>
        HttpResponse.json<Schemas['CatalogValidation']>({
          sha: 'x',
          valid: false,
          errors: 1,
          warnings: 0,
          diagnostics: [
            {
              code: 'CAT1201',
              severity: 'error',
              message: 'no gate covers compliance-framework/plugin-x',
              file: 'rulesets/plugin-x.yaml',
            },
          ],
          pipelines: [],
        }),
      ),
    );
    const w = await mountWizard();
    await pick(w, 'wizard-provider', 'github-public');
    await w.get('[data-testid="wizard-repos"]').setValue('other/repo');
    await next(w);
    expect(w.get('[data-testid="wizard-bases"]').text()).toContain('CAT1201');
    await next(w);
    await w.get('[data-testid="wizard-ruleset"]').setValue('x');
    await w.get('[data-testid="wizard-rule"]').setValue('y');
    await pick(w, 'wizard-taskspec', 'implement');
    await pick(w, 'wizard-queue', 'default');
    await next(w);
    expect(w.get('[data-testid="wizard-verdict"]').text()).toBe(
      '1 errors: fix them in the steps before.',
    );
    expect(w.get('[data-testid="wizard-diagnostics"]').text()).toContain(
      'rulesets/plugin-x.yaml',
    );
    expect(w.find('[data-testid="wizard-decisions"]').exists()).toBe(false);
  });
});
