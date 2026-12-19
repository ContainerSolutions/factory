import { afterEach, describe, expect, it } from 'vitest';
import { flushPromises, type VueWrapper } from '@vue/test-utils';
import { http, HttpResponse } from 'msw';
import type { Schemas } from '@/api/client';
import bumpsPipeline from '@/components/catalog/testdata/ccf-bumps.pipeline.json';
import { fakeEventSources } from '@/__tests__/eventSource';
import { mountWithApp } from '@/__tests__/mount';
import { eventSourceKey } from '@/composables/useStream';
import { examples } from '@/mocks/examples';
import { server } from '@/mocks/node';
import PipelinesView from './PipelinesView.vue';

let mounted: VueWrapper | undefined;
afterEach(() => {
  mounted?.unmount();
  mounted = undefined;
});

const summary = examples.get(
  'getPipelineSummary',
) as Schemas['PipelineSummary'];

/** Serves ccf-bumps' drawing and records the summary requests' paths and windows. */
function record() {
  const asked: string[] = [];
  server.use(
    http.get('/api/v1/catalog/pipelines', () =>
      HttpResponse.json<Schemas['CatalogPipelineList']>({
        sha: '33d3287',
        items: [bumpsPipeline as Schemas['CatalogPipeline']],
      }),
    ),
    http.get('/api/v1/pipelines/:ruleSet', ({ request, params }) => {
      const w = new URL(request.url).searchParams.get('window');
      asked.push(`${String(params.ruleSet)} ${w}`);
      return HttpResponse.json({ ...summary, window: w ?? '24h' });
    }),
  );
  return asked;
}

async function mountPage(path = '/pipelines', ruleSet?: string) {
  const es = fakeEventSources();
  const { wrapper, router } = await mountWithApp(PipelinesView, {
    path,
    props: ruleSet ? { ruleSet } : {},
    global: { provide: { [eventSourceKey]: es.factory } },
  });
  mounted = wrapper;
  return { wrapper, router, es };
}

describe('PipelinesView', () => {
  it('lists every pipeline and shows the busiest active one: totals and drawing', async () => {
    const asked = record();
    const { wrapper } = await mountPage();
    const list = wrapper.findAll('[data-testid="pipelines-item"]');
    expect(list.map((i) => i.text())).toEqual([
      'ccf-baseidle: 0 processing · 0 processed',
      'ccf-bumpsactive: 2 processing · 5 processed',
      'ccf-issue-implidle: 0 processing · 1 processed',
    ]);
    expect(list[1]!.attributes('aria-current')).toBe('page');
    expect(asked).toEqual(['ccf-bumps 24h']);
    expect(wrapper.get('[data-testid="tile-processing"]').text()).toContain(
      '2',
    );
    expect(wrapper.get('[data-testid="tile-processed"]').text()).toContain(
      'in the last 24h',
    );
    expect(wrapper.get('[data-testid="pipeline-retention"]').text()).toContain(
      'keeps 24h of history',
    );
    expect(wrapper.find('[data-node="taskspec:bump-fix"]').exists()).toBe(true);
  });

  it('asks for the picked window and keeps it in the URL', async () => {
    const asked = record();
    const { wrapper, router } = await mountPage(
      '/pipelines/ccf-bumps',
      'ccf-bumps',
    );
    const one = wrapper
      .findAll('[data-testid="pipeline-window"] button')
      .find((b) => b.text() === '1h')!;
    await one.trigger('click');
    await flushPromises();
    expect(router.currentRoute.value.query.window).toBe('1h');
    expect(one.attributes('aria-pressed')).toBe('true');
    expect(asked).toEqual(['ccf-bumps 24h', 'ccf-bumps 1h']);
    expect(wrapper.get('[data-testid="tile-processed"]').text()).toContain(
      'in the last 1h',
    );
  });

  it('refetches once, quietly, after a burst of live updates', async () => {
    const asked = record();
    const { wrapper, es } = await mountPage(
      '/pipelines/ccf-bumps',
      'ccf-bumps',
    );
    expect(es.last!.topics).toEqual(['workitems', 'tasks']);
    es.last!.open();
    const task = examples.get('getTask') as Schemas['Task'];
    es.last!.emit('task.updated', task);
    es.last!.emit('task.updated', task);
    es.last!.emit(
      'workitem.updated',
      (examples.get('getWorkItem') as Schemas['WorkItemDetail']).workItem,
    );
    expect(wrapper.find('[data-testid="tile-processing"]').exists()).toBe(true);
    await new Promise((r) => setTimeout(r, 1100));
    await flushPromises();
    expect(asked).toEqual(['ccf-bumps 24h', 'ccf-bumps 24h']);
    expect(wrapper.find('[data-testid="tile-processing"]').exists()).toBe(true);
  });

  it('says so when the catalog has no such RuleSet', async () => {
    server.use(
      http.get('/api/v1/pipelines/:ruleSet', () =>
        HttpResponse.json(
          { status: 404, title: 'Not Found', code: 'not-found' },
          { status: 404 },
        ),
      ),
    );
    const { wrapper } = await mountPage('/pipelines/gone', 'gone');
    expect(wrapper.text()).toContain('The catalog has no RuleSet gone.');
  });
});
