import { describe, expect, it } from 'vitest';
import { mount } from '@vue/test-utils';
import { catalogPipelines } from '@/mocks/catalog';
import PipelineView from './PipelineView.vue';

const docsEpic = catalogPipelines.items[0]!;

describe('PipelineView', () => {
  it('draws the flow, lists the rules in order and the state machine', () => {
    const wrapper = mount(PipelineView, { props: { pipeline: docsEpic } });
    expect(wrapper.get('h3').text()).toBe('poc-docs-epic');
    const graph = wrapper.get('[data-testid="pipeline-graph"]');
    expect(
      graph.findAll('[data-node]').map((n) => n.attributes('data-node')),
    ).toEqual([
      'event:issue.opened',
      'event:factory.run.completed',
      'event:*',
      'rule:closed-gate',
      'rule:plan-maintainer-epics',
      'rule:fix-stack-review',
      'taskspec:docs-review',
      'taskspec:implement',
      'taskspec:plan-epic',
    ]);
    expect(graph.findAll('[data-edge]')).toHaveLength(5);
    expect(
      graph.findAll('[data-testid="edge-label"] tspan').map((l) => l.text()),
    ).toEqual([
      'every event except issue.reop…',
      'changes-requested (while docs…',
    ]);
    expect(
      wrapper.findAll('[data-testid="pipeline-flow"] li').map((l) => l.text()),
    ).toEqual([
      'any event (every event except issue.reopened, pr.reopened) → closed-gate',
      'issue.opened → plan-maintainer-epics',
      'plan-maintainer-epics dispatches plan-epic',
      'docs-review ending changes-requested (while docs-review < 3) → fix-stack-review',
      'fix-stack-review dispatches implement',
    ]);
    const rows = wrapper.findAll('[data-testid="pipeline-rules"] tbody tr');
    expect(rows.map((r) => r.findAll('td')[1]!.text())).toEqual([
      'closed-gategate',
      'plan-maintainer-epics',
      'fix-stack-review(while docs-review < 3)',
    ]);
    expect(rows[0]!.findAll('td')[2]!.text()).toBe(
      'every event except issue.reopened, pr.reopened',
    );
    expect(rows[1]!.findAll('td')[5]!.text()).toBe(
      'dispatch plan-epic on pocset plan = planning',
    );
    const state = wrapper.findAll('[data-testid="pipeline-state"] tbody tr');
    expect(state.map((r) => r.findAll('td').map((c) => c.text()))).toEqual([
      [
        'lifecycle',
        'open, closed',
        'close-on-primary-closed: closed',
        'closed-gate: hasclosed-gate: == closed',
      ],
      [
        'review',
        'running, approved, changes-requested, commented, needs-human',
        'record-review-outcome: ← run.outcome (approved, changes-requested, commented, needs-human)',
        '',
      ],
    ]);
  });

  it('emits the rule picked in the drawing or the table', async () => {
    const wrapper = mount(PipelineView, { props: { pipeline: docsEpic } });
    await wrapper.get('[data-node="rule:fix-stack-review"]').trigger('click');
    await wrapper.get('[data-node="taskspec:implement"]').trigger('click');
    await wrapper
      .get('[data-node="rule:closed-gate"]')
      .trigger('keydown', { key: 'Enter' });
    await wrapper
      .findAll('[data-testid="pipeline-rules"] button')[1]!
      .trigger('click');
    expect(wrapper.emitted('rule')).toEqual([
      ['fix-stack-review'],
      ['closed-gate'],
      ['plan-maintainer-epics'],
    ]);
  });
});
