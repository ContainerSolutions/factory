<script setup lang="ts">
import { computed, ref } from 'vue';
import Select from '@/volt/Select.vue';

/**
 * Key/value rows: a picker for each key and each value (free text allowed), a remove per row
 * and an add. The values are text; the caller says what they mean (YAML, `=CEL`). An added row
 * stays here until it has a key: only then is it emitted (a map has no key-less entry).
 */
const props = defineProps<{
  rows: { key: string; value: string }[];
  /** What the rows are, for screen readers: "Inputs", "State". */
  label: string;
  keys?: readonly string[];
  values?: (key: string) => readonly string[];
  disabled?: boolean;
  testid: string;
}>();
const emit = defineEmits<{
  'update:rows': [rows: { key: string; value: string }[]];
}>();

const draft = ref<{ key: string; value: string } | null>(null);
const shown = computed(() =>
  draft.value ? [...props.rows, draft.value] : props.rows,
);

function set(i: number, part: 'key' | 'value', v: unknown): void {
  const text = String(v ?? '');
  if (draft.value && i === props.rows.length) {
    draft.value = { ...draft.value, [part]: text };
    if (draft.value.key) {
      emit('update:rows', [...props.rows, draft.value]);
      draft.value = null;
    }
    return;
  }
  const next = props.rows.map((r) => ({ ...r }));
  next[i]![part] = text;
  emit('update:rows', next);
}
function remove(i: number): void {
  if (i === props.rows.length) draft.value = null;
  else
    emit(
      'update:rows',
      props.rows.filter((_, j) => j !== i),
    );
}
</script>

<template>
  <div class="flex flex-col gap-1" :data-testid="testid">
    <div
      v-for="(r, i) in shown"
      :key="i"
      class="flex flex-wrap items-center gap-1"
      :data-testid="`${testid}-row`"
    >
      <Select
        :model-value="r.key"
        :options="[...(keys ?? [])]"
        editable
        :disabled="disabled"
        :aria-label="`${label} ${i + 1}: key`"
        class="w-40 font-mono text-xs"
        @update:model-value="set(i, 'key', $event)"
      />
      <span aria-hidden="true">:</span>
      <Select
        :model-value="r.value"
        :options="[...(values?.(r.key) ?? [])]"
        editable
        :disabled="disabled"
        :aria-label="`${label} ${i + 1}: value`"
        class="min-w-48 grow font-mono text-xs"
        @update:model-value="set(i, 'value', $event)"
      />
      <button
        type="button"
        class="text-xs underline"
        :disabled="disabled"
        :aria-label="`Remove ${label} ${i + 1}`"
        @click="remove(i)"
      >
        remove
      </button>
    </div>
    <button
      type="button"
      class="self-start text-xs underline"
      :disabled="disabled"
      :data-testid="`${testid}-add`"
      @click="draft = { key: '', value: '' }"
    >
      add {{ label.toLowerCase() }}
    </button>
  </div>
</template>
