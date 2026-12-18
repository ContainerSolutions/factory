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
      'bump: [running, fixed]   # bump-fix\nlifecycle: [closed, open]',
    );
    await w.get('[aria-label="Remove fixed from bump"]').trigger('click');
    expect(emitted(w)).toBe(
      'bump: [running]          # bump-fix\nlifecycle: [closed]',
    );
    await w.get('[data-testid="state-values-add"]').trigger('click');
    expect(emitted(w)).toBe(
      'bump: [running, fixed]   # bump-fix\nlifecycle: [closed]\nreview: []',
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
    // The rename is done on Enter or leaving the box, not per keystroke.
    const name = w.get('[aria-label="Override assess-needs-human: rule"]');
    await name.setValue('review-bump-fix');
    await name.trigger('change');
    expect(emitted(w)).toBe('{ review-bump-fix: { assessMode: fix } }');
    await w
      .get('[aria-label="Remove the overrides of assess-needs-human"]')
      .trigger('click');
    expect(emitted(w)).toBe('');
  });

  it("edits one rule's params in place, its other params' comments kept", () => {
    const yaml = [
      'review-bump-fix:',
      '  repoKind: ui        # the ui repo',
      '  reviewChecks: [rules]   # what review runs',
    ].join('\n');
    const w = mountIt(yaml);
    select(w, 'Param 1: value').vm.$emit('update:modelValue', 'go');
    expect(emitted(w)).toBe(
      [
        'review-bump-fix:',
        '  repoKind: go        # the ui repo',
        '  reviewChecks: [rules]   # what review runs',
      ].join('\n'),
    );
  });
});

describe('renaming a key', () => {
  it('renames when the edit is done, not per keystroke, and refuses a name taken', async () => {
    const w = mount(StateValuesBuilder, {
      props: {
        yaml: 'bump: [running]\nlifecycle: [closed]',
        inputId: 'x',
        keys: ['bump', 'lifecycle', 'review'],
      },
      global,
    });
    const name = w.get('[aria-label="State key bump"]');
    // Typing (input events only): nothing is renamed yet.
    (name.element as HTMLInputElement).value = 'rev';
    await name.trigger('input');
    expect(w.emitted('update:yaml')).toBeUndefined();
    // The row is keyed by its place: the box keeps its focus while typing.
    expect(w.findAll('[data-testid="state-values-row"]')).toHaveLength(2);
    await name.setValue('lifecycle');
    await name.trigger('change');
    expect(w.emitted('update:yaml')).toBeUndefined();
    expect(w.get('[data-testid="name-taken"]').text()).toBe(
      'already a key: not renamed',
    );
    await name.setValue('review');
    await name.trigger('keydown', { key: 'Enter' });
    expect(emitted(w)).toBe('review: [running]\nlifecycle: [closed]');
  });
});
