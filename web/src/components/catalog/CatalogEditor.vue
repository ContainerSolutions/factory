<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue';
import { useRouter } from 'vue-router';
import type { Schemas } from '@/api/client';
import { useCatalogStore } from '@/stores/catalog';
import Button from '@/volt/Button.vue';
import InputText from '@/volt/InputText.vue';
import Message from '@/volt/Message.vue';
import SecondaryButton from '@/volt/SecondaryButton.vue';
import Select from '@/volt/Select.vue';
import Textarea from '@/volt/Textarea.vue';
import DiagnosticLine from './DiagnosticLine.vue';
import PipelineView from './PipelineView.vue';
import RuleHelpers from './RuleHelpers.vue';
import ActionsBuilder from './ActionsBuilder.vue';
import MapBuilder from './MapBuilder.vue';
import SelectorBuilder from './SelectorBuilder.vue';
import OverridesBuilder from './OverridesBuilder.vue';
import StateValuesBuilder from './StateValuesBuilder.vue';
import TypedBuilder from './TypedBuilder.vue';
import { labelValues, matches, readSelector } from './builders';
import TryDraft from './TryDraft.vue';
import {
  diagnosticsByField,
  FIELDS,
  newRulePath,
  parseFile,
  readFields,
  writeField,
  type EditKind,
  type Field,
  type FormValues,
} from './editor';
import { pipelinesOf } from './pipeline';
import {
  andWhere,
  appendAction,
  stateOf,
  unknownRefs,
  type Names,
} from './pickers';
import { fieldKey, findField } from './reference';

/**
 * Edits one catalog object's file: a form for the common fields next to the whole file's YAML.
 * A form edit rewrites that field in the YAML (the file's comments stay); a YAML edit fills the
 * form. "Validate" sends the file as a draft (`POST /catalog/validate`) and shows the
 * diagnostics on the fields and the pipelines with the draft; "Copy YAML" copies the file to
 * paste into the catalog's repository. Nothing is saved: the catalog changes only through git.
 */
const props = defineProps<{
  kind: EditKind;
  /** The object's name; none for a new object. */
  name?: string;
  /** The file's catalog-relative path; a new object's is editable. */
  path: string;
  /** The file as the catalog holds it (or a new object's template). */
  source: string;
  isNew?: boolean;
}>();

const store = useCatalogStore();
const text = ref(props.source);
const path = ref(props.path);
const pathEdited = ref(false);
const objName = ref(props.name);
const form = ref<FormValues>({});
const formError = ref('');
const yamlError = ref('');
const validating = ref(false);
const validation = ref<Schemas['CatalogValidation'] | null>(null);
const failure = ref<{
  message: string;
  fields: Schemas['FieldError'][];
} | null>(null);
const copied = ref('');

const fields = computed(() => FIELDS[props.kind]);

// "?" next to a field opens its entry of the catalog reference (GET /catalog/reference).
const router = useRouter();
onMounted(() => store.loadReference());
const helpOpen = ref<Record<string, boolean>>({});
function fieldRef(f: Field) {
  return findField(store.reference, props.kind, f.path);
}
/** The Reference tab at a field's entry, in a new browser tab so the draft stays here. */
function referenceHref(path: string): string {
  return router.resolve({
    path: '/catalog',
    query: { tab: 'reference', ref: fieldKey(props.kind, path) },
  }).href;
}

/** Reads the YAML back into the form (a text edit, or the file on open). */
function readBack(): void {
  const parsed = parseFile(text.value, props.kind, objName.value);
  if (!parsed.ok) {
    yamlError.value = parsed.error;
    return;
  }
  yamlError.value = '';
  form.value = readFields(parsed.docs[parsed.index]!, props.kind, text.value);
  const n = form.value.name;
  if (typeof n === 'string' && n) objName.value = n;
}
readBack();

watch(text, readBack);

// A verdict is about the text it validated: any edit to the YAML or the path clears it, so
// Copy YAML never sits next to a verdict on other text.
watch([text, path], () => {
  validation.value = null;
  failure.value = null;
  copied.value = '';
});

// A new rule's path follows its pack and name until it is edited.
watch(
  () => [form.value.pack, form.value.name],
  () => {
    if (props.isNew && props.kind === 'Rule' && !pathEdited.value)
      path.value = newRulePath(
        String(form.value.pack ?? ''),
        String(form.value.name ?? ''),
      );
  },
);

// The pickers: the loaded catalog's names for each field that names another object, and the
// event types (the reference's spec.on values, * included).
const names = computed<Names>(() => ({
  TaskSpec: store.namesOf('TaskSpec'),
  Queue: store.namesOf('Queue'),
  Template: store.namesOf('Template'),
  Group: store.namesOf('Group'),
  Provider: store.namesOf('Provider'),
  Environment: store.namesOf('Environment'),
  RuleSet: store.namesOf('RuleSet'),
  Rule: store.namesOf('Rule'),
  event: findField(store.reference, 'Rule', ['spec', 'on'])?.enum ?? [],
}));
/** References the catalog doesn't hold, by field: validate's diagnostics, before Validate. */
const unknown = computed(() =>
  store.summary ? unknownRefs(props.kind, form.value, names.value) : {},
);
const state = computed(() =>
  stateOf(store.ruleSets, store.pipelines, String(form.value.name ?? '')),
);

/** A TaskSpec's declared inputs (the dispatch card's input keys). */
const inputsOf = (name: string) =>
  Object.keys(
    store.taskSpecs.find((t) => t.metadata.name === name)?.spec.inputs ?? {},
  );

// The rule selector builder: the catalog's Rules and their labels, and the excluded rules.
const ruleLabels = computed(() => labelValues(store.rules));
const ruleList = computed(() =>
  store.rules.map((r) => ({
    name: r.metadata.name,
    labels: r.metadata.labels,
  })),
);
const listField = (key: string) =>
  String(form.value[key] ?? '')
    .split(',')
    .map((x) => x.trim())
    .filter(Boolean);
const excluded = computed(() => listField('exclude'));

// The RuleSet's maps: the rules the draft selects (refs ∪ selector − exclude) and their params.
const selectedRules = computed(() => {
  const refs = listField('refs');
  const sel = readSelector(String(form.value.selector ?? ''));
  const s = sel.ok ? sel.value : { labels: [], expressions: [] };
  const any = s.labels.length + s.expressions.length > 0;
  return store.rules
    .filter(
      (r) =>
        refs.includes(r.metadata.name) ||
        (any && matches(s, r.metadata.labels)),
    )
    .map((r) => r.metadata.name)
    .filter((n) => !excluded.value.includes(n));
});
const paramsOf = (rule: string) =>
  Object.keys(
    store.rules.find((r) => r.metadata.name === rule)?.spec.params ?? {},
  );
/** A typed builder's fields: the reference's fields one level under the field (or each entry). */
function typedFields(f: Field) {
  const prefix = f.path.join('.') + (f.each ? '.*.' : '.');
  return (
    store.reference?.kinds.find((k) => k.kind === props.kind)?.fields ?? []
  )
    .filter(
      (r) =>
        r.path.startsWith(prefix) && !/[.[]/.test(r.path.slice(prefix.length)),
    )
    .map((r) => ({ name: r.path.slice(prefix.length), field: r }));
}
const mapKeys = (key: string) =>
  key === 'defaults'
    ? [...new Set(selectedRules.value.flatMap(paramsOf))].sort()
    : undefined;

/** Adds a picked name to a list field. */
function addToList(f: Field, v: unknown): void {
  if (typeof v !== 'string' || !v) return;
  const cur = String(form.value[f.key] ?? '').trim();
  setField(f, cur ? `${cur}, ${v}` : v);
}
function addAction(action: Record<string, unknown>): void {
  const f = fields.value.find((x) => x.key === 'actions')!;
  setField(f, appendAction(String(form.value.actions ?? ''), action));
}
function addWhere(clause: string): void {
  const f = fields.value.find((x) => x.key === 'where')!;
  setField(f, andWhere(String(form.value.where ?? ''), clause));
}

/** A choice field's options, none first (it deletes the field). */
function choices(f: Field): { label: string; value: string }[] {
  return [
    { label: '—', value: '' },
    ...(f.options ?? []).map((o) => ({ label: o, value: o })),
  ];
}

function setField(f: Field, raw: string | boolean): void {
  const r = writeField(text.value, props.kind, objName.value, f, raw);
  if ('error' in r) {
    formError.value = r.error;
    return;
  }
  formError.value = '';
  text.value = r.text;
}

const byField = computed(() =>
  validation.value
    ? diagnosticsByField(validation.value.diagnostics, path.value, props.kind)
    : {},
);
const elsewhere = computed(
  () =>
    validation.value?.diagnostics.filter(
      (d) => d.file !== path.value && d.severity === 'error',
    ) ?? [],
);
const shownPipelines = computed(() =>
  validation.value
    ? pipelinesOf(
        props.kind,
        String(form.value.name ?? ''),
        validation.value.pipelines,
      )
    : [],
);

async function validate(): Promise<void> {
  validating.value = true;
  failure.value = null;
  const sent = { path: path.value, yaml: text.value };
  const r = await store.validateDrafts([sent]);
  validating.value = false;
  // Edited while it ran: the verdict would be about other text.
  if (sent.path !== path.value || sent.yaml !== text.value) return;
  if (r.ok) validation.value = r.validation;
  else {
    validation.value = null;
    failure.value = { message: r.message, fields: r.fields };
  }
}

async function copy(): Promise<void> {
  try {
    await navigator.clipboard.writeText(text.value);
    copied.value = `Copied. Paste it into ${path.value} under the catalog directory of its repository, then commit it with a rules test fixture.`;
  } catch {
    copied.value = "Couldn't copy: select the YAML and copy it yourself.";
  }
}

function count(n: number, noun: string): string {
  return `${n} ${noun}${n === 1 ? '' : 's'}`;
}
</script>

<template>
  <div class="flex flex-col gap-4 text-sm" data-testid="catalog-editor">
    <div class="flex flex-wrap items-center gap-2">
      <span class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
        >File</span
      >
      <InputText
        v-if="isNew"
        v-model="path"
        class="min-w-96 font-mono text-xs"
        aria-label="File path"
        data-testid="editor-path"
        @input="pathEdited = true"
      />
      <code v-else class="text-xs" data-testid="editor-path">{{ path }}</code>
      <span class="text-xs text-ccf-500"
        >relative to the catalog directory</span
      >
    </div>

    <div class="grid gap-4 lg:grid-cols-2">
      <form class="flex flex-col gap-3" aria-label="Fields" @submit.prevent>
        <div v-for="f in fields" :key="f.key" class="flex flex-col gap-1">
          <!-- The ? sits next to the label, not inside it: a button in a label is invalid
               and would join the input's accessible name. -->
          <div class="flex items-center gap-1">
            <label
              :for="`editor-${f.key}`"
              class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
            >
              {{ f.label }}
              <span
                v-if="f.hint"
                class="font-normal text-ccf-600 dark:text-ccf-400"
                >— {{ f.hint }}</span
              >
            </label>
            <button
              v-if="fieldRef(f)"
              type="button"
              class="rounded-full border border-ccf-300 px-1.5 text-[10px] leading-4 text-ccf-600 dark:border-ccf-600 dark:text-ccf-400"
              :aria-label="`About ${f.label}`"
              :aria-expanded="!!helpOpen[f.key]"
              :aria-controls="`help-text-${f.key}`"
              :data-testid="`help-${f.key}`"
              @click="helpOpen[f.key] = !helpOpen[f.key]"
            >
              ?
            </button>
          </div>
          <div
            v-if="helpOpen[f.key] && fieldRef(f)"
            :id="`help-text-${f.key}`"
            class="rounded border border-ccf-200 p-2 text-xs dark:border-ccf-700"
            :data-testid="`help-text-${f.key}`"
          >
            <code>{{ fieldRef(f)!.path }}</code>
            <span class="ms-2 text-ccf-600 dark:text-ccf-400">
              {{ fieldRef(f)!.type
              }}{{ fieldRef(f)!.required ? ', required' : '' }}</span
            >
            <p>{{ fieldRef(f)!.description }}</p>
            <p v-if="fieldRef(f)!.enum?.length">
              One of: <code>{{ fieldRef(f)!.enum!.join(', ') }}</code>
            </p>
            <a
              :href="referenceHref(fieldRef(f)!.path)"
              target="_blank"
              rel="noopener"
              class="underline"
              >In the reference</a
            >
          </div>
          <input
            v-if="f.type === 'bool'"
            :id="`editor-${f.key}`"
            type="checkbox"
            class="h-4 w-4 self-start"
            :checked="form[f.key] === true"
            :disabled="!!yamlError"
            :data-testid="`field-${f.key}`"
            @change="setField(f, ($event.target as HTMLInputElement).checked)"
          />
          <Select
            v-else-if="f.type === 'choice'"
            :input-id="`editor-${f.key}`"
            :model-value="String(form[f.key] ?? '')"
            :options="choices(f)"
            option-label="label"
            option-value="value"
            class="min-w-48 self-start font-mono text-xs"
            :disabled="!!yamlError"
            :data-testid="`field-${f.key}`"
            @update:model-value="setField(f, String($event ?? ''))"
          />
          <SelectorBuilder
            v-else-if="f.builder === 'selector'"
            :yaml="String(form[f.key] ?? '')"
            :input-id="`editor-${f.key}`"
            :disabled="!!yamlError"
            :labels="ruleLabels"
            :rules="ruleList"
            :exclude="excluded"
            :data-testid="`field-${f.key}`"
            @update:yaml="setField(f, $event)"
          />
          <ActionsBuilder
            v-else-if="f.builder === 'actions'"
            :yaml="String(form[f.key] ?? '')"
            :input-id="`editor-${f.key}`"
            :disabled="!!yamlError"
            :names="names"
            :state="state"
            :inputs-of="inputsOf"
            :reference="store.reference"
            :ref-href="referenceHref"
            :data-testid="`field-${f.key}`"
            @update:yaml="setField(f, $event)"
          />
          <MapBuilder
            v-else-if="f.builder === 'map'"
            :yaml="String(form[f.key] ?? '')"
            :input-id="`editor-${f.key}`"
            :disabled="!!yamlError"
            :label="f.label.replace(/s$/, '')"
            :keys="mapKeys(f.key)"
            :testid="`field-${f.key}`"
            @update:yaml="setField(f, $event)"
          />
          <OverridesBuilder
            v-else-if="f.builder === 'overrides'"
            :yaml="String(form[f.key] ?? '')"
            :input-id="`editor-${f.key}`"
            :disabled="!!yamlError"
            :rules="selectedRules"
            :params-of="paramsOf"
            :data-testid="`field-${f.key}`"
            @update:yaml="setField(f, $event)"
          />
          <TypedBuilder
            v-else-if="f.builder === 'typed'"
            :yaml="String(form[f.key] ?? '')"
            :input-id="`editor-${f.key}`"
            :disabled="!!yamlError"
            :fields="typedFields(f)"
            :each="f.each"
            :label="f.each ? f.label.replace(/s$/, '') : f.label"
            :testid="`field-${f.key}`"
            @update:yaml="setField(f, $event)"
          />
          <StateValuesBuilder
            v-else-if="f.builder === 'stateValues'"
            :yaml="String(form[f.key] ?? '')"
            :input-id="`editor-${f.key}`"
            :disabled="!!yamlError"
            :keys="listField('stateKeys')"
            :data-testid="`field-${f.key}`"
            @update:yaml="setField(f, $event)"
          />
          <Textarea
            v-else-if="f.type === 'yaml' || f.type === 'cel'"
            :id="`editor-${f.key}`"
            :model-value="String(form[f.key] ?? '')"
            :rows="f.type === 'cel' ? 3 : 4"
            spellcheck="false"
            class="font-mono text-xs"
            :disabled="!!yamlError"
            :data-testid="`field-${f.key}`"
            @change="setField(f, ($event.target as HTMLTextAreaElement).value)"
          />
          <Select
            v-else-if="f.pick && f.type === 'text'"
            :input-id="`editor-${f.key}`"
            :model-value="String(form[f.key] ?? '')"
            :options="names[f.pick]"
            editable
            class="min-w-64 self-start font-mono text-xs"
            :disabled="!!yamlError"
            :data-testid="`field-${f.key}`"
            @update:model-value="setField(f, String($event ?? ''))"
          />
          <InputText
            v-else
            :id="`editor-${f.key}`"
            :model-value="String(form[f.key] ?? '')"
            class="font-mono text-xs"
            :disabled="!!yamlError"
            :data-testid="`field-${f.key}`"
            @change="setField(f, ($event.target as HTMLInputElement).value)"
          />
          <Select
            v-if="f.pick && f.type === 'list'"
            :model-value="null"
            :options="names[f.pick]"
            filter
            :placeholder="`Add ${f.pick === 'event' ? 'an event type' : `a ${f.pick}`}…`"
            :aria-label="`Add to ${f.label}`"
            class="min-w-48 self-start text-xs"
            :disabled="!!yamlError"
            :data-testid="`pick-${f.key}`"
            @update:model-value="addToList(f, $event)"
          />
          <ul
            v-if="!validation && unknown[f.key]?.length"
            class="text-xs text-red-700 dark:text-red-300"
            :data-testid="`unknown-${f.key}`"
          >
            <li v-for="(d, i) in unknown[f.key]" :key="i">
              <DiagnosticLine :diagnostic="d" />
            </li>
          </ul>
          <ul
            v-if="byField[f.key]?.length"
            class="text-xs text-red-700 dark:text-red-300"
            :data-testid="`diagnostics-${f.key}`"
          >
            <li v-for="(d, i) in byField[f.key]" :key="i">
              <DiagnosticLine :diagnostic="d" />
            </li>
          </ul>
        </div>
        <RuleHelpers
          v-if="kind === 'Rule'"
          :names="names"
          :state="state"
          :disabled="!!yamlError"
          @action="addAction"
          @where="addWhere"
        />
      </form>

      <label class="flex flex-col gap-1">
        <span class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
          >YAML (the whole file)</span
        >
        <Textarea
          v-model="text"
          rows="28"
          wrap="off"
          spellcheck="false"
          class="font-mono text-xs"
          data-testid="editor-yaml"
        />
      </label>
    </div>

    <Message
      v-if="yamlError"
      severity="error"
      role="alert"
      data-testid="editor-yaml-error"
    >
      The YAML doesn't parse, so the form is paused: {{ yamlError }}
    </Message>
    <Message
      v-if="formError"
      severity="error"
      role="alert"
      data-testid="editor-form-error"
    >
      {{ formError }}
    </Message>

    <div class="flex flex-wrap items-center gap-2">
      <Button
        label="Validate"
        :loading="validating"
        data-testid="editor-validate"
        @click="validate"
      />
      <SecondaryButton
        label="Copy YAML"
        data-testid="editor-copy"
        @click="copy"
      />
      <span class="text-xs text-ccf-500"
        >Nothing is saved here: the catalog changes through git.</span
      >
    </div>
    <Message
      v-if="copied"
      severity="info"
      role="status"
      data-testid="editor-copied"
    >
      {{ copied }}
    </Message>

    <Message
      v-if="failure"
      severity="error"
      role="alert"
      data-testid="editor-validate-error"
    >
      Couldn't validate: {{ failure.message }}
      <ul v-if="failure.fields.length" class="mt-1 list-disc ps-5">
        <li v-for="f in failure.fields" :key="f.field">
          <code class="text-xs">{{ f.field }}</code
          >: {{ f.message }}
        </li>
      </ul>
    </Message>

    <section
      v-if="validation"
      aria-label="Validation"
      data-testid="editor-validation"
    >
      <Message
        :severity="validation.valid ? 'success' : 'error'"
        role="status"
        data-testid="editor-verdict"
      >
        {{
          validation.valid
            ? `Valid with this draft (${count(validation.warnings, 'warning')} in the catalog).`
            : `${count(validation.errors, 'error')} with this draft.`
        }}
      </Message>
      <ul
        v-if="byField['']?.length"
        class="mt-2 list-disc ps-5 text-xs"
        data-testid="diagnostics-other"
      >
        <li v-for="(d, i) in byField['']" :key="i">
          <DiagnosticLine :diagnostic="d" />
        </li>
      </ul>
      <details v-if="elsewhere.length" class="mt-2 text-xs">
        <summary>{{ count(elsewhere.length, 'error') }} in other files</summary>
        <ul class="list-disc ps-5">
          <li v-for="(d, i) in elsewhere" :key="i">
            <DiagnosticLine :diagnostic="d" with-file />
          </li>
        </ul>
      </details>
      <p
        v-if="validation.valid && !shownPipelines.length"
        class="mt-2 text-xs text-ccf-600 dark:text-ccf-400"
        data-testid="editor-no-pipeline"
      >
        No RuleSet's pipeline has this {{ kind }}: a RuleSet must select it (a
        Rule by its pack label or by name).
      </p>
      <div v-for="p in shownPipelines" :key="p.ruleSet" class="mt-4">
        <PipelineView :pipeline="p" />
      </div>
    </section>

    <TryDraft
      class="border-t border-ccf-200 pt-4 dark:border-ccf-800"
      :draft="{ path, yaml: text }"
    />
  </div>
</template>
