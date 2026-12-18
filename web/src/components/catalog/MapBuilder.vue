<script setup lang="ts">
import { computed } from 'vue';
import BuilderFrame from './BuilderFrame.vue';
import KVRows from './KVRows.vue';
import { mapYaml, readMap } from './builders';

/**
 * A map field (a Rule's params, a RuleSet's defaults, …) as key/value rows, with "Edit as YAML".
 * A value is read as YAML (`3`, `true`, `[a, b]`); `=CEL`, `{{ param }}` and other text stay
 * strings, and a row left as it was keeps its value as the file wrote it.
 */
const props = defineProps<{
  yaml: string;
  inputId: string;
  disabled?: boolean;
  /** What a row is, for its labels: "Param", "Default". */
  label: string;
  keys?: readonly string[];
  values?: (key: string) => readonly string[];
  testid: string;
}>();
const emit = defineEmits<{ 'update:yaml': [text: string] }>();

const read = computed(() => readMap(props.yaml));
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
    <KVRows
      :rows="read.ok ? read.value : []"
      :label="label"
      :keys="keys"
      :values="values"
      :disabled="disabled"
      :testid="`${testid}-rows`"
      @update:rows="emit('update:yaml', mapYaml($event, yaml))"
    />
  </BuilderFrame>
</template>
