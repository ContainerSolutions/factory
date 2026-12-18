<script setup lang="ts">
import { computed } from 'vue';
import BuilderFrame from './BuilderFrame.vue';
import KVRows from './KVRows.vue';
import NameInput from './NameInput.vue';
import {
  editMap,
  readMaps,
  readYaml,
  renameKey,
  rowsMap,
  writeValue,
} from './builders';

/**
 * A RuleSet's `overrides` as one block per rule: the rule (picked from the rules it selects)
 * and its params as rows, keys offered from that rule's params.
 */
const props = defineProps<{
  yaml: string;
  inputId: string;
  disabled?: boolean;
  /** The rules the RuleSet selects. */
  rules: string[];
  /** A rule's params, by name. */
  paramsOf: (rule: string) => string[];
}>();
const emit = defineEmits<{ 'update:yaml': [text: string] }>();

const read = computed(() => readMaps(props.yaml));
const blocks = computed(() => (read.value.ok ? read.value.value : []));
const edit = (change: Parameters<typeof editMap>[1]) =>
  emit('update:yaml', editMap(props.yaml, change));

/** One rule's params, changed in place: its other params keep their comments. */
function setRows(rule: string, rows: { key: string; value: string }[]): void {
  const y = readYaml(props.yaml);
  const all = (y.ok ? y.value : {}) as Record<
    string,
    Record<string, unknown> | null
  >;
  emit(
    'update:yaml',
    writeValue(props.yaml, { ...all, [rule]: rowsMap(rows, all[rule] ?? {}) }),
  );
}
function addRule(): void {
  const rule = props.rules.find((r) => !blocks.value.some((b) => b.key === r));
  edit((m, doc) => m.set(rule ?? 'rule', doc.createNode({}, { flow: true })));
}
</script>

<template>
  <BuilderFrame
    :yaml="yaml"
    :reason="read.ok ? undefined : read.reason"
    :input-id="inputId"
    :disabled="disabled"
    testid="overrides"
    @update:yaml="emit('update:yaml', $event)"
  >
    <div class="flex flex-col gap-2 text-xs">
      <div
        v-for="(b, i) in blocks"
        :key="i"
        class="flex flex-col gap-1 rounded border border-ccf-200 p-2 dark:border-ccf-700"
        data-testid="overrides-rule"
      >
        <div class="flex items-center gap-1">
          <NameInput
            :model-value="b.key"
            :options="rules"
            :taken="blocks.map((x) => x.key)"
            :disabled="disabled"
            :label="`Override ${b.key}: rule`"
            @commit="(r) => edit((m) => renameKey(m, b.key, r))"
          />
          <button
            type="button"
            class="underline"
            :disabled="disabled"
            :aria-label="`Remove the overrides of ${b.key}`"
            @click="edit((m) => m.delete(b.key))"
          >
            remove
          </button>
        </div>
        <KVRows
          :rows="b.rows"
          label="Param"
          :keys="paramsOf(b.key)"
          :disabled="disabled"
          :testid="`overrides-${b.key}`"
          @update:rows="setRows(b.key, $event)"
        />
      </div>
      <button
        type="button"
        class="self-start underline"
        :disabled="disabled"
        data-testid="overrides-add"
        @click="addRule"
      >
        override a rule
      </button>
    </div>
  </BuilderFrame>
</template>
