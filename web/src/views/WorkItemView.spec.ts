import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, type VueWrapper } from '@vue/test-utils';
import { http, HttpResponse } from 'msw';
import type { Schemas } from '@/api/client';
import { confirmDialog, recordCommands } from '@/__tests__/commands';
import { mountWithApp } from '@/__tests__/mount';
import { maintainer, reader } from '@/mocks/session';
import { server } from '@/mocks/node';
import { fakeEventSources } from '@/__tests__/eventSource';
import bumpsPipeline from '@/components/catalog/testdata/ccf-bumps.pipeline.json';
import bumpsItemJSON from '@/components/workitem/testdata/bumps-redispatched.detail.json';
import { eventSourceKey } from '@/composables/useStream';
import WorkItemView from './WorkItemView.vue';

const bumpsItem = bumpsItemJSON as unknown as Schemas['WorkItemDetail'];

let mounted: VueWrapper | undefined;

async function mountItem(id: string, query = '') {
  const { wrapper, router } = await mountWithApp(WorkItemView, {
    path: `/workitems/${id}${query}`,
    props: { id },
    attachTo: document.body,
  });
  mounted = wrapper;
  return { wrapper, router };
}

afterEach(() => {
  mounted?.unmount();
  mounted = undefined;
});

const dialog = () =>
  document.body.querySelector<HTMLElement>('[role="dialog"]');

describe('WorkItemView', () => {
  it('shows the header and the pipeline, with tabs for the tasks and the timeline', async () => {
    const { wrapper } = await mountItem('wi_01JAB3J9T1D2E3F4G5H6J7K8LM');
    expect(wrapper.get('h1').text()).toBe('compliance-framework/docs#42');
    expect(wrapper.get('[data-testid="lane"]').text()).toBe('Running');
    expect(wrapper.findAll('[role="tab"]').map((t) => t.text())).toEqual([
      'Pipeline',
      'LLM tasks1',
      'Timeline',
    ]);
    expect(wrapper.get('[role="tabpanel"]').attributes('aria-labelledby')).toBe(
      'workitem-tab-pipeline',
    );
    // Its RuleSet, docs, isn't one of the mock catalog's pipelines.
    expect(wrapper.find('[data-testid="acted-pipeline"]').text()).toBe(
      'docsno longer in the catalog',
    );
    expect(wrapper.get('nav a').attributes('href')).toBe('/');
    expect(dialog()).toBeNull();
  });

  it('switches tabs through the URL', async () => {
    const { wrapper, router } = await mountItem(
      'wi_01JAB3J9T1D2E3F4G5H6J7K8LM',
    );
    await wrapper.get('[data-tab="tasks"]').trigger('click');
    await flushPromises();
    expect(router.currentRoute.value.query.tab).toBe('tasks');
    expect(wrapper.findAll('[data-testid="llm-task"]')).toHaveLength(1);
    await wrapper
      .get('[data-tab="tasks"]')
      .trigger('keydown', { key: 'ArrowRight' });
    await flushPromises();
    expect(router.currentRoute.value.query.tab).toBe('timeline');
    expect(wrapper.findAll('[data-testid="timeline-event"]')).toHaveLength(1);
  });

  it('opens the "why" panel of a decision, with the catalog SHA from its task', async () => {
    const { wrapper } = await mountItem(
      'wi_01JAB3J9T1D2E3F4G5H6J7K8LM',
      '?tab=timeline',
    );
    await wrapper.get('button[aria-haspopup="dialog"]').trigger('click');
    await flushPromises();
    const why = dialog()!;
    expect(why.getAttribute('aria-label')).toBe(
      'Why: docs / triage-outside-issues',
    );
    expect(
      why.querySelector('[data-testid="why-catalog-sha"]')?.textContent?.trim(),
    ).toBe('9f1e2d3c4b5a69788796a5b4c3d2e1f0a9b8c7d6');
    expect(why.textContent).toContain('"actor.tier": "contributor"');
    expect(why.textContent).toContain('run-cap');
  });

  it('opens the panel of the decision clicked', async () => {
    const { wrapper } = await mountItem(
      'wi_01JAC0ESCALATED0000000000000',
      '?tab=timeline',
    );
    const buttons = wrapper.findAll('button[aria-haspopup="dialog"]');
    await buttons[1]!.trigger('click');
    await flushPromises();
    expect(dialog()!.getAttribute('aria-label')).toBe(
      'Why: api / escalate-needs-human',
    );
    // No task came from this decision, so its catalog commit is unknown.
    expect(
      dialog()!.querySelector('[data-testid="why-catalog-sha"]')?.textContent,
    ).toContain('not recorded');
  });

  it('says when the work item does not exist', async () => {
    const { wrapper } = await mountItem('wi_missing');
    expect(wrapper.get('h1').text()).toBe('Work item not found');
    expect(wrapper.text()).toContain('wi_missing');
  });

  it('reports a failure to load', async () => {
    server.use(
      http.get('/api/v1/workitems/:id', () =>
        HttpResponse.json<Schemas['Problem']>(
          { type: 'about:blank', title: 'Unavailable', status: 503 },
          {
            status: 503,
            headers: { 'Content-Type': 'application/problem+json' },
          },
        ),
      ),
    );
    const { wrapper } = await mountItem('wi_01JAB3J9T1D2E3F4G5H6J7K8LM');
    expect(wrapper.get('[role="alert"]').text()).toContain(
      "Couldn't load the work item: Unavailable",
    );
  });

  it('loads the new work item when the id changes', async () => {
    const { wrapper } = await mountItem('wi_01JAB3J9T1D2E3F4G5H6J7K8LM');
    await wrapper.setProps({ id: 'wi_01JAC0WAITING000000000000000' });
    await flushPromises();
    expect(wrapper.get('h1').text()).toBe('compliance-framework/ui#88');
  });
});

describe('WorkItemView live', () => {
  const ID = bumpsItem.workItem.metadata.name;
  /** Before the redispatch: bump-fix failed. */
  const failed = structuredClone(bumpsItem);
  failed.events = failed.events.slice(0, 4);
  failed.tasks = failed.tasks.slice(0, 1);
  failed.runs = failed.runs.slice(0, 1);

  it('shows a redispatched task running again without a refresh', async () => {
    let detail: Schemas['WorkItemDetail'] = failed;
    server.use(
      http.get(`/api/v1/workitems/${ID}`, () => HttpResponse.json(detail)),
      http.get('/api/v1/catalog/pipelines', () =>
        HttpResponse.json<Schemas['CatalogPipelineList']>({
          sha: '33d3287',
          items: [bumpsPipeline as Schemas['CatalogPipeline']],
        }),
      ),
    );
    const es = fakeEventSources();
    const { wrapper, router } = await mountWithApp(WorkItemView, {
      path: `/workitems/${ID}`,
      props: { id: ID },
      global: { provide: { [eventSourceKey]: es.factory } },
    });
    mounted = wrapper;
    const openBumpFix = async () => {
      await router.push(`/workitems/${ID}`);
      await wrapper.get('[data-node="taskspec:bump-fix"]').trigger('click');
      await vi.waitFor(() =>
        expect(router.currentRoute.value.name).toBe('run'),
      );
      return router.currentRoute.value.params.id;
    };
    const state = () =>
      wrapper
        .get('[data-node="taskspec:bump-fix"] [data-testid="taskspec-state"]')
        .text();
    expect(state()).toBe('failed');
    expect(await openBumpFix()).toBe('run_01JFB0R1BUMPFIX0000000000A');
    expect(es.last!.topics).toEqual([`workitems/${ID}`, 'tasks']);
    detail = bumpsItem;
    es.last!.open();
    // Another item's task changes nothing; this one's reloads it, once for a burst.
    es.last!.emit('task.updated', {
      ...bumpsItem.tasks[1],
      metadata: { ...bumpsItem.tasks[1]!.metadata, workItem: 'wi_other' },
    });
    await new Promise((r) => setTimeout(r, 300));
    await flushPromises();
    expect(state()).toBe('failed');
    es.last!.emit('task.updated', bumpsItem.tasks[1]);
    es.last!.emit('workitem.updated', bumpsItem.workItem);
    await new Promise((r) => setTimeout(r, 300));
    await flushPromises();
    expect(state()).toBe('running');
    // The same box now opens the redispatch's run.
    expect(await openBumpFix()).toBe('run_01JFB0R2BUMPFIX0000000000B');
  });

  it('outlines the task of a TaskSpec with no run yet on the LLM tasks tab', async () => {
    const queued = structuredClone(bumpsItem);
    queued.runs = queued.runs.slice(0, 1);
    queued.tasks[1]!.status = { ...queued.tasks[1]!.status!, phase: 'Pending' };
    server.use(
      http.get(`/api/v1/workitems/${ID}`, () => HttpResponse.json(queued)),
      http.get('/api/v1/catalog/pipelines', () =>
        HttpResponse.json<Schemas['CatalogPipelineList']>({
          sha: '33d3287',
          items: [bumpsPipeline as Schemas['CatalogPipeline']],
        }),
      ),
    );
    const { wrapper } = await mountItem(ID);
    await wrapper.get('[data-node="taskspec:bump-fix"]').trigger('click');
    await flushPromises();
    expect(
      wrapper.findAll('[data-focus]').map((t) => t.attributes('id')),
    ).toEqual(['task-tsk_7d1c0e5a9b2f4c6d8e10']);
  });
});

describe('WorkItemView controls', () => {
  const ID = 'wi_01JAB3J9T1D2E3F4G5H6J7K8LM';

  it('pauses the work item once a maintainer confirms', async () => {
    const bodies = recordCommands();
    const { wrapper } = await mountWithApp(WorkItemView, {
      path: `/workitems/${ID}`,
      props: { id: ID },
      me: maintainer,
      attachTo: document.body,
    });
    mounted = wrapper;
    await wrapper
      .get(`button[aria-label="Pause work item ${ID}"]`)
      .trigger('click');
    await flushPromises();
    expect(dialog()!.textContent).toContain(`Pause work item ${ID}?`);
    await confirmDialog('Pause');
    expect(bodies).toEqual([
      { type: 'pause', target: { scope: 'workitem', name: ID } },
    ]);
    expect(wrapper.get('[data-testid="pause-state"]').text()).toBe(
      'pause sent',
    );
  });

  it('closes the work item: a Closed badge, in the Done lane', async () => {
    const { wrapper } = await mountWithApp(WorkItemView, {
      path: `/workitems/${ID}`,
      props: { id: ID },
      me: maintainer,
      attachTo: document.body,
    });
    mounted = wrapper;
    expect(wrapper.get('[data-testid="lane"]').text()).toBe('Running');
    await wrapper.get('[data-testid="close-workitem"]').trigger('click');
    await flushPromises();
    await confirmDialog('Close');
    expect(wrapper.get('[data-testid="closed"]').text()).toContain(
      'Closed: done',
    );
    expect(wrapper.get('[data-testid="lane"]').text()).toBe(
      'Done (last 7 days)',
    );
  });

  it('goes back to the board once the work item is deleted', async () => {
    const { wrapper, router } = await mountWithApp(WorkItemView, {
      path: `/workitems/${ID}`,
      props: { id: ID },
      me: maintainer,
      attachTo: document.body,
    });
    mounted = wrapper;
    await wrapper.get('[data-testid="delete-workitem"]').trigger('click');
    await flushPromises();
    await confirmDialog('Delete');
    await confirmDialog('Cancel tasks and delete');
    expect(router.currentRoute.value.name).toBe('board');
  });

  it('reloads the work item after a replay, keeping the page', async () => {
    let loads = 0;
    server.use(
      http.get('/api/v1/workitems/:id', () => {
        loads++;
        return undefined;
      }),
    );
    const { wrapper } = await mountWithApp(WorkItemView, {
      path: `/workitems/${ID}?tab=timeline`,
      props: { id: ID },
      me: maintainer,
      attachTo: document.body,
    });
    mounted = wrapper;
    expect(loads).toBe(1);
    await wrapper.get('[data-testid="replay"]').trigger('click');
    await flushPromises();
    await confirmDialog('Replay');
    expect(loads).toBe(2);
    expect(wrapper.find('[data-testid="replay-result"]').exists()).toBe(true);
  });

  it('shows a reader no controls', async () => {
    const { wrapper } = await mountWithApp(WorkItemView, {
      path: `/workitems/${ID}`,
      props: { id: ID },
      me: reader,
    });
    mounted = wrapper;
    expect(wrapper.find('[data-testid="pause-controls"]').exists()).toBe(false);
    expect(wrapper.find('[data-testid="workitem-admin"]').exists()).toBe(false);
  });
});
