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
    // Each rule's phase, then the priority it's ordered by.
    expect(
      wrapper
        .findAll('[data-testid="pipeline-rule-phase"]')
        .map((c) => c.text().replace(/\s+/g, ' ')),
    ).toEqual(['gate 1000', 'act 0', 'act 0']);
    // The drawing labels each rule box with its phase.
    expect(
      wrapper
        .findAll('[data-node^="rule:"]')
        .map((n) => n.get('[data-testid="rule-phase"]').text()),
    ).toEqual(['gate', 'act', 'act']);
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

describe('PipelineView, rules from another RuleSet', () => {
  // The docs-epic pipeline with closed-gate applied from a base RuleSet that selects it.
  const withBase: typeof docsEpic = {
    ...docsEpic,
    rules: docsEpic.rules.map((r) =>
      r.name === 'closed-gate' ? { ...r, from: 'ccf-base' } : r,
    ),
  };

  it('draws them grey, with their RuleSet on hover and in the table', () => {
    const wrapper = mount(PipelineView, { props: { pipeline: withBase } });
    const edge = (id: string) =>
      wrapper
        .findAll('[data-edge]')
        .find((e) => e.attributes('data-edge') === id)!;
    const gate = wrapper.get('[data-node="rule:closed-gate"]');
    expect(gate.attributes('data-from')).toBe('ccf-base');
    expect(gate.get('title').text()).toBe(
      'Rule closed-gate (final), from RuleSet ccf-base',
    );
    expect(gate.get('rect').attributes('stroke-dasharray')).toBe('3 2');
    // A borrowed gate keeps its amber stroke; its label is the table's readable grey.
    expect(gate.get('rect').classes()).toContain('stroke-amber-500');
    // A pale fill the palette has (ccf has no 50: the box drew black).
    expect(gate.get('rect').classes()).toContain('fill-gray-50');
    expect(gate.classes()).toContain('text-ccf-500');
    const own = wrapper.get('[data-node="rule:plan-maintainer-epics"]');
    expect(own.attributes('data-from')).toBeUndefined();
    expect(own.get('rect').attributes('stroke-dasharray')).toBeUndefined();
    // The gate's trigger edge is grey and dotted; the pipeline's own edges aren't.
    expect(
      edge('event:* -> rule:closed-gate').attributes('stroke-dasharray'),
    ).toBe('2 3');
    expect(
      edge('rule:plan-maintainer-epics -> taskspec:plan-epic').attributes(
        'stroke-dasharray',
      ),
    ).toBe('');
    const rows = wrapper.findAll('[data-testid="pipeline-rules"] tbody tr');
    expect(rows[0]!.attributes('data-from')).toBe('ccf-base');
    // Readable in dark mode too: the lighter grey there.
    expect(rows[0]!.classes()).toContain('dark:text-ccf-400');
    expect(rows[0]!.findAll('td').at(-1)!.text()).toBe('from ccf-base');
    expect(rows[1]!.findAll('td').at(-1)!.text()).toBe('');
  });

  it('has a legend under the drawing', () => {
    const wrapper = mount(PipelineView, { props: { pipeline: docsEpic } });
    expect(
      wrapper
        .findAll('[data-testid="pipeline-legend"] li')
        .map((l) => l.text()),
    ).toEqual([
      'event',
      'rule',
      'final rule (gate)',
      'GATE, RECORD, ACT, NOTIFY over a rule: its phase, the order rules run in',
      'TaskSpec',
      'dispatch, trigger or outcome',
      'loop back to an earlier rule',
      '(while x < N): a loop cap, the rule fires while x has run under N times',
      "to or from another RuleSet's rule",
      'applied from another RuleSet (hover: which)',
      'a gate applied from another RuleSet',
    ]);
  });

  it('lists the other overlapping RuleSets under the drawing, one entry each', () => {
    const wrapper = mount(PipelineView, { props: { pipeline: docsEpic } });
    expect(wrapper.get('[data-testid="pipeline-also-evaluated"]').text()).toBe(
      'Also evaluated here: poc-docs-human-review (2 rules)',
    );
    const none = mount(PipelineView, {
      props: { pipeline: { ...docsEpic, alsoEvaluated: undefined } },
    });
    expect(none.find('[data-testid="pipeline-also-evaluated"]').exists()).toBe(
      false,
    );
  });
});
