<script setup lang="ts">
import { computed, ref } from 'vue';
import SecondaryButton from '@/volt/SecondaryButton.vue';
import Select from '@/volt/Select.vue';
import BuilderFrame from './BuilderFrame.vue';
import {
  matches,
  OPERATORS,
  readSelector,
  selectorYaml,
  takesValues,
  type Selector,
} from './builders';

/**
 * A RuleSet's `spec.rules.selector` as rows: matchLabels (key = value) and matchExpressions
 * (key, operator, values; no values for Exists and DoesNotExist). Keys and values are picked
 * from the catalog's Rules' labels, free text allowed. Under the rows, the rules the selector
 * picks, minus `exclude`, from the same labels: what the selector means.
 */
const props = defineProps<{
  yaml: string;
  inputId: string;
  disabled?: boolean;
  /** Each label key of the catalog's Rules, with its values. */
  labels: Record<string, string[]>;
  /** The catalog's Rules: name and labels. */
  rules: readonly { name: string; labels?: Record<string, string> }[];
  /** The RuleSet's excluded rules. */
  exclude: string[];
}>();
const emit = defineEmits<{ 'update:yaml': [text: string] }>();

const read = computed(() => readSelector(props.yaml));
const rows = computed<Selector>(() =>
  read.value.ok ? read.value.value : { labels: [], expressions: [] },
);
const keys = computed(() => Object.keys(props.labels));
const valuesOf = (k: string) => props.labels[k] ?? [];

function write(next: Selector): void {
  emit('update:yaml', selectorYaml(next, props.yaml));
}
function edit(f: (s: Selector) => void): void {
  const next = structuredClone(rows.value);
  f(next);
  write(next);
}

// A new label waits here until it has a key no other label has (a map can't hold two).
const draft = ref<{ key: string; value: string } | null>(null);
const labelRows = computed(() => [
  ...rows.value.labels,
  ...(draft.value ? [draft.value] : []),
]);
/** The row whose key another label already has: it isn't written. */
const dup = ref<number | null>(null);
const isDraft = (i: number) => i === rows.value.labels.length;

function setLabelKey(i: number, v: unknown): void {
  const k = String(v ?? '');
  if (k && rows.value.labels.some((l, j) => j !== i && l.key === k)) {
    dup.value = i;
    if (isDraft(i)) draft.value = { ...draft.value!, key: k };
    return;
  }
  dup.value = null;
  if (!isDraft(i)) return edit((s) => (s.labels[i]!.key = k));
  draft.value = { ...draft.value!, key: k };
  if (k) {
    const row = draft.value;
    draft.value = null;
    edit((s) => s.labels.push(row));
  }
}
function setLabelValue(i: number, v: unknown): void {
  if (isDraft(i)) draft.value = { ...draft.value!, value: String(v ?? '') };
  else edit((s) => (s.labels[i]!.value = String(v ?? '')));
}
function removeLabel(i: number): void {
  if (dup.value === i) dup.value = null;
  if (isDraft(i)) draft.value = null;
  else edit((s) => s.labels.splice(i, 1));
}
/** A new label: the first key the catalog's rules have that isn't a label yet, else blank. */
function addLabel(): void {
  const k = keys.value.find((x) => !rows.value.labels.some((l) => l.key === x));
  if (k) edit((s) => s.labels.push({ key: k, value: '' }));
  else draft.value = { key: '', value: '' };
}

/** The rules the selector picks, minus exclude; none while it has no rows. */
const selected = computed(() => {
  const s = rows.value;
  if (!read.value.ok || (!s.labels.length && !s.expressions.length))
    return null;
  const picked = props.rules.filter((r) => matches(s, r.labels));
  return {
    names: picked
      .filter((r) => !props.exclude.includes(r.name))
      .map((r) => r.name),
    excluded: picked.filter((r) => props.exclude.includes(r.name)).length,
  };
});
</script>

<template>
  <div class="flex flex-col gap-1">
    <BuilderFrame
      :yaml="yaml"
      :reason="read.ok ? undefined : read.reason"
      :input-id="inputId"
      :disabled="disabled"
      testid="selector"
      @update:yaml="emit('update:yaml', $event)"
    >
      <fieldset class="flex flex-col gap-2" :disabled="disabled">
        <legend class="sr-only">Rule selector</legend>
        <p class="text-xs text-ccf-600 dark:text-ccf-400">
          matchLabels: the label equals the value
        </p>
        <div
          v-for="(l, i) in labelRows"
          :key="`l${i}`"
          class="flex flex-wrap items-center gap-1"
          data-testid="selector-label"
        >
          <Select
            :model-value="l.key"
            :options="keys"
            editable
            :aria-label="`Label ${i + 1} key`"
            class="w-36 font-mono text-xs"
            @update:model-value="setLabelKey(i, $event)"
          />
          <span>=</span>
          <Select
            :model-value="l.value"
            :options="valuesOf(l.key)"
            editable
            :aria-label="`Label ${i + 1} value`"
            class="w-44 font-mono text-xs"
            @update:model-value="setLabelValue(i, $event)"
          />
          <button
            type="button"
            class="text-xs underline"
            :aria-label="`Remove label ${i + 1}`"
            @click="removeLabel(i)"
          >
            remove
          </button>
          <span
            v-if="dup === i"
            class="text-xs text-amber-800 dark:text-amber-200"
            data-testid="selector-label-dup"
          >
            already a label: not written
          </span>
        </div>
        <p class="text-xs text-ccf-600 dark:text-ccf-400">
          matchExpressions: In, NotIn (a list of values), Exists, DoesNotExist
        </p>
        <div
          v-for="(e, i) in rows.expressions"
          :key="`e${i}`"
          class="flex flex-wrap items-center gap-1"
          data-testid="selector-expression"
        >
          <Select
            :model-value="e.key"
            :options="keys"
            editable
            :aria-label="`Expression ${i + 1} key`"
            class="w-36 font-mono text-xs"
            @update:model-value="
              edit((s) => (s.expressions[i]!.key = String($event ?? '')))
            "
          />
          <Select
            :model-value="e.operator"
            :options="[...OPERATORS]"
            :aria-label="`Expression ${i + 1} operator`"
            class="w-36 text-xs"
            @update:model-value="
              edit(
                (s) =>
                  (s.expressions[i]!.operator =
                    $event as Selector['expressions'][number]['operator']),
              )
            "
          />
          <template v-if="takesValues(e.operator)">
            <span
              v-for="(v, j) in e.values"
              :key="v"
              class="flex items-center gap-1 rounded-full border border-ccf-300 px-2 font-mono text-xs dark:border-ccf-600"
              data-testid="selector-value"
            >
              {{ v }}
              <button
                type="button"
                :aria-label="`Remove ${v}`"
                @click="edit((s) => s.expressions[i]!.values.splice(j, 1))"
              >
                ×
              </button>
            </span>
            <Select
              :model-value="null"
              :options="valuesOf(e.key).filter((v) => !e.values.includes(v))"
              editable
              placeholder="add a value…"
              :aria-label="`Expression ${i + 1}: add a value`"
              class="w-40 font-mono text-xs"
              @update:model-value="
                (v: unknown) =>
                  v && edit((s) => s.expressions[i]!.values.push(String(v)))
              "
            />
          </template>
          <button
            type="button"
            class="text-xs underline"
            :aria-label="`Remove expression ${i + 1}`"
            @click="edit((s) => s.expressions.splice(i, 1))"
          >
            remove
          </button>
        </div>
        <div class="flex gap-2">
          <SecondaryButton
            label="Add a label"
            size="small"
            data-testid="selector-add-label"
            @click="addLabel"
          />
          <SecondaryButton
            label="Add an expression"
            size="small"
            data-testid="selector-add-expression"
            @click="
              edit((s) =>
                s.expressions.push({
                  key: keys[0] ?? '',
                  operator: 'In',
                  values: [],
                }),
              )
            "
          />
        </div>
      </fieldset>
    </BuilderFrame>
    <p
      v-if="selected"
      class="text-xs text-ccf-700 dark:text-ccf-300"
      role="status"
      data-testid="selector-selects"
    >
      Selects {{ selected.names.length }}
      {{ selected.names.length === 1 ? 'rule' : 'rules'
      }}{{ selected.names.length ? ':' : '' }}
      <span class="font-mono">{{ selected.names.join(', ') }}</span>
      <span v-if="selected.excluded">
        ({{ selected.excluded }} more excluded)</span
      >
    </p>
  </div>
</template>
