import { afterEach, describe, expect, it, vi } from 'vitest';
import { mount } from '@vue/test-utils';
import PrimeVue from 'primevue/config';
import { defineComponent, h, ref } from 'vue';
import Dialog from '@/volt/Dialog.vue';
import type { Pipeline } from './pipeline';
import PipelineGraph from './PipelineGraph.vue';
import baseJSON from './testdata/ccf-base.pipeline.json';
import bumpsJSON from './testdata/ccf-bumps.pipeline.json';
import issueImplJSON from './testdata/ccf-issue-impl.pipeline.json';
import { FLOOR } from './panzoom';

const base = baseJSON as Pipeline;
const bumps = bumpsJSON as Pipeline;
const issueImpl = issueImplJSON as Pipeline;
/** ccf-bumps with bump-fix on a shared Environment (in the live catalog, release-docs is). */
const withEnv: Pipeline = {
  ...bumps,
  taskSpecs: bumps.taskSpecs.map((t) =>
    t.name === 'bump-fix' ? { ...t, environment: 'local-dev-slate' } : t,
  ),
};

describe('PipelineGraph interaction', () => {
  it('shows a card on hover and on focus, and hides it on Escape', async () => {
    const w = mount(PipelineGraph, { props: { pipeline: withEnv } });
    const rule = w.get('[data-node="rule:record-bump"]');
    await rule.trigger('mouseenter');
    const card = w.get('[data-testid="pipeline-card"]');
    expect(card.attributes('role')).toBe('tooltip');
    expect(card.text()).toContain('Rule record-bump');
    expect(card.text()).toContain("run.spec == 'bump-fix'");
    expect(card.text()).toContain('factory.run.completed, factory.run.failed');
    expect(rule.attributes('aria-describedby')).toBe(card.attributes('id'));
    await rule.trigger('keydown', { key: 'Escape' });
    expect(w.find('[data-testid="pipeline-card"]').exists()).toBe(false);
    // The keyboard gets the same card.
    await w.get('[data-node="taskspec:bump-fix"]').trigger('focus');
    expect(w.get('[data-testid="pipeline-card"]').text()).toContain(
      'Environmentlocal-dev-slate (shared)',
    );
    await w.get('[data-node="taskspec:review"]').trigger('focus');
    expect(w.get('[data-testid="pipeline-card"]').text()).toContain(
      'Environmentinline, or none',
    );
  });

  it("shows an arrow's events, the rule's where and its loop cap", async () => {
    const w = mount(PipelineGraph, { props: { pipeline: bumps } });
    const hit = w
      .findAll('[data-edge-hit]')
      .find(
        (p) =>
          p.attributes('data-edge-hit') ===
          'taskspec:bump-fix -> rule:fix-after-rerun',
      )!;
    expect(hit.attributes('tabindex')).toBe('0');
    await hit.trigger('focus');
    const text = w.get('[data-testid="pipeline-card"]').text();
    expect(text).toContain('Onfactory.run.completed');
    expect(text).toContain('Outcomesrerun');
    expect(text).toContain("run.outcome == 'rerun'");
    expect(text).toContain('while bump-fix < 3');
  });

  it("shows the arrow's card when the pointer is on its text", async () => {
    const w = mount(PipelineGraph, { props: { pipeline: bumps } });
    const label = w
      .findAll('[data-testid="edge-label"]')
      .find((l) =>
        l
          .attributes('data-edge-label')!
          .startsWith('taskspec:bump-fix -> rule:escalate-needs-human'),
      )!;
    expect(label.text()).toBe('completed: blocked +1; failed');
    await label.trigger('mouseenter');
    const text = w.get('[data-testid="pipeline-card"]').text();
    expect(text).toContain('Outcomesblocked, needs-human');
    expect(text).toContain('factory.run.failed');
    await label.trigger('mouseleave');
    await new Promise((r) => setTimeout(r, 200));
    expect(w.find('[data-testid="pipeline-card"]').exists()).toBe(false);
  });

  it('opens rules, TaskSpecs and providers on click', async () => {
    const w = mount(PipelineGraph, { props: { pipeline: bumps } });
    await w
      .get('[data-node="rule:escalate-needs-human@taskspec:review"]')
      .trigger('click');
    await w.get('[data-node="taskspec:review"]').trigger('keydown', {
      key: 'Enter',
    });
    await w.get('[data-node="provider:github"]').trigger('click');
    expect(w.emitted('select')).toEqual([['escalate-needs-human']]);
    expect(w.emitted('open')).toEqual([
      ['taskspecs', 'review'],
      ['providers', 'github-public'],
    ]);
  });

  it('zooms with the toolbar and the wheel, and pans by dragging the background', async () => {
    const w = mount(PipelineGraph, { props: { pipeline: bumps } });
    const canvas = () =>
      w.get('[data-testid="pipeline-canvas"]').attributes('transform');
    const zoom = () => w.get('[data-testid="pipeline-zoom"] span').text();
    expect(zoom()).toBe('100%');
    await w.get('[data-testid="zoom-in"]').trigger('click');
    expect(zoom()).toBe('125%');
    await w.get('[data-testid="zoom-out"]').trigger('click');
    expect(zoom()).toBe('100%');
    const svg = w.get('[data-testid="pipeline-graph"]');
    await svg.trigger('wheel', { deltaY: -200 });
    expect(zoom()).not.toBe('100%');
    await w.get('[data-testid="zoom-size"]').trigger('click');
    expect(canvas()).toBe('translate(0,0) scale(1)');
    await svg.trigger('pointerdown', { clientX: 10, clientY: 10 });
    await svg.trigger('pointermove', { clientX: 50, clientY: 30 });
    await svg.trigger('pointerup');
    expect(canvas()).toBe('translate(40,20) scale(1)');
    // A drag that starts on a node doesn't pan.
    await w
      .get('[data-node="rule:record-bump"] rect')
      .trigger('pointerdown', { clientX: 0, clientY: 0 });
    await svg.trigger('pointermove', { clientX: 90, clientY: 90 });
    expect(canvas()).toBe('translate(40,20) scale(1)');
  });

  it('lights up every box of a hovered rule and the arrows into them', async () => {
    const w = mount(PipelineGraph, { props: { pipeline: base } });
    const lit = () =>
      w.findAll('[data-node].is-lit').map((n) => n.attributes('data-node'));
    const litEdges = () =>
      w
        .findAll('[data-edge]')
        .filter((e) => e.attributes('stroke-width') === '2.2')
        .map((e) => e.attributes('data-edge'));
    expect(lit()).toEqual([]);
    await w
      .get('[data-node="rule:escalate-needs-human@taskspec:review"]')
      .trigger('mouseenter');
    const copies = [
      'rule:escalate-needs-human@taskspec:docs-review-verify',
      'rule:escalate-needs-human@taskspec:implement',
      'rule:escalate-needs-human@taskspec:plan-issue',
      'rule:escalate-needs-human@taskspec:review',
    ];
    expect(lit().sort()).toEqual(copies);
    expect(w.findAll('[data-testid="rule-lit"]')).toHaveLength(4);
    expect(litEdges().sort()).toEqual(
      copies.map((c) => `taskspec:${c.split('@taskspec:')[1]} -> ${c}`),
    );
    // The card still says how many boxes; no ×N badge on them.
    expect(w.get('[data-testid="pipeline-card"]').text()).toContain(
      'Drawn4 times, once after each TaskSpec it reacts to',
    );
    expect(w.findAll('[data-testid="rule-badge"]')).toHaveLength(0);
    // Focus does the same; a rule drawn once lights up alone.
    await w.get('[data-node="rule:close-on-primary-closed"]').trigger('focus');
    expect(lit()).toEqual(['rule:close-on-primary-closed']);
    expect(litEdges()).toEqual([
      'provider:github -> rule:close-on-primary-closed',
    ]);
    // A TaskSpec lights nothing up.
    await w.get('[data-node="taskspec:review"]').trigger('focus');
    expect(lit()).toEqual([]);
  });

  it('has no SVG title, which would be a tooltip over the cards', () => {
    const w = mount(PipelineGraph, { props: { pipeline: base } });
    const svg = w.get('[data-testid="pipeline-graph"]');
    expect(svg.find('title').exists()).toBe(false);
    expect(svg.attributes('aria-label')).toBe('Flow of RuleSet ccf-base');
  });

  it('lists in its legend only what the drawing has', () => {
    const legend = (p: Pipeline) =>
      mount(PipelineGraph, { props: { pipeline: p } })
        .findAll('[data-testid="pipeline-legend"] li')
        .map((l) => l.text());
    // ccf-base: its gate is the banner, so no final rule; no loop, nothing borrowed.
    expect(legend(base)).toEqual([
      'provider: its events start rules',
      'rule',
      'GATE, RECORD, ACT, NOTIFY over a rule: its phase, the order rules run in',
      'TaskSpec',
      'events on the arrow; from a TaskSpec: completed (with outcomes) or failed',
      "hover a rule to see every place it's drawn",
    ]);
    expect(legend(bumps)).toEqual([
      'provider: its events start rules',
      'rule',
      'GATE, RECORD, ACT, NOTIFY over a rule: its phase, the order rules run in',
      'TaskSpec',
      'events on the arrow; from a TaskSpec: completed (with outcomes) or failed',
      'a loop: the rule dispatches a TaskSpec before it',
      "hover a rule to see every place it's drawn",
      "to or from another RuleSet's rule",
      'applied from another RuleSet (hover: which)',
    ]);
    // Every arrow has events on it, whatever its line: the entry shows with any arrow.
    const onlyApplied: Pipeline = {
      ...bumps,
      edges: bumps.edges.filter((e) =>
        bumps.rules.some((r) => r.from && e.to === `rule:${r.name}`),
      ),
    };
    expect(legend(onlyApplied)).toContain(
      'events on the arrow; from a TaskSpec: completed (with outcomes) or failed',
    );
  });
});

describe('PipelineGraph panel', () => {
  afterEach(() => vi.restoreAllMocks());
  /** jsdom lays nothing out: the viewport as a 1400×600 browser would size it. */
  function sized(): void {
    vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1400);
    vi.spyOn(HTMLElement.prototype, 'clientHeight', 'get').mockReturnValue(600);
  }
  const zoom = (w: ReturnType<typeof mount>) =>
    w.get('[data-testid="pipeline-zoom"] span').text();

  it('is the same height for every pipeline', () => {
    const height = (p: Pipeline) =>
      (
        mount(PipelineGraph, { props: { pipeline: p } }).get(
          '[data-testid="pipeline-viewport"]',
        ).element as HTMLElement
      ).style.height;
    expect(height(bumps)).toBe('min(70vh, 720px)');
    expect(height(issueImpl)).toBe(height(bumps));
  });

  it('opens a wide pipeline at a readable zoom, from the left; Fit still fits it', async () => {
    sized();
    const w = mount(PipelineGraph, { props: { pipeline: issueImpl } });
    await w.vm.$nextTick();
    expect(zoom(w)).toBe(`${FLOOR * 100}%`);
    expect(
      w.get('[data-testid="pipeline-canvas"]').attributes('transform'),
    ).toBe(`translate(0,0) scale(${FLOOR})`);
    await w.get('[data-testid="zoom-drawing"]').trigger('click');
    expect(parseInt(zoom(w))).toBeLessThan(FLOOR * 100);
  });

  it('expands to the window, keeps the view, and closes on Escape', async () => {
    const w = mount(PipelineGraph, {
      props: { pipeline: issueImpl },
      attachTo: document.body,
    });
    await w.get('[data-testid="zoom-in"]').trigger('click');
    const before = zoom(w);
    const expand = w.get('[data-testid="pipeline-expand"]');
    await expand.trigger('click');
    expect(w.find('[data-testid="pipeline-expanded"]').exists()).toBe(true);
    expect(expand.attributes('aria-pressed')).toBe('true');
    expect(zoom(w)).toBe(before);
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
    await w.vm.$nextTick();
    expect(w.find('[data-testid="pipeline-expanded"]').exists()).toBe(false);
    w.unmount();
  });

  it('keeps the Dialog around it open when Escape closes the expanded view', async () => {
    const open = ref(true);
    // PrimeVue's Dialog reads the code, the graph the key.
    const escape = () =>
      document.dispatchEvent(
        new KeyboardEvent('keydown', {
          key: 'Escape',
          code: 'Escape',
          bubbles: true,
        }),
      );
    const Host = defineComponent(
      () => () =>
        h(
          Dialog,
          {
            visible: open.value,
            'onUpdate:visible': (v: boolean) => (open.value = v),
            modal: true,
            header: 'Edit Rule',
          },
          () => h(PipelineGraph, { pipeline: issueImpl }),
        ),
    );
    const w = mount(Host, {
      global: { plugins: [PrimeVue], stubs: { transition: false } },
      attachTo: document.body,
    });
    await w.vm.$nextTick();
    const expand = document.querySelector<HTMLElement>(
      '[data-testid="pipeline-expand"]',
    )!;
    expand.click();
    await w.vm.$nextTick();
    expect(
      document.querySelector('[data-testid="pipeline-expanded"]'),
    ).not.toBe(null);
    escape();
    await w.vm.$nextTick();
    expect(document.querySelector('[data-testid="pipeline-expanded"]')).toBe(
      null,
    );
    expect(open.value).toBe(true);
    // Not expanded, Escape is the Dialog's again.
    escape();
    await w.vm.$nextTick();
    expect(open.value).toBe(false);
    w.unmount();
  });

  it('keeps a card inside the expanded window', async () => {
    sized();
    vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(200);
    const w = mount(PipelineGraph, {
      props: { pipeline: issueImpl },
      attachTo: document.body,
    });
    await w.vm.$nextTick();
    await w.get('[data-testid="pipeline-expand"]').trigger('click');
    // Panned 500px down: a card at its box would start below 600 - 200.
    const svg = w.get('[data-testid="pipeline-graph"]');
    await svg.trigger('pointerdown', { clientX: 10, clientY: 10 });
    await svg.trigger('pointermove', { clientX: 10, clientY: 510 });
    await svg.trigger('pointerup');
    const low = w.get('[data-node="provider:github"]');
    await low.trigger('mouseenter');
    await w.vm.$nextTick();
    await w.vm.$nextTick();
    const top = parseFloat(
      (w.get('[data-testid="pipeline-card"]').element as HTMLElement).style.top,
    );
    expect(top).toBeLessThanOrEqual(400);
    w.unmount();
  });
});
