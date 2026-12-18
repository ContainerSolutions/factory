import { describe, expect, it } from 'vitest';
import { mount } from '@vue/test-utils';
import PrimeVue from 'primevue/config';
import Select from 'primevue/select';
import type { Schemas } from '@/api/client';
import { examples } from '@/mocks/examples';
import { parseDocument } from 'yaml';
import ActionsBuilder from './ActionsBuilder.vue';
import { parseFile, readFields } from './editor';
import RELEASE_TRAIN from './testdata/live-docs-on-release-train.yaml?raw';
import OUTSIDER from './testdata/live-review-outsider-prs.yaml?raw';
import POST_TRIAGE from './testdata/live-post-triage.yaml?raw';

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
    expect(
      w
        .findAll('[data-testid="action-yaml"]')
        .map((t) => (t.element as HTMLTextAreaElement).value),
    ).toEqual(['link: { from: event.object }']);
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

  it('edits set rows, cancel TaskSpecs and effect labels', async () => {
    const w = mountBuilder();
    select(w, 'Key 1: value').vm.$emit('update:modelValue', 'open');
    expect(last(w)[2]).toBe('- set: { lifecycle: open }');
    await w.get('[aria-label="Don\'t cancel implement"]').trigger('click');
    expect(last(w).filter((l) => l.startsWith('- cancel'))).toEqual([
      '- cancel: { taskSpec: review }',
    ]);
    const labels = w.get('[data-testid="action-labels"]');
    await labels.setValue('needs-human, blocked');
    await labels.trigger('change');
    expect(last(w)[0]).toBe(
      '- effect: { op: label.add, target: primary, labels: [needs-human, blocked] }',
    );
    // The builder writes from its yaml prop: each emit starts from the file as given.
    select(w, 'Action 1: op').vm.$emit('update:modelValue', 'comment');
    expect(last(w)[0]).toBe(
      '- effect: { op: comment, target: primary, labels: [needs-human] }',
    );
  });

  it("shows a notify's template picker and its recipients as YAML", async () => {
    const w = mountBuilder(
      '- notify: { template: needs-human, to: [{ item: primary }] }',
    );
    expect(select(w, 'Action 1: Template').props('modelValue')).toBe(
      'needs-human',
    );
    const to = w.get('[data-testid="action-field-to"]');
    expect((to.element as HTMLInputElement).value).toBe('[{ item: primary }]');
    await to.setValue('[{ group: maintainers, via: slack-ccf }]');
    await to.trigger('change');
    expect(last(w)).toEqual([
      '- notify: { template: needs-human, to: [{ group: maintainers, via: slack-ccf }] }',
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

describe('ActionsBuilder on live rules', () => {
  /** A live rule's actions field, as the editor's form reads it (comments included). */
  const actionsOf = (file: string) => {
    const p = parseFile(file, 'Rule', undefined);
    if (!p.ok) throw new Error(p.error);
    return String(readFields(p.docs[p.index]!, 'Rule', file).actions);
  };
  const comments = (t: string) => t.split('\n').filter((l) => l.includes('#'));

  it('edits one card of docs-on-release-train, the multi-line set and every comment kept', () => {
    const yaml = actionsOf(RELEASE_TRAIN);
    const w = mountBuilder(yaml);
    // The fourth card: set { docsGroup: … }; its value changes, nothing else does.
    select(w, 'Key 1: value').vm.$emit('update:modelValue', 'docs');
    const out = w.emitted('update:yaml')!.at(-1)![0] as string;
    expect(parseDocument(out).errors).toEqual([]);
    expect(comments(out)).toEqual(comments(yaml));
    const changed = out
      .split('\n')
      .filter((l) => !yaml.split('\n').includes(l));
    expect(changed).toHaveLength(1);
  });

  it('removes and moves whole actions with their comments, and keeps [] when none is left', async () => {
    const yaml = actionsOf(OUTSIDER);
    const w = mountBuilder(yaml);
    // The two cancels are one card: moved down, both go after the dispatch, comments along.
    await w.get('[aria-label="Move action 1 down"]').trigger('click');
    const out = last(w);
    expect(out[0]).toMatch(/^- dispatch: \{ taskSpec: review-comment/);
    expect(out.slice(1)).toEqual([
      "- cancel: { taskSpec: review }               # one a member's push started",
      '- cancel: { taskSpec: review-comment }       # a newer commit supersedes an in-flight review',
    ]);
    await w.setProps({ yaml: '- cancel: { taskSpec: review }   # why' });
    await w.get('[aria-label="Remove action 1"]').trigger('click');
    expect(last(w)).toEqual(['[]']);
  });

  it('reads a field typed as a map ({ … } but not {{ }}) as a map, not a string', async () => {
    const w = mountBuilder(
      '- dispatch: { taskSpec: review, queue: q, target: { repo: "{{ params.docsRepo }}" } }',
    );
    const target = w.get('[data-testid="action-field-target"]');
    await target.setValue('{ repo: "{{ params.other }}" }');
    await target.trigger('change');
    expect(last(w)).toEqual([
      '- dispatch: { taskSpec: review, queue: q, target: { repo: "{{ params.other }}" } }',
    ]);
  });

  it("shows an effect's = labels as written, and keeps them an expression", async () => {
    const yaml = actionsOf(POST_TRIAGE);
    const w = mountBuilder(yaml);
    const box = w.get('[data-testid="action-labels"]');
    const expr = (box.element as HTMLInputElement).value;
    expect(expr).toMatch(
      /^=\['factory:triaged'\] \+ \(has\(run\.result\.suggestedLabels\)/,
    );
    // Another field changes: the folded expression stays as written.
    const target = w.get('[aria-label="Action 2: target"]');
    await target.setValue('item');
    await target.trigger('change');
    const out = last(w).join('\n');
    expect(out).toContain('labels: >-\n');
    expect(out).toContain('target: item');
    await box.setValue("=['factory:triaged']");
    await box.trigger('change');
    expect(last(w).join('\n')).toContain("=['factory:triaged']");
    expect(last(w).join('\n')).not.toContain('labels: [');
  });
});
