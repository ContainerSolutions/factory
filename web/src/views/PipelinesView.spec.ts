import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, type VueWrapper } from '@vue/test-utils';
import { http, HttpResponse } from 'msw';
import type { Schemas } from '@/api/client';
import bumpsPipeline from '@/components/catalog/testdata/ccf-bumps.pipeline.json';
import { fakeEventSources } from '@/__tests__/eventSource';
import { mountWithApp } from '@/__tests__/mount';
import { clockKey } from '@/composables/useClock';
import { eventSourceKey } from '@/composables/useStream';
import { examples } from '@/mocks/examples';
import { server } from '@/mocks/node';
import PipelinesView from './PipelinesView.vue';

let mounted: VueWrapper | undefined;
afterEach(() => {
  mounted?.unmount();
  mounted = undefined;
  vi.useRealTimers();
});

const summary = examples.get(
  'getPipelineSummary',
) as Schemas['PipelineSummary'];
const listExample = examples.get(
  'listPipelineSummaries',
) as Schemas['PipelineSummaryList'];

/**
 * Serves ccf-bumps' drawing and records the summary requests' paths and windows (and, in
 * `lists`, the list requests' windows). `list.items` is what the list serves next.
 */
function record() {
  const asked: string[] = [];
  const lists: string[] = [];
  const list = { items: listExample.items };
  server.use(
    http.get('/api/v1/pipelines', ({ request }) => {
      const w = new URL(request.url).searchParams.get('window') ?? '24h';
      lists.push(w);
      return HttpResponse.json({ ...listExample, items: list.items });
    }),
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
  return { asked, lists, list };
}

async function mountPage(path = '/pipelines') {
  const es = fakeEventSources();
  const clock = { now: new Date('2026-12-19T10:00:00Z') };
  const { wrapper, router } = await mountWithApp(PipelinesView, {
    path,
    global: {
      provide: { [eventSourceKey]: es.factory, [clockKey]: () => clock.now },
    },
  });
  mounted = wrapper;
  return { wrapper, router, es, clock };
}

const shownItem = (w: VueWrapper) =>
  w
    .findAll('[data-testid="pipelines-item"]')
    .find((i) => i.attributes('aria-current') === 'page')
    ?.text();

describe('PipelinesView', () => {
  it('lists every pipeline and shows the busiest active one: totals, drawing and latest events', async () => {
    const { asked, lists } = record();
    const { wrapper, router } = await mountPage('/pipelines?window=24h');
    // The pick goes in the path, the window kept; the list is asked for once.
    expect(router.currentRoute.value.fullPath).toBe(
      '/pipelines/ccf-bumps?window=24h',
    );
    expect(lists).toEqual(['24h']);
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
    // Every item on the drawing: bump-fix by its counts, the latest event's rule shaded.
    expect(
      wrapper
        .get('[data-node="taskspec:bump-fix"] [data-testid="taskspec-state"]')
        .text(),
    ).toBe('1 running · 1 queued · 1 failed · 4 done');
    expect(
      wrapper
        .get('[data-node="rule:fix-failing-bump"] [data-testid="node-heat"]')
        .attributes('data-heat'),
    ).toBe('0');
    const events = wrapper.findAll('[data-testid="pipeline-event"]');
    expect(events).toHaveLength(2);
    expect(events[1]!.text()).toContain(
      'fired record-bump, review-bump-fix → dispatched review',
    );
    expect(events[0]!.get('a').attributes('href')).toBe(
      '/workitems/wi_01JFQ8K2M3N4P5Q6R7S8T9V0WX?tab=pipeline&pipeline=ccf-bumps',
    );
    expect(wrapper.get('[data-testid="pipeline-events-more"]').text()).toBe(
      '14 older in the window not shown.',
    );
  });

  it('asks for the picked window and keeps it in the URL', async () => {
    const { asked } = record();
    const { wrapper, router } = await mountPage('/pipelines/ccf-bumps');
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
    const { asked } = record();
    const { wrapper, es } = await mountPage('/pipelines/ccf-bumps');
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

  it('keeps the pipeline it picked when a live refetch makes another the busiest', async () => {
    const { asked, lists, list } = record();
    const { wrapper, router, es } = await mountPage();
    expect(shownItem(wrapper)).toMatch(/^ccf-bumps/);
    list.items = listExample.items.map((p) =>
      p.ruleSet === 'ccf-issue-impl'
        ? { ...p, status: 'active', processing: 9 }
        : p.ruleSet === 'ccf-bumps'
          ? { ...p, status: 'idle', processing: 0 }
          : p,
    );
    es.last!.open();
    es.last!.emit('task.updated', examples.get('getTask') as Schemas['Task']);
    await new Promise((r) => setTimeout(r, 1100));
    await flushPromises();
    expect(lists).toEqual(['24h', '24h']);
    expect(wrapper.text()).toContain('ccf-issue-implactive: 9 processing');
    expect(router.currentRoute.value.params.ruleSet).toBe('ccf-bumps');
    expect(shownItem(wrapper)).toMatch(/^ccf-bumps/);
    expect(asked).toEqual(['ccf-bumps 24h', 'ccf-bumps 24h']);
  });

  it('refetches at least every 5 s while updates keep coming, and once after', async () => {
    const { lists } = record();
    const { es } = await mountPage('/pipelines/ccf-bumps');
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout', 'Date'] });
    es.last!.open();
    const task = examples.get('getTask') as Schemas['Task'];
    // An update every 0.5 s for 7 s: never 1 s quiet.
    for (let i = 0; i < 14; i++) {
      es.last!.emit('task.updated', task);
      await vi.advanceTimersByTimeAsync(500);
    }
    expect(lists).toEqual(['24h', '24h']);
    await vi.advanceTimersByTimeAsync(1000);
    expect(lists).toEqual(['24h', '24h', '24h']);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(lists).toHaveLength(3);
  });

  it('says when a live refetch failed, and what time the data shown is from', async () => {
    record();
    const { wrapper, es, clock } = await mountPage('/pipelines/ccf-bumps');
    expect(wrapper.find('[data-testid="pipelines-stale"]').exists()).toBe(
      false,
    );
    server.use(
      http.get('/api/v1/pipelines', () =>
        HttpResponse.json(
          { status: 503, title: 'Unavailable' },
          { status: 503 },
        ),
      ),
    );
    clock.now = new Date('2026-12-19T10:07:00Z');
    es.last!.open();
    es.last!.emit('task.updated', examples.get('getTask') as Schemas['Task']);
    await new Promise((r) => setTimeout(r, 1100));
    await flushPromises();
    expect(wrapper.get('[data-testid="pipelines-stale"]').text()).toBe(
      "Couldn't refresh at 10:07 UTC, showing data from 10:00 UTC.",
    );
    // The totals are still shown, and no error replaces them.
    expect(wrapper.get('[data-testid="tile-processing"]').text()).toContain(
      '2',
    );
    expect(wrapper.find('[role="alert"]').exists()).toBe(false);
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
    const { wrapper } = await mountPage('/pipelines/gone');
    expect(wrapper.text()).toContain('The catalog has no RuleSet gone.');
  });
});
