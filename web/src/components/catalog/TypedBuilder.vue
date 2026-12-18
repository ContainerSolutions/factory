<script setup lang="ts">
import { computed } from 'vue';
import InputText from '@/volt/InputText.vue';
import BuilderFrame from './BuilderFrame.vue';
import TypedFields from './TypedFields.vue';
import { editMap, readYaml, renameKey, rowsMap } from './builders';
import type { RefField } from './reference';

/**
 * A TaskSpec map field as typed inputs from the catalog reference: the field's own keys
 * (`limits`, `harness`), or with `each`, one block per entry (`inputs`: name → type, enum,
 * default, required). Every change edits the field's YAML in place, its comments kept.
 */
const props = defineProps<{
  yaml: string;
  inputId: string;
  disabled?: boolean;
  /** The reference's fields of the object (or of each entry), one level down. */
  fields: { name: string; field: RefField }[];
  /** The field is a map of objects: one block per entry. */
  each?: boolean;
  label: string;
  testid: string;
}>();
const emit = defineEmits<{ 'update:yaml': [text: string] }>();

const isObj = (v: unknown): v is Record<string, unknown> =>
  v !== null && typeof v === 'object' && !Array.isArray(v);

const read = computed<
  { ok: true; value: Record<string, unknown> } | { ok: false; reason: string }
>(() => {
  const y = readYaml(props.yaml);
  if (!y.ok) return y;
  const v = y.value ?? {};
  if (!isObj(v)) return { ok: false, reason: 'not a map' };
  if (props.each) {
    const bad = Object.keys(v).find((k) => v[k] !== null && !isObj(v[k]));
    if (bad) return { ok: false, reason: `${bad} is not a map` };
  }
  return { ok: true, value: v };
});
const value = computed(() => (read.value.ok ? read.value.value : {}));
const entry = (k: string) => (value.value[k] ?? {}) as Record<string, unknown>;
const edit = (change: Parameters<typeof editMap>[1]) =>
  emit('update:yaml', editMap(props.yaml, change));

/** Sets one key of the object at `at` (none: the field itself). */
function set(at: string[], key: string, v: unknown): void {
  edit((m, doc) => {
    if (at.length && !m.hasIn(at))
      m.setIn(at, doc.createNode({}, { flow: true }));
    if (v === undefined) m.deleteIn([...at, key]);
    else m.setIn([...at, key], doc.createNode(v, { flow: true }));
  });
}
/** Replaces the keys of the object at `at` the reference doesn't list. */
function other(at: string[], rows: { key: string; value: string }[]): void {
  const was = at.length ? entry(at[0]!) : value.value;
  const known = props.fields.map((f) => f.name);
  edit((m, doc) => {
    for (const k of Object.keys(was))
      if (!known.includes(k)) m.deleteIn([...at, k]);
    for (const [k, v] of Object.entries(rowsMap(rows, was)))
      m.setIn([...at, k], doc.createNode(v, { flow: true }));
  });
}
function rename(from: string, el: HTMLInputElement): void {
  const to = el.value.trim();
  if (to && to !== from) edit((m) => renameKey(m, from, to));
  else el.value = from;
}
</script>

<template>
  <BuilderFrame
    :yaml="yaml"
    :reason="read.ok ? undefined : read.reason"
    :input-id="inputId"
    :disabled="disabled"
    :testid="testid"
    @update:yaml="emit('update:yaml', $event)"
  >
    <div v-if="each" class="flex flex-col gap-2">
      <div
        v-for="k in Object.keys(value)"
        :key="k"
        class="flex flex-col gap-1 rounded border border-ccf-200 p-2 dark:border-ccf-700"
        :data-testid="`${testid}-entry`"
      >
        <div class="flex items-center gap-1 text-xs">
          <InputText
            :model-value="k"
            :aria-label="`${label} ${k}: name`"
            :disabled="disabled"
            class="w-48 font-mono text-xs font-semibold"
            @change="rename(k, $event.target as HTMLInputElement)"
          />
          <button
            type="button"
            class="underline"
            :disabled="disabled"
            :aria-label="`Remove ${label.toLowerCase()} ${k}`"
            @click="edit((m) => m.delete(k))"
          >
            remove
          </button>
        </div>
        <TypedFields
          :value="entry(k)"
          :fields="fields"
          :disabled="disabled"
          :label="`${label} ${k}`"
          :testid="`${testid}-${k}`"
          @set="(f, v) => set([k], f, v)"
          @other="other([k], $event)"
        />
      </div>
      <button
        type="button"
        class="self-start text-xs underline"
        :disabled="disabled"
        :data-testid="`${testid}-add`"
        @click="
          edit((m, doc) =>
            m.set(
              `${label.toLowerCase()}${Object.keys(value).length + 1}`,
              doc.createNode({ type: 'string' }, { flow: true }),
            ),
          )
        "
      >
        add {{ label.toLowerCase() }}
      </button>
    </div>
    <TypedFields
      v-else
      :value="value"
      :fields="fields"
      :disabled="disabled"
      :label="label"
      :testid="`${testid}-fields`"
      @set="(f, v) => set([], f, v)"
      @other="other([], $event)"
    />
  </BuilderFrame>
</template>
