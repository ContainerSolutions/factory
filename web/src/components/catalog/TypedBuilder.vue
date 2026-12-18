<script setup lang="ts">
import { computed } from 'vue';
import BuilderFrame from './BuilderFrame.vue';
import NameInput from './NameInput.vue';
import TypedFields from './TypedFields.vue';
import { editMap, readYaml, renameKey, rowsMap, writeValue } from './builders';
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

/** The field with the object at `at` (none: the field itself) replaced by `obj`. */
function withObject(at: string[], obj: Record<string, unknown>): unknown {
  return at.length ? { ...value.value, [at[0]!]: obj } : obj;
}
/** The field written in place (writeValue): what didn't change keeps its comments. */
function write(next: unknown): void {
  const empty = !Object.keys(next as object).length;
  emit('update:yaml', empty ? '' : writeValue(props.yaml, next));
}

/** Sets one key of the object at `at` (none: the field itself). */
function set(at: string[], key: string, v: unknown): void {
  const obj = { ...(at.length ? entry(at[0]!) : value.value) };
  if (v === undefined) delete obj[key];
  else obj[key] = v;
  write(withObject(at, obj));
}
/** The keys of the object at `at` the reference doesn't list, from rows; the others kept. */
function other(at: string[], rows: { key: string; value: string }[]): void {
  const was = at.length ? entry(at[0]!) : value.value;
  const known = props.fields.map((f) => f.name);
  const listed = Object.entries(was).filter(([k]) => known.includes(k));
  const unlisted = Object.fromEntries(
    Object.entries(was).filter(([k]) => !known.includes(k)),
  );
  write(
    withObject(at, {
      ...Object.fromEntries(listed),
      ...rowsMap(rows, unlisted),
    }),
  );
}
/** A name no entry has: `input2`, else `input3`, … */
function unusedName(): string {
  const base = props.label.toLowerCase();
  let n = Object.keys(value.value).length + 1;
  while (`${base}${n}` in value.value) n++;
  return `${base}${n}`;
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
        v-for="(k, i) in Object.keys(value)"
        :key="i"
        class="flex flex-col gap-1 rounded border border-ccf-200 p-2 dark:border-ccf-700"
        :data-testid="`${testid}-entry`"
      >
        <div class="flex items-center gap-1 text-xs">
          <NameInput
            :model-value="k"
            :options="[]"
            :taken="Object.keys(value)"
            :label="`${label} ${k}: name`"
            :disabled="disabled"
            @commit="(to) => edit((m) => renameKey(m, k, to))"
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
              unusedName(),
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
