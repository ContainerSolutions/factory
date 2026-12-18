import { describe, expect, it } from 'vitest';
import { mount } from '@vue/test-utils';
import PrimeVue from 'primevue/config';
import Select from 'primevue/select';
import type { Schemas } from '@/api/client';
import { examples } from '@/mocks/examples';
import ActionsBuilder from './ActionsBuilder.vue';

const reference = examples.get(
  'getCatalogReference',
) as Schemas['CatalogReference'];

const ACTIONS = [
  '- effect: { op: label.add, target: primary, labels: [needs-human] }',
  '- dispatch: { taskSpec: review, queue: default, inputs: { mode: "{{ params.mode }}" } }',
  '- set: { lifecycle: closed }',
  '- cancel: { taskSpec: implement }',
  '- cancel: { taskSpec: review }',
  '- link: { from: event.object }',
].join('\n');

function mountBuilder(yaml = ACTIONS) {
  return mount(ActionsBuilder, {
    props: {
      yaml,
      inputId: 'editor-actions',
      names: {
        TaskSpec: ['implement', 'review'],
        Queue: ['default'],
        Template: ['needs-human'],
      } as never,
      state: { keys: ['lifecycle'], values: { lifecycle: ['open', 'closed'] } },
      inputsOf: (ts: string) => (ts === 'review' ? ['mode', 'target'] : []),
      reference,
      refHref: (p: string) => `/catalog?tab=reference&ref=Rule:${p}`,
    },
    global: { plugins: [PrimeVue] },
  });
}

const last = (w: ReturnType<typeof mountBuilder>) =>
  (w.emitted('update:yaml')!.at(-1) as string[])[0]!.split('\n');
const select = (w: ReturnType<typeof mountBuilder>, label: string) =>
  w
    .findAllComponents(Select)
    .find(
      (s) => s.props('ariaLabel') === label && s.props('options') !== undefined,
    )!;

describe('ActionsBuilder', () => {
  it('shows each action as a card, cancels together, unknown types as YAML', () => {
    const w = mountBuilder();
    expect(w.findAll('li').map((li) => li.attributes('data-testid'))).toEqual([
      'action-effect',
      'action-dispatch',
      'action-set',
      'action-cancel',
      'action-link',
    ]);
    expect(
      w.findAll('[data-testid="action-cancel-spec"]').map((s) => s.text()),
    ).toEqual(['implement  ×', 'review  ×']);
    expect(w.get('[data-testid="action-link"]').text()).toContain(
      'Shown as YAML: link has no card.',
    );
    expect(w.get('[data-testid="action-effect"]').text()).toContain(
      'Shown as YAML: effect has no card.',
    );
    expect(
      w
        .findAll('[data-testid="action-yaml"]')
        .map((t) => (t.element as HTMLTextAreaElement).value),
    ).toEqual([
      'effect: { op: label.add, target: primary, labels: [needs-human] }',
      'link: { from: event.object }',
    ]);
    expect(w.get('[aria-label="About dispatch"]').attributes('href')).toBe(
      '/catalog?tab=reference&ref=Rule:spec.actions[].dispatch',
    );
    expect(select(w, 'Input 1: key').props('options')).toEqual([
      'mode',
      'target',
    ]);
  });

  it('writes the field as cards change: a picker, a reorder, a removal', async () => {
    const w = mountBuilder();
    select(w, 'Action 2: Queue').vm.$emit('update:modelValue', 'bumps');
    expect(last(w)[1]).toBe(
      '- dispatch: { taskSpec: review, queue: bumps, inputs: { mode: "{{ params.mode }}" } }',
    );
    await w.get('[aria-label="Move action 3 up"]').trigger('click');
    expect(last(w).slice(0, 3)).toEqual([
      '- effect: { op: label.add, target: primary, labels: [needs-human] }',
      '- set: { lifecycle: closed }',
      '- dispatch: { taskSpec: review, queue: default, inputs: { mode: "{{ params.mode }}" } }',
    ]);
    await w.get('[aria-label="Remove action 4"]').trigger('click');
    expect(last(w)).not.toContain('- cancel: { taskSpec: implement }');
    expect(last(w)).toHaveLength(4);
  });

  it('edits set rows and cancel TaskSpecs', async () => {
    const w = mountBuilder();
    select(w, 'Key 1: value').vm.$emit('update:modelValue', 'open');
    expect(last(w)[2]).toBe('- set: { lifecycle: open }');
    await w.get('[aria-label="Don\'t cancel implement"]').trigger('click');
    expect(last(w).filter((l) => l.startsWith('- cancel'))).toEqual([
      '- cancel: { taskSpec: review }',
    ]);
  });

  it('adds an action of a type with the fields it needs', () => {
    const w = mountBuilder('- set: { lifecycle: closed }');
    w.get('[data-testid="actions-add"]')
      .findComponent(Select)
      .vm.$emit('update:modelValue', 'dispatch');
    expect(last(w)).toEqual([
      '- set: { lifecycle: closed }',
      '- { dispatch: { taskSpec: "", queue: "" } }',
    ]);
  });

  it("shows a dispatch's other fields as YAML values, and offers the missing ones", async () => {
    const w = mountBuilder(
      '- dispatch: { taskSpec: review, queue: q, harness: { name: claude } }',
    );
    const harness = w.get('[data-testid="action-field-harness"]');
    expect((harness.element as HTMLInputElement).value).toBe(
      '{ name: claude }',
    );
    expect(select(w, 'Action 1: add a field').props('options')).toEqual([
      'requires',
      'context',
      'target',
    ]);
    await harness.setValue('{ name: codex }');
    await harness.trigger('change');
    expect(last(w)).toEqual([
      '- dispatch: { taskSpec: review, queue: q, harness: { name: codex } }',
    ]);
  });

  it('keeps a field the reference does not list as YAML on its card', () => {
    const w = mountBuilder(
      '- dispatch: { taskSpec: review, queue: q, retries: 2 }',
    );
    expect(w.get('[data-testid="action-dispatch"]').text()).toContain(
      "Shown as YAML: retries isn't a dispatch field.",
    );
  });
});
