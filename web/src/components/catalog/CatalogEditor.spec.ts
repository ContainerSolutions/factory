import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, type VueWrapper } from '@vue/test-utils';
import { http, HttpResponse } from 'msw';
import Select from 'primevue/select';
import { mountWithApp } from '@/__tests__/mount';
import { server } from '@/mocks/node';
import { useCatalogStore } from '@/stores/catalog';
import CatalogEditor from './CatalogEditor.vue';

const RULE = `# Fixes a stack's review.
kind: Rule
metadata: { name: fix-stack-review, labels: { pack: docs-epic } }
spec:
  on: [factory.run.completed]
  where: "run.outcome == 'changes-requested'"
  actions:
    - dispatch: { taskSpec: implement, queue: poc }
`;

let mounted: VueWrapper | undefined;

async function mountEditor(props: Record<string, unknown> = {}) {
  const { wrapper } = await mountWithApp(CatalogEditor, {
    props: {
      kind: 'Rule',
      name: 'fix-stack-review',
      path: 'rules/docs-epic/fix-stack-review.yaml',
      source: RULE,
      ...props,
    },
    attachTo: document.body,
  });
  mounted = wrapper;
  return wrapper;
}

const yaml = (w: VueWrapper) =>
  (w.get('[data-testid="editor-yaml"]').element as HTMLTextAreaElement).value;
const field = (w: VueWrapper, key: string) =>
  w.get(`[data-testid="field-${key}"]`).element as HTMLInputElement;

afterEach(() => {
  mounted?.unmount();
  mounted = undefined;
  vi.restoreAllMocks();
});

describe('CatalogEditor', () => {
  it('fills the form from the file, and a form edit rewrites only that line', async () => {
    const w = await mountEditor();
    expect(w.get('[data-testid="editor-path"]').text()).toBe(
      'rules/docs-epic/fix-stack-review.yaml',
    );
    expect(field(w, 'name').value).toBe('fix-stack-review');
    expect(field(w, 'pack').value).toBe('docs-epic');
    expect(field(w, 'on').value).toBe('factory.run.completed');
    await w
      .get('[data-testid="field-on"]')
      .setValue('factory.run.completed, pr.updated');
    await w.get('[data-testid="field-on"]').trigger('change');
    expect(yaml(w)).toBe(
      RULE.replace(
        'on: [factory.run.completed]',
        'on: [factory.run.completed, pr.updated]',
      ),
    );
    await w.get('[data-testid="field-final"]').setValue(true);
    expect(yaml(w)).toContain('  final: true\n');
  });

  it("picks a rule's phase from gate, record, act and notify; none deletes it", async () => {
    const w = await mountEditor();
    const phase = w
      .findAllComponents(Select)
      .find((c) =>
        (c.props('options') as { value?: string }[] | undefined)?.some(
          (o) => o.value === 'gate',
        ),
      )!;
    expect(
      (phase.props('options') as { value: string }[]).map((o) => o.value),
    ).toEqual(['', 'gate', 'record', 'act', 'notify']);
    expect(phase.props('modelValue')).toBe('');
    phase.vm.$emit('update:modelValue', 'notify');
    await flushPromises();
    expect(yaml(w)).toContain('  phase: notify\n');
    phase.vm.$emit('update:modelValue', '');
    await flushPromises();
    expect(yaml(w)).toBe(RULE);
  });

  it("prefills a TaskSpec's Environment picker from its environmentRef", async () => {
    const w = await mountEditor({
      kind: 'TaskSpec',
      name: 'release-docs',
      path: 'taskspecs/release-docs.yaml',
      source: [
        'kind: TaskSpec',
        'metadata: { name: release-docs }',
        'spec:',
        '  workspace:',
        '    repos: [{ ref: compliance-framework/local-dev@main, mode: ro }]',
        '    environmentRef: local-dev-slate   # catalog/environments/local-dev-slate.yaml',
        '',
      ].join('\n'),
    });
    const env = w
      .findAllComponents(Select)
      .find(
        (s) =>
          s.attributes('data-testid') === 'field-environmentRef' &&
          s.props('options') !== undefined,
      )!;
    expect(env.props('modelValue')).toBe('local-dev-slate');
  });

  it("offers a RuleSet's defaults keys from the params of the rules it selects", async () => {
    const w = await mountEditor({
      kind: 'RuleSet',
      name: 'intake',
      path: 'rulesets/intake.yaml',
      source: [
        'kind: RuleSet',
        'metadata: { name: intake }',
        'spec:',
        '  rules:',
        '    refs: [merge-approved]',
        '    selector: { matchLabels: { pack: intake } }',
        '  defaults: { queue: triage }',
        '',
      ].join('\n'),
    });
    await useCatalogStore().load();
    await flushPromises();
    const key = w
      .findAllComponents(Select)
      .find(
        (s) =>
          s.props('ariaLabel') === 'Default 1: key' &&
          s.props('options') !== undefined,
      )!;
    expect(key.props('options')).toEqual([
      'harness',
      'mergeMethod',
      'minApprovals',
      'queue',
    ]);
  });

  it('reads a YAML edit back into the form, and pauses the form while the YAML is broken', async () => {
    const w = await mountEditor();
    await w
      .get('[data-testid="editor-yaml"]')
      .setValue(RULE.replace('docs-epic', 'merge'));
    expect(field(w, 'pack').value).toBe('merge');
    await w.get('[data-testid="editor-yaml"]').setValue('kind: [');
    expect(w.get('[data-testid="editor-yaml-error"]').text()).toContain(
      'the form is paused',
    );
    expect(field(w, 'pack').disabled).toBe(true);
  });

  it('says a bad form value without touching the YAML', async () => {
    const w = await mountEditor();
    await w.get('[data-testid="field-params-toggle"]').trigger('click');
    await w.get('[data-testid="field-params-yaml"]').setValue('a: [');
    await w.get('[data-testid="field-params-yaml"]').trigger('change');
    expect(w.get('[data-testid="editor-form-error"]').text()).toMatch(
      /^Params:/,
    );
    expect(yaml(w)).toBe(RULE);
  });

  it('validates the draft: diagnostics on their field, else the pipeline it lands in', async () => {
    const w = await mountEditor();
    // The actions are cards; "Edit as YAML" gives the field's YAML box.
    await w.get('[data-testid="actions-toggle"]').trigger('click');
    await w
      .get('[data-testid="actions-yaml"]')
      .setValue('- dispatch: { taskSpec: implemnt }');
    await w.get('[data-testid="actions-yaml"]').trigger('change');
    await w.get('[data-testid="editor-validate"]').trigger('click');
    await flushPromises();
    expect(w.get('[data-testid="editor-verdict"]').text()).toBe(
      '1 error with this draft.',
    );
    expect(w.get('[data-testid="diagnostics-actions"]').text()).toBe(
      'CAT200: spec.actions[0].dispatch.taskSpec: TaskSpec "implemnt" does not exist',
    );
    await w
      .get('[data-testid="actions-yaml"]')
      .setValue('- dispatch: { taskSpec: implement }');
    await w.get('[data-testid="actions-yaml"]').trigger('change');
    await w.get('[data-testid="editor-validate"]').trigger('click');
    await flushPromises();
    expect(w.get('[data-testid="editor-verdict"]').text()).toMatch(
      /^Valid with this draft/,
    );
    expect(w.find('[data-testid="diagnostics-actions"]').exists()).toBe(false);
    expect(w.get('[data-testid="pipeline"] h3').text()).toBe('poc-docs-epic');
  });

  it("explains a diagnostic's code, and opens a field's reference from its ?", async () => {
    const w = await mountEditor();
    // The actions are cards; "Edit as YAML" gives the field's YAML box.
    await w.get('[data-testid="actions-toggle"]').trigger('click');
    await w
      .get('[data-testid="actions-yaml"]')
      .setValue('- dispatch: { taskSpec: implemnt }');
    await w.get('[data-testid="actions-yaml"]').trigger('change');
    await w.get('[data-testid="editor-validate"]').trigger('click');
    await flushPromises();
    const code = w.get('[data-testid="diagnostic-code"]');
    expect(code.attributes('aria-expanded')).toBe('false');
    await code.trigger('click');
    expect(w.get('[data-testid="diagnostic-doc"]').text()).toBe(
      "A dispatch or cancel names a TaskSpec that doesn't exist. Fix: Name an existing TaskSpec, or add it to the catalog.",
    );

    expect(w.find('[data-testid="help-text-on"]').exists()).toBe(false);
    // The ? is outside the label, so the input's name is only the label's text.
    const onButton = w.get('[data-testid="help-on"]');
    expect(onButton.element.closest('label')).toBeNull();
    expect(onButton.attributes('aria-controls')).toBe('help-text-on');
    expect(w.get('label[for="editor-on"]').find('button').exists()).toBe(false);
    await onButton.trigger('click');
    const help = w.get('[data-testid="help-text-on"]');
    expect(help.get('code').text()).toBe('spec.on');
    expect(help.get('span').text()).toBe('array, required');
    expect(help.text()).toContain('The event types the rule listens on.');
    expect(help.text()).toContain('issue.opened');
    expect(help.get('a').attributes('href')).toBe(
      '/catalog?tab=reference&ref=Rule:spec.on',
    );
    expect(help.get('a').attributes('target')).toBe('_blank');
    // A label's ? explains the labels it lives in.
    await w.get('[data-testid="help-pack"]').trigger('click');
    expect(w.get('[data-testid="help-text-pack"]').text()).toContain(
      'metadata.labels',
    );
  });

  it('picks references from the catalog, names an unknown one before Validate, and adds actions and where conditions', async () => {
    const w = await mountEditor();
    await useCatalogStore().load();
    await flushPromises();
    const select = (id: string) =>
      w
        .findAllComponents(Select)
        .find(
          (c) =>
            c.attributes('data-testid') === id &&
            c.props('options') !== undefined,
        )!;
    // An unknown queue shows CAT201 under the actions, as validate would.
    expect(w.get('[data-testid="unknown-actions"]').text()).toContain(
      'CAT201: spec.actions[0].dispatch.queue: Queue "poc" does not exist',
    );
    // A single reference is an editable picker of the catalog's RuleSets.
    const ruleSet = select('field-ruleSet');
    expect(ruleSet.props('options')).toEqual(['api', 'ccf-base', 'docs']);
    expect(ruleSet.props('editable')).toBe(true);
    ruleSet.vm.$emit('update:modelValue', 'docs');
    await flushPromises();
    expect(yaml(w)).toContain('  ruleSet: docs\n');
    ruleSet.vm.$emit('update:modelValue', 'dogs');
    await flushPromises();
    expect(w.get('[data-testid="unknown-ruleSet"]').text()).toContain(
      'CAT205: spec.ruleSet: RuleSet "dogs" does not exist',
    );
    // A list gets an "add" picker: event types for on.
    const on = select('pick-on');
    expect(on.props('options')).toContain('pr.opened');
    expect(on.props('options')).toContain('*');
    on.vm.$emit('update:modelValue', 'pr.opened');
    await flushPromises();
    expect(yaml(w)).toContain('on: [factory.run.completed, pr.opened]');
    // The helpers: a dispatch action from pickers, and a state condition on the where.
    select('helper-taskSpec').vm.$emit('update:modelValue', 'review');
    select('helper-queue').vm.$emit('update:modelValue', 'default');
    await flushPromises();
    await w.get('[data-testid="helper-add"]').trigger('click');
    expect(yaml(w)).toContain(
      '- { dispatch: { taskSpec: review, queue: default } }',
    );
    expect(select('helper-key').props('options')).toEqual(['plan', 'triage']);
    select('helper-key').vm.$emit('update:modelValue', 'triage');
    await flushPromises();
    expect(select('helper-value').props('options')).toEqual([
      'done',
      'running',
      'skipped',
    ]);
    select('helper-value').vm.$emit('update:modelValue', 'done');
    await flushPromises();
    await w.get('[data-testid="helper-where"]').trigger('click');
    expect(field(w, 'where').value).toBe(
      "run.outcome == 'changes-requested' && has(item.state.triage) && item.state.triage == 'done'",
    );
  });

  it('clears the verdict when the YAML or the path changes after validating', async () => {
    const w = await mountEditor({ isNew: true });
    await w.get('[data-testid="editor-validate"]').trigger('click');
    await flushPromises();
    expect(w.find('[data-testid="editor-verdict"]').exists()).toBe(true);
    await w.get('[data-testid="field-priority"]').setValue('5');
    await w.get('[data-testid="field-priority"]').trigger('change');
    expect(w.find('[data-testid="editor-validation"]').exists()).toBe(false);
    await w.get('[data-testid="editor-validate"]').trigger('click');
    await flushPromises();
    expect(w.find('[data-testid="editor-verdict"]').exists()).toBe(true);
    await w
      .get('[data-testid="editor-path"]')
      .setValue('rules/docs-epic/other.yaml');
    expect(w.find('[data-testid="editor-validation"]').exists()).toBe(false);
  });

  it("shows the server's refusal", async () => {
    server.use(
      http.post('/api/v1/catalog/validate', () =>
        HttpResponse.json(
          {
            type: 'about:blank',
            title: 'Bad Request',
            status: 400,
            code: 'invalid',
            detail: 'not a YAML file of catalog objects',
            errors: [
              { field: 'documents[0].path', message: 'not a YAML file' },
            ],
          },
          {
            status: 400,
            headers: { 'Content-Type': 'application/problem+json' },
          },
        ),
      ),
    );
    const w = await mountEditor();
    await w.get('[data-testid="editor-validate"]').trigger('click');
    await flushPromises();
    const err = w.get('[data-testid="editor-validate-error"]').text();
    expect(err).toContain("Couldn't validate");
    expect(err).toContain('documents[0].path: not a YAML file');
  });

  it('copies the whole file and says where to paste it', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText },
      configurable: true,
    });
    const w = await mountEditor();
    await w.get('[data-testid="editor-copy"]').trigger('click');
    await flushPromises();
    expect(writeText).toHaveBeenCalledWith(RULE);
    expect(w.get('[data-testid="editor-copied"]').text()).toContain(
      'Paste it into rules/docs-epic/fix-stack-review.yaml',
    );
  });

  it("names a new rule's file after its pack and name until the path is edited", async () => {
    const w = await mountEditor({
      name: undefined,
      isNew: true,
      path: 'rules/docs-epic/new-rule.yaml',
      source: RULE.replace('fix-stack-review', 'new-rule'),
    });
    const path = () =>
      (w.get('[data-testid="editor-path"]').element as HTMLInputElement).value;
    await w.get('[data-testid="field-name"]').setValue('merge-it');
    await w.get('[data-testid="field-name"]').trigger('change');
    expect(path()).toBe('rules/docs-epic/merge-it.yaml');
    await w
      .get('[data-testid="editor-path"]')
      .setValue('rules/shared/merge-it.yaml');
    await w.get('[data-testid="field-pack"]').setValue('merge');
    await w.get('[data-testid="field-pack"]').trigger('change');
    expect(path()).toBe('rules/shared/merge-it.yaml');
  });
});
