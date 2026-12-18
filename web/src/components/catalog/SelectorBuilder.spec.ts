import { describe, expect, it } from 'vitest';
import { mount } from '@vue/test-utils';
import Select from 'primevue/select';
import PrimeVue from 'primevue/config';
import SelectorBuilder from './SelectorBuilder.vue';

const rules = [
  { name: 'closed-gate', labels: { pack: 'shared' } },
  { name: 'record-bump', labels: { pack: 'bump-fix' } },
  { name: 'record-bot-pr', labels: { pack: 'bump-fix' } },
  { name: 'triage-outsider-issues', labels: { pack: 'triage' } },
];

function mountBuilder(yaml: string, exclude: string[] = []) {
  return mount(SelectorBuilder, {
    props: {
      yaml,
      inputId: 'editor-selector',
      labels: { pack: ['bump-fix', 'shared', 'triage'] },
      rules,
      exclude,
    },
    global: { plugins: [PrimeVue] },
  });
}

const selects = (w: ReturnType<typeof mountBuilder>) =>
  w.findAllComponents(Select).filter((s) => s.props('options') !== undefined);

describe('SelectorBuilder', () => {
  it('shows matchExpressions as rows and says which rules they select', () => {
    const w = mountBuilder(
      '{ matchExpressions: [{ key: pack, operator: In, values: [bump-fix] }] }',
      ['record-bot-pr'],
    );
    expect(w.findAll('[data-testid="selector-expression"]')).toHaveLength(1);
    expect(
      w.findAll('[data-testid="selector-value"]').map((v) => v.text()),
    ).toEqual(['bump-fix  ×']);
    expect(
      w.get('[data-testid="selector-selects"]').text().replace(/\s+/g, ' '),
    ).toBe('Selects 1 rule: record-bump (1 more excluded)');
  });

  it('writes the YAML as rows change: a value added, the operator changed', async () => {
    const w = mountBuilder(
      '{ matchExpressions: [{ key: pack, operator: In, values: [bump-fix] }] }',
    );
    const [, op, add] = selects(w);
    add!.vm.$emit('update:modelValue', 'shared');
    expect(w.emitted('update:yaml')!.at(-1)).toEqual([
      '{ matchExpressions: [{ key: pack, operator: In, values: [bump-fix, shared] }] }',
    ]);
    op!.vm.$emit('update:modelValue', 'Exists');
    expect(w.emitted('update:yaml')!.at(-1)).toEqual([
      '{ matchExpressions: [{ key: pack, operator: Exists }] }',
    ]);
    await w.get('[data-testid="selector-add-label"]').trigger('click');
    expect(w.emitted('update:yaml')!.at(-1)).toEqual([
      '{ matchExpressions: [{ key: pack, operator: In, values: [bump-fix] }], matchLabels: { pack: "" } }',
    ]);
  });

  it('hides the values of Exists, and toggles to YAML and back', async () => {
    const w = mountBuilder(
      '{ matchExpressions: [{ key: pack, operator: Exists }] }',
    );
    expect(w.findAll('[data-testid="selector-value"]')).toHaveLength(0);
    expect(selects(w)).toHaveLength(2);
    await w.get('[data-testid="selector-toggle"]').trigger('click');
    expect(
      (w.get('[data-testid="selector-yaml"]').element as HTMLTextAreaElement)
        .value,
    ).toBe('{ matchExpressions: [{ key: pack, operator: Exists }] }');
    await w.get('[data-testid="selector-toggle"]').trigger('click');
    expect(w.find('[data-testid="selector-yaml"]').exists()).toBe(false);
  });

  it("keeps YAML it can't show in the box, with a note", () => {
    const w = mountBuilder('{ matchFields: [{ key: a }] }');
    expect(w.get('[data-testid="selector-note"]').text()).toBe(
      'Shown as YAML: it has matchFields.',
    );
    expect(
      w.get('[data-testid="selector-toggle"]').attributes('disabled'),
    ).toBeDefined();
    expect(w.find('[data-testid="selector-selects"]').exists()).toBe(false);
  });

  it('adds a label with a key not used yet, and refuses a key another label has', async () => {
    const w = mount(SelectorBuilder, {
      props: {
        yaml: '{ matchLabels: { pack: shared } }',
        inputId: 'editor-selector',
        labels: { pack: ['shared'], tier: ['x'] },
        rules,
        exclude: [],
      },
      global: { plugins: [PrimeVue] },
    });
    await w.get('[data-testid="selector-add-label"]').trigger('click');
    expect(w.emitted('update:yaml')!.at(-1)).toEqual([
      '{ matchLabels: { pack: shared, tier: "" } }',
    ]);
    await w.setProps({ yaml: '{ matchLabels: { pack: shared, tier: x } }' });
    const n = w.emitted('update:yaml')!.length;
    selects(w)[2]!.vm.$emit('update:modelValue', 'pack');
    await w.vm.$nextTick();
    expect(w.emitted('update:yaml')).toHaveLength(n);
    expect(w.get('[data-testid="selector-label-dup"]').text()).toBe(
      'already a label: not written',
    );
    // Every key used: the new row waits, blank, for one.
    await w.get('[data-testid="selector-add-label"]').trigger('click');
    expect(w.emitted('update:yaml')).toHaveLength(n);
    expect(w.findAll('[data-testid="selector-label"]')).toHaveLength(3);
  });

  it('keeps the comments and block layout of the field it edits', () => {
    const yaml = [
      'matchExpressions:   # the bump-fix pack',
      '  - { key: pack, operator: In, values: [bump-fix] }   # its rules',
      '  - { key: tier, operator: Exists }',
    ].join('\n');
    const w = mountBuilder(yaml);
    selects(w)[1]!.vm.$emit('update:modelValue', 'NotIn');
    expect(w.emitted('update:yaml')!.at(-1)).toEqual([
      [
        // The comment after the key moves to its own line (the yaml library's layout).
        'matchExpressions:',
        '  # the bump-fix pack',
        '  - { key: pack, operator: NotIn, values: [bump-fix] } # its rules',
        '  - { key: tier, operator: Exists }',
      ].join('\n'),
    ]);
  });
});
