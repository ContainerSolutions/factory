import { describe, expect, it } from 'vitest';
import { mount } from '@vue/test-utils';
import PrimeVue from 'primevue/config';
import Select from 'primevue/select';
import OverridesBuilder from './OverridesBuilder.vue';
import StateValuesBuilder from './StateValuesBuilder.vue';

const global = { plugins: [PrimeVue] };
const emitted = (w: { emitted: (e: string) => unknown[][] | undefined }) =>
  w.emitted('update:yaml')!.at(-1)![0];

describe('StateValuesBuilder', () => {
  const yaml = 'bump: [running, fixed]   # bump-fix\nlifecycle: [closed]';
  const mountIt = () =>
    mount(StateValuesBuilder, {
      props: { yaml, inputId: 'x', keys: ['bump', 'lifecycle', 'review'] },
      global,
    });

  it('shows each key with its values as chips', () => {
    const w = mountIt();
    expect(w.findAll('[data-testid="state-values-row"]')).toHaveLength(2);
    expect(
      w
        .findAll('[data-testid="state-value"]')
        .map((c) => c.text().replace(/\s+×$/, '')),
    ).toEqual(['running', 'fixed', 'closed']);
  });

  it('adds and removes values and keys in place', async () => {
    const w = mountIt();
    const add = w.get('[aria-label="lifecycle: add a value"]');
    await add.setValue('open');
    await add.trigger('change');
    expect(emitted(w)).toBe(
      'bump: [running, fixed] # bump-fix\nlifecycle: [closed, open]',
    );
    await w.get('[aria-label="Remove fixed from bump"]').trigger('click');
    expect(emitted(w)).toBe('bump: [running] # bump-fix\nlifecycle: [closed]');
    await w.get('[data-testid="state-values-add"]').trigger('click');
    expect(emitted(w)).toBe(
      'bump: [running, fixed] # bump-fix\nlifecycle: [closed]\nreview: []',
    );
    await w.get('[aria-label="Remove bump"]').trigger('click');
    expect(emitted(w)).toBe('lifecycle: [closed]');
  });
});

describe('OverridesBuilder', () => {
  const mountIt = (yaml: string) =>
    mount(OverridesBuilder, {
      props: {
        yaml,
        inputId: 'x',
        rules: ['assess-needs-human', 'review-bump-fix'],
        paramsOf: (r: string) =>
          r === 'review-bump-fix'
            ? ['repoKind', 'reviewChecks']
            : ['assessMode'],
      },
      global,
    });
  const select = (w: ReturnType<typeof mountIt>, label: string) =>
    w
      .findAllComponents(Select)
      .find(
        (s) =>
          s.props('ariaLabel') === label && s.props('options') !== undefined,
      )!;

  it("shows each rule's params as rows, keys from that rule", () => {
    const w = mountIt('{ review-bump-fix: { repoKind: ui } }');
    expect(select(w, 'Param 1: key').props('options')).toEqual([
      'repoKind',
      'reviewChecks',
    ]);
    select(w, 'Param 1: value').vm.$emit('update:modelValue', 'go');
    expect(emitted(w)).toBe('{ review-bump-fix: { repoKind: go } }');
  });

  it('adds the next selected rule, renames and removes one', async () => {
    const w = mountIt('{ assess-needs-human: { assessMode: fix } }');
    await w.get('[data-testid="overrides-add"]').trigger('click');
    expect(emitted(w)).toBe(
      '{ assess-needs-human: { assessMode: fix }, review-bump-fix: {} }',
    );
    select(w, 'Override assess-needs-human: rule').vm.$emit(
      'update:modelValue',
      'review-bump-fix',
    );
    expect(emitted(w)).toBe('{ review-bump-fix: { assessMode: fix } }');
    await w
      .get('[aria-label="Remove the overrides of assess-needs-human"]')
      .trigger('click');
    expect(emitted(w)).toBe('');
  });
});
