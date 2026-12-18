<script setup lang="ts">
import { computed } from 'vue';
import InputText from '@/volt/InputText.vue';
import Select from '@/volt/Select.vue';
import KVRows from './KVRows.vue';
import { rowText, rowValue } from './builders';
import type { RefField } from './reference';

/**
 * One object's fields as typed inputs, from the catalog reference: a number box for an integer
 * or number, a checkbox for a boolean, a picker for an enum, text for a string, and YAML text
 * for anything else. Keys the reference doesn't list are key/value rows under them.
 */
const props = defineProps<{
  value: Record<string, unknown>;
  /** The reference's fields of this object, one level down. */
  fields: { name: string; field: RefField }[];
  disabled?: boolean;
  /** What the object is, for labels: "Limits", "Input mode". */
  label: string;
  testid: string;
}>();
const emit = defineEmits<{
  /** A field set (undefined: removed). */
  set: [key: string, value: unknown];
  /** The keys the reference doesn't list, as rows. */
  other: [rows: { key: string; value: string }[]];
}>();

const known = computed(() => props.fields.map((f) => f.name));
const others = computed(() =>
  Object.entries(props.value)
    .filter(([k]) => !known.value.includes(k))
    .map(([key, v]) => ({ key, value: rowText(v) })),
);
const kind = (f: RefField) =>
  f.enum?.length
    ? 'enum'
    : f.type === 'integer' || f.type === 'number'
      ? 'number'
      : f.type === 'boolean' || f.type === 'string'
        ? f.type
        : 'yaml';

/** A typed input's text as the field's value: '' removes it. */
function set(f: { name: string; field: RefField }, text: string): void {
  const t = text.trim();
  if (!t) return emit('set', f.name, undefined);
  const k = kind(f.field);
  if (k === 'number' && Number.isFinite(Number(t)))
    return emit('set', f.name, Number(t));
  emit('set', f.name, k === 'yaml' ? rowValue(t) : t);
}
</script>

<template>
  <div class="flex flex-col gap-1 text-xs" :data-testid="testid">
    <label
      v-for="f in fields"
      :key="f.name"
      class="flex items-center gap-1"
      :title="f.field.description"
    >
      <span class="w-28 font-mono text-ccf-600 dark:text-ccf-400">{{
        f.name
      }}</span>
      <input
        v-if="kind(f.field) === 'boolean'"
        type="checkbox"
        :checked="value[f.name] === true"
        :disabled="disabled"
        :data-testid="`${testid}-${f.name}`"
        @change="
          emit(
            'set',
            f.name,
            ($event.target as HTMLInputElement).checked || undefined,
          )
        "
      />
      <Select
        v-else-if="kind(f.field) === 'enum'"
        :model-value="value[f.name] ?? null"
        :options="['', ...(f.field.enum ?? [])]"
        :disabled="disabled"
        :aria-label="`${label}: ${f.name}`"
        class="w-48 font-mono text-xs"
        @update:model-value="set(f, String($event ?? ''))"
      />
      <InputText
        v-else
        :model-value="value[f.name] === undefined ? '' : rowText(value[f.name])"
        :type="kind(f.field) === 'number' ? 'number' : 'text'"
        :placeholder="kind(f.field) === 'yaml' ? f.field.type + ' (YAML)' : ''"
        :disabled="disabled"
        :aria-label="`${label}: ${f.name}`"
        class="grow font-mono text-xs"
        :data-testid="`${testid}-${f.name}`"
        @change="set(f, ($event.target as HTMLInputElement).value)"
      />
    </label>
    <KVRows
      :rows="others"
      label="Other field"
      :disabled="disabled"
      :testid="`${testid}-other`"
      @update:rows="emit('other', $event)"
    />
  </div>
</template>
