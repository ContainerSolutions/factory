import { describe, expect, it } from 'vitest';
import { mount } from '@vue/test-utils';
import PrimeVue from 'primevue/config';
import Select from 'primevue/select';
import type { Schemas } from '@/api/client';
import { examples } from '@/mocks/examples';
import TypedBuilder from './TypedBuilder.vue';

const ref = examples.get('getCatalogReference') as Schemas['CatalogReference'];
const taskSpec = ref.kinds.find((k) => k.kind === 'TaskSpec')!.fields;
/** The reference's fields one level under prefix, as the editor passes them. */
const under = (prefix: string) =>
  taskSpec
    .filter(
      (f) =>
        f.path.startsWith(prefix) && !/[.[]/.test(f.path.slice(prefix.length)),
    )
    .map((f) => ({ name: f.path.slice(prefix.length), field: f }));

function mountIt(yaml: string, each = false) {
  return mount(TypedBuilder, {
    props: {
      yaml,
      inputId: 'x',
      fields: under(each ? 'spec.inputs.*.' : 'spec.limits.'),
      each,
      label: each ? 'Input' : 'Limits',
      testid: 'f',
    },
    global: { plugins: [PrimeVue] },
  });
}
const emitted = (w: ReturnType<typeof mountIt>) =>
  w.emitted('update:yaml')!.at(-1)![0];

describe('TypedBuilder', () => {
  it("shows an object's reference fields as typed inputs, and writes them in place", async () => {
    const w = mountIt('{ maxWallClock: 90m }   # see the header');
    expect(
      (
        w.get('[data-testid="f-fields-maxWallClock"]')
          .element as HTMLInputElement
      ).value,
    ).toBe('90m');
    const turns = w.get('[data-testid="f-fields-maxTurns"]');
    expect(turns.attributes('type')).toBe('number');
    await turns.setValue('40');
    await turns.trigger('change');
    expect(emitted(w)).toBe(
      '{ maxWallClock: 90m, maxTurns: 40 } # see the header',
    );
    const clock = w.get('[data-testid="f-fields-maxWallClock"]');
    await clock.setValue('');
    await clock.trigger('change');
    expect(emitted(w)).toBe('');
  });

  it('shows keys the reference lacks as rows', () => {
    const w = mountIt('{ maxTurns: 3, gpu: 1 }');
    expect(w.findAll('[data-testid="f-fields-other-row"]')).toHaveLength(1);
  });

  it('shows a map of objects as one block per entry: enum picker, YAML list, checkbox', async () => {
    const w = mountIt(
      'mode: { type: string, enum: [assess, fix], default: fix }',
      true,
    );
    expect(w.findAll('[data-testid="f-entry"]')).toHaveLength(1);
    const type = w
      .findAllComponents(Select)
      .find((s) => s.props('ariaLabel') === 'Input mode: type')!;
    expect(type.props('modelValue')).toBe('string');
    const en = w.get('[data-testid="f-mode-enum"]');
    expect((en.element as HTMLInputElement).value).toBe('[assess, fix]');
    await en.setValue('[assess, fix, rerun]');
    await en.trigger('change');
    expect(emitted(w)).toBe(
      'mode: { type: string, enum: [assess, fix, rerun], default: fix }',
    );
    await w.get('[data-testid="f-mode-required"]').setValue(true);
    expect(emitted(w)).toBe(
      'mode: { type: string, enum: [assess, fix], default: fix, required: true }',
    );
    await w.get('[data-testid="f-add"]').trigger('click');
    expect(emitted(w)).toBe(
      'mode: { type: string, enum: [assess, fix], default: fix }\ninput2: { type: string }',
    );
  });

  it("keeps YAML that isn't a map of objects in the box", () => {
    const w = mountIt('mode: string', true);
    expect(w.get('[data-testid="f-note"]').text()).toBe(
      'Shown as YAML: mode is not a map.',
    );
  });

  it('adds an input under a name no input has', async () => {
    const w = mountIt('input2: { type: string }', true);
    await w.get('[data-testid="f-add"]').trigger('click');
    expect(emitted(w)).toBe(
      'input2: { type: string }\ninput3: { type: string }',
    );
  });

  it('edits keys the reference lacks in place: their comments and places kept', async () => {
    const yaml = [
      'gpu: 1          # one GPU',
      'maxTurns: 3     # a cap',
      'zone: eu   # where',
    ].join('\n');
    const w = mountIt(yaml);
    const value = w
      .findAllComponents(Select)
      .find(
        (s) =>
          s.props('ariaLabel') === 'Other field 2: value' &&
          s.props('options') !== undefined,
      )!;
    value.vm.$emit('update:modelValue', 'us');
    expect(emitted(w)).toBe(
      [
        'gpu: 1          # one GPU',
        'maxTurns: 3     # a cap',
        'zone: us   # where',
      ].join('\n'),
    );
    const turns = w.get('[data-testid="f-fields-maxTurns"]');
    await turns.setValue('4');
    await turns.trigger('change');
    expect(emitted(w)).toBe(
      [
        'gpu: 1          # one GPU',
        'maxTurns: 4     # a cap',
        'zone: eu   # where',
      ].join('\n'),
    );
  });
});
