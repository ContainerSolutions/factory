<script setup lang="ts">
import { computed } from 'vue';
import InputText from '@/volt/InputText.vue';
import Select from '@/volt/Select.vue';
import BuilderFrame from './BuilderFrame.vue';
import { editMap, listOf, readLists, renameKey } from './builders';

/**
 * A RuleSet's `stateValues` as rows: a state key (picked from its stateKeys) and its allowed
 * values as chips. Each change edits the field's YAML in place, so a block keeps its layout and
 * each key's line comment.
 */
const props = defineProps<{
  yaml: string;
  inputId: string;
  disabled?: boolean;
  /** The RuleSet's stateKeys. */
  keys: string[];
}>();
const emit = defineEmits<{ 'update:yaml': [text: string] }>();

const read = computed(() => readLists(props.yaml));
const rows = computed(() => (read.value.ok ? read.value.value : []));
const edit = (change: Parameters<typeof editMap>[1]) =>
  emit('update:yaml', editMap(props.yaml, change));

function addValue(key: string, el: HTMLInputElement): void {
  const v = el.value.trim();
  el.value = '';
  if (v) edit((m, doc) => listOf(m, key)?.add(doc.createNode(v)));
}
function addKey(): void {
  const key = props.keys.find((k) => !rows.value.some((r) => r.key === k));
  edit((m, doc) => m.set(key ?? 'key', doc.createNode([], { flow: true })));
}
</script>

<template>
  <BuilderFrame
    :yaml="yaml"
    :reason="read.ok ? undefined : read.reason"
    :input-id="inputId"
    :disabled="disabled"
    testid="state-values"
    @update:yaml="emit('update:yaml', $event)"
  >
    <fieldset class="flex flex-col gap-1 text-xs" :disabled="disabled">
      <legend class="sr-only">State values</legend>
      <div
        v-for="r in rows"
        :key="r.key"
        class="flex flex-wrap items-center gap-1"
        data-testid="state-values-row"
      >
        <Select
          :model-value="r.key"
          :options="keys"
          editable
          :aria-label="`State key ${r.key}`"
          class="w-36 font-mono text-xs"
          @update:model-value="
            (k: unknown) =>
              k && k !== r.key && edit((m) => renameKey(m, r.key, String(k)))
          "
        />
        <span aria-hidden="true">:</span>
        <span
          v-for="(v, j) in r.values"
          :key="v"
          class="flex items-center gap-1 rounded-full border border-ccf-300 px-2 font-mono dark:border-ccf-600"
          data-testid="state-value"
        >
          {{ v }}
          <button
            type="button"
            :aria-label="`Remove ${v} from ${r.key}`"
            @click="edit((m) => listOf(m, r.key)?.delete(j))"
          >
            ×
          </button>
        </span>
        <InputText
          placeholder="add a value"
          :aria-label="`${r.key}: add a value`"
          class="w-32 font-mono text-xs"
          @change="addValue(r.key, $event.target as HTMLInputElement)"
        />
        <button
          type="button"
          class="underline"
          :aria-label="`Remove ${r.key}`"
          @click="edit((m) => m.delete(r.key))"
        >
          remove
        </button>
      </div>
      <button
        type="button"
        class="self-start underline"
        data-testid="state-values-add"
        @click="addKey"
      >
        add a key
      </button>
    </fieldset>
  </BuilderFrame>
</template>
