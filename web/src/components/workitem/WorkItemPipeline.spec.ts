import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, type VueWrapper } from '@vue/test-utils';
import { delay, http, HttpResponse } from 'msw';
import type { Schemas } from '@/api/client';
import { mountWithApp } from '@/__tests__/mount';
import type { Pipeline } from '@/components/catalog/pipeline';
import baseJSON from '@/components/catalog/testdata/ccf-base.pipeline.json';
import bumpsJSON from '@/components/catalog/testdata/ccf-bumps.pipeline.json';
import issueImplJSON from '@/components/catalog/testdata/ccf-issue-impl.pipeline.json';
import { server } from '@/mocks/node';
import WorkItemPipeline from './WorkItemPipeline.vue';
import bumpsItemJSON from './testdata/bumps-redispatched.detail.json';
import issueItemJSON from './testdata/issue-impl-review.detail.json';

type Detail = Schemas['WorkItemDetail'];
const bumpsItem = bumpsItemJSON as unknown as Detail;
const issueItem = issueItemJSON as unknown as Detail;
const pipelines = [baseJSON, bumpsJSON, issueImplJSON] as Pipeline[];

let mounted: VueWrapper | undefined;
afterEach(() => {
  mounted?.unmount();
  mounted = undefined;
});
beforeEach(() => {
  server.use(
    http.get('/api/v1/catalog/pipelines', () =>
      HttpResponse.json<Schemas['CatalogPipelineList']>({
        sha: '33d3287',
        items: pipelines,
      }),
    ),
  );
});

async function mountTab(detail: Detail, query = '') {
  const { wrapper, router } = await mountWithApp(WorkItemPipeline, {
    path: `/workitems/${detail.workItem.metadata.name}?tab=pipeline${query}`,
    props: { detail },
  });
  mounted = wrapper;
  return { wrapper, router };
}

const acted = (w: VueWrapper) =>
  w.findAll('[data-testid="acted-pipeline"]').map((b) => b.text());
const shownName = (w: VueWrapper) =>
  w.get('[data-testid="workitem-pipeline"] h3').text();
const stateOf = (w: VueWrapper, spec: string) => {
  const t = w.find(
    `[data-node="taskspec:${spec}"] [data-testid="taskspec-state"]`,
  );
  return t.exists() ? t.text() : undefined;
};

describe('WorkItemPipeline', () => {
  it('links to every item on the shown pipeline', async () => {
    const { wrapper } = await mountTab(bumpsItem);
    const all = wrapper.get('[data-testid="pipeline-all-items"]');
    expect(all.text()).toBe('all items on ccf-bumps →');
    expect(all.attributes('href')).toBe('/pipelines/ccf-bumps');
  });

  it('lists the pipelines that acted, latest first, and shows the one in progress', async () => {
    const { wrapper } = await mountTab(bumpsItem);
    expect(acted(wrapper)).toEqual([
      'ccf-bumpsin progress · 2026-12-18 09:40:01 UTC',
      'ccf-base2026-12-18 08:31:01 UTC',
    ]);
    expect(
      wrapper
        .findAll('[data-testid="acted-pipeline"]')
        .map((b) => b.attributes('aria-current')),
    ).toEqual(['true', undefined]);
    expect(shownName(wrapper)).toBe('ccf-bumps');
    // The redispatched bump-fix runs again: blue.
    expect(stateOf(wrapper, 'bump-fix')).toBe('running');
    expect(wrapper.find('[data-testid="taskspec-active"]').exists()).toBe(true);
    expect(wrapper.get('[data-testid="pipeline-step"]').text()).toBe(
      'Now (live)',
    );
  });

  it('switches pipelines through the URL', async () => {
    const { wrapper, router } = await mountTab(bumpsItem);
    await wrapper
      .findAll('[data-testid="acted-pipeline"]')[1]!
      .trigger('click');
    await flushPromises();
    expect(router.currentRoute.value.query).toMatchObject({
      tab: 'pipeline',
      pipeline: 'ccf-base',
    });
    expect(shownName(wrapper)).toBe('ccf-base');
    // A task outlined on the LLM tasks tab earlier isn't carried along.
    const { wrapper: back, router: r2 } = await mountTab(
      bumpsItem,
      '&task=tsk_7d1c0e5a9b2f4c6d8e10',
    );
    await back.findAll('[data-testid="acted-pipeline"]')[1]!.trigger('click');
    await flushPromises();
    expect(r2.currentRoute.value.query.task).toBeUndefined();
    back.unmount();
    const { wrapper: direct } = await mountTab(issueItem, '&pipeline=ccf-base');
    expect(shownName(direct)).toBe('ccf-base');
  });

  it('shows the item as it was right after an event, and back to now', async () => {
    const { wrapper } = await mountTab(bumpsItem);
    const slider = wrapper.get('[data-testid="pipeline-slider"]');
    expect(slider.attributes('max')).toBe('5');
    await slider.setValue('2');
    expect(wrapper.get('[data-testid="pipeline-step"]').text()).toBe(
      'Right after factory.run.failed · 2026-12-18 08:31:00 UTC (event 3 of 5)',
    );
    expect(stateOf(wrapper, 'bump-fix')).toBe('failed');
    expect(
      wrapper
        .get('[data-node="rule:record-bump"] [data-testid="node-heat"]')
        .attributes('data-heat'),
    ).toBe('0');
    // New events don't move it.
    const more = structuredClone(bumpsItem);
    more.events.push({
      ...more.events[3]!,
      id: 'github-public/gh-agent-412-labeled-2',
      time: '2026-12-18T10:00:00Z',
    });
    await wrapper.setProps({ detail: more });
    expect(stateOf(wrapper, 'bump-fix')).toBe('failed');
    await slider.setValue('6');
    expect(wrapper.get('[data-testid="pipeline-step"]').text()).toBe(
      'Now (live)',
    );
    expect(stateOf(wrapper, 'bump-fix')).toBe('running');
  });

  it('shows the issue-impl path with review running and the steps before it done', async () => {
    const { wrapper } = await mountTab(issueItem);
    expect(shownName(wrapper)).toBe('ccf-issue-impl');
    expect(stateOf(wrapper, 'plan-issue')).toBe('completed: single');
    expect(stateOf(wrapper, 'implement')).toBe('completed: pr-opened');
    expect(stateOf(wrapper, 'review')).toBe('running');
    expect(stateOf(wrapper, 'merge')).toBeUndefined();
  });

  it('says when older history has aged out, and lists rules no longer in the catalog', async () => {
    const d = structuredClone(issueItem);
    d.events = d.events.slice(1);
    d.workItem.status!.decisions![0]!.rule = 'plan-new-issues';
    const { wrapper } = await mountTab(d);
    expect(wrapper.get('[data-testid="pipeline-aged-out"]').text()).toContain(
      'this starts at the oldest event the work item still has, 2026-12-18 10:00:01 UTC',
    );
    expect(wrapper.get('[data-testid="pipeline-missing"]').text()).toContain(
      'ccf-issue-impl / plan-new-issues · last 2026-12-18 10:00:01 UTC',
    );
    const { wrapper: clean } = await mountTab(issueItem);
    expect(clean.find('[data-testid="pipeline-aged-out"]').exists()).toBe(
      false,
    );
    expect(clean.find('[data-testid="pipeline-missing"]').exists()).toBe(false);
  });

  it('says it is loading, not that the pipelines are gone, until they load', async () => {
    server.use(
      http.get('/api/v1/catalog/pipelines', async () => {
        await delay('infinite');
        return HttpResponse.json({});
      }),
    );
    const { wrapper } = await mountTab(bumpsItem);
    expect(wrapper.get('[data-testid="pipelines-loading"]').text()).toBe(
      'Loading pipelines…',
    );
    expect(wrapper.findAll('[data-testid="acted-pipeline"]')).toHaveLength(0);
    expect(wrapper.text()).not.toContain('no longer in the catalog');
  });

  it('shows only the error when the pipelines fail to load', async () => {
    server.use(
      http.get('/api/v1/catalog/pipelines', () =>
        HttpResponse.json<Schemas['Problem']>(
          { type: 'about:blank', title: 'Unavailable', status: 503 },
          {
            status: 503,
            headers: { 'Content-Type': 'application/problem+json' },
          },
        ),
      ),
    );
    const { wrapper } = await mountTab(bumpsItem);
    expect(wrapper.get('[role="alert"]').text()).toContain(
      "Couldn't load the pipelines: Unavailable",
    );
    expect(wrapper.find('[data-testid="pipelines-loading"]').exists()).toBe(
      false,
    );
    expect(wrapper.findAll('[data-testid="acted-pipeline"]')).toHaveLength(0);
    expect(wrapper.text()).not.toContain('no longer in the catalog');
  });

  it('calls a RuleSet gone only once the pipelines loaded without it', async () => {
    server.use(
      http.get('/api/v1/catalog/pipelines', () =>
        HttpResponse.json<Schemas['CatalogPipelineList']>({
          sha: '33d3287',
          items: [baseJSON as Pipeline],
        }),
      ),
    );
    const { wrapper } = await mountTab(bumpsItem);
    expect(acted(wrapper)).toEqual([
      'ccf-bumpsno longer in the catalog',
      'ccf-base2026-12-18 08:31:01 UTC',
    ]);
    expect(
      wrapper
        .findAll('[data-testid="acted-pipeline"]')[0]!
        .attributes('disabled'),
    ).toBeDefined();
    expect(shownName(wrapper)).toBe('ccf-base');
  });

  it('says when no pipeline has acted', async () => {
    const d = structuredClone(issueItem);
    d.workItem.status!.decisions = [];
    d.tasks = [];
    const { wrapper } = await mountTab(d);
    expect(wrapper.get('[data-testid="pipeline-none"]').text()).toBe(
      'No pipeline has acted on this work item yet.',
    );
  });

  it("opens a TaskSpec's latest run, the redispatch's once there is one", async () => {
    // Before the redispatch: only the failed task and its run.
    const before = structuredClone(bumpsItem);
    before.tasks = before.tasks.slice(0, 1);
    before.runs = before.runs.slice(0, 1);
    const { wrapper, router } = await mountTab(before);
    const box = () => wrapper.get('[data-node="taskspec:bump-fix"]');
    await box().trigger('click');
    await vi.waitFor(() =>
      expect(router.currentRoute.value.params).toEqual({
        id: 'run_01JFB0R1BUMPFIX0000000000A',
      }),
    );
    // Redispatched: the page reloads quietly, and the same box opens the new run.
    await router.push(
      `/workitems/${bumpsItem.workItem.metadata.name}?tab=pipeline`,
    );
    await wrapper.setProps({ detail: bumpsItem });
    await box().trigger('keydown', { key: 'Enter' });
    await vi.waitFor(() =>
      expect(router.currentRoute.value.params).toEqual({
        id: 'run_01JFB0R2BUMPFIX0000000000B',
      }),
    );
    expect(router.currentRoute.value.name).toBe('run');
  });

  it('opens a rule in the catalog', async () => {
    const { wrapper, router } = await mountTab(bumpsItem);
    await wrapper.get('[data-node="rule:record-bump"]').trigger('click');
    await vi.waitFor(() =>
      expect(router.currentRoute.value.name).toBe('catalog'),
    );
    expect(router.currentRoute.value.query).toEqual({
      tab: 'rules',
      item: 'record-bump',
    });
  });
});
