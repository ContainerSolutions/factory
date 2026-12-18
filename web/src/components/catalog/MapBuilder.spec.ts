import { describe, expect, it } from 'vitest';
import { mount } from '@vue/test-utils';
import PrimeVue from 'primevue/config';
import Select from 'primevue/select';
import MapBuilder from './MapBuilder.vue';

function mountBuilder(yaml: string) {
  return mount(MapBuilder, {
    props: {
      yaml,
      inputId: 'editor-params',
      label: 'Param',
      keys: ['maxRounds'],
      testid: 'field-params',
    },
    global: { plugins: [PrimeVue] },
  });
}
const select = (w: ReturnType<typeof mountBuilder>, label: string) =>
  w
    .findAllComponents(Select)
    .find(
      (s) => s.props('ariaLabel') === label && s.props('options') !== undefined,
    )!;

describe('MapBuilder', () => {
  it('shows a map as rows and writes the field as they change', async () => {
    const w = mountBuilder('{ repoKind: docs, mode: "{{ params.x }}" }');
    expect(w.findAll('[data-testid="field-params-rows-row"]')).toHaveLength(2);
    select(w, 'Param 1: value').vm.$emit('update:modelValue', 'code');
    expect(w.emitted('update:yaml')!.at(-1)).toEqual([
      '{ repoKind: code, mode: "{{ params.x }}" }',
    ]);
    await w.get('[aria-label="Remove Param 1"]').trigger('click');
    expect(w.emitted('update:yaml')!.at(-1)).toEqual([
      '{ mode: "{{ params.x }}" }',
    ]);
  });

  it('adds a row once it has a key, with the keys offered', async () => {
    const w = mountBuilder('');
    await w.get('[data-testid="field-params-rows-add"]').trigger('click');
    expect(w.emitted('update:yaml')).toBeUndefined();
    expect(select(w, 'Param 1: key').props('options')).toEqual(['maxRounds']);
    select(w, 'Param 1: key').vm.$emit('update:modelValue', 'maxRounds');
    expect(w.emitted('update:yaml')!.at(-1)).toEqual(['{ maxRounds: "" }']);
  });

  it("keeps a value that isn't a map in YAML, with a note", () => {
    const w = mountBuilder('[a, b]');
    expect(w.get('[data-testid="field-params-note"]').text()).toBe(
      'Shown as YAML: not a map.',
    );
  });

  it('refuses a key another row has, and keeps the row marked', async () => {
    const w = mountBuilder('{ a: 1, b: 2 }');
    select(w, 'Param 2: key').vm.$emit('update:modelValue', 'a');
    await w.vm.$nextTick();
    expect(w.emitted('update:yaml')).toBeUndefined();
    expect(w.get('[data-testid="field-params-rows-dup"]').text()).toBe(
      'already a key: not written',
    );
  });
});
