<script setup lang="ts">
import { computed } from 'vue';
import Select from '@/volt/Select.vue';
import BuilderFrame from './BuilderFrame.vue';
import KVRows from './KVRows.vue';
import { editMap, readMaps, renameKey, rowsMap } from './builders';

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

function setRows(rule: string, rows: { key: string; value: string }[]): void {
  edit((m, doc) => {
    const was = (m.toJSON() as Record<string, Record<string, unknown> | null>)[
      rule
    ];
    m.set(rule, doc.createNode(rowsMap(rows, was ?? {}), { flow: true }));
  });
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
        v-for="b in blocks"
        :key="b.key"
        class="flex flex-col gap-1 rounded border border-ccf-200 p-2 dark:border-ccf-700"
        data-testid="overrides-rule"
      >
        <div class="flex items-center gap-1">
          <Select
            :model-value="b.key"
            :options="rules"
            editable
            :disabled="disabled"
            :aria-label="`Override ${b.key}: rule`"
            class="w-64 font-mono text-xs"
            @update:model-value="
              (r: unknown) =>
                r && r !== b.key && edit((m) => renameKey(m, b.key, String(r)))
            "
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
