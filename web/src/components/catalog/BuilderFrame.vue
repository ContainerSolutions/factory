<script setup lang="ts">
import { ref, watch } from 'vue';
import Textarea from '@/volt/Textarea.vue';

/**
 * The frame of a structured builder: its rows (the default slot), or the field's YAML in a box,
 * with a toggle between them. YAML the rows can't show (`reason`) stays in the box, with a note;
 * the box writes back on change, the rows as they are edited.
 */
const props = defineProps<{
  /** The field's YAML, as the file writes it. */
  yaml: string;
  /** Why the rows can't show this YAML; none when they can. */
  reason?: string;
  /** The field's input id (the label's for). */
  inputId: string;
  disabled?: boolean;
  testid: string;
}>();
const emit = defineEmits<{ 'update:yaml': [text: string] }>();

const asYaml = ref(!!props.reason);
// YAML the rows can't show opens the box; once it can, the rows come back only on the toggle.
watch(
  () => props.reason,
  (r) => {
    if (r) asYaml.value = true;
  },
);
</script>

<template>
  <div class="flex flex-col gap-1" :data-testid="testid">
    <div v-if="asYaml" class="flex flex-col gap-1">
      <Textarea
        :id="inputId"
        :model-value="yaml"
        rows="4"
        spellcheck="false"
        class="font-mono text-xs"
        :disabled="disabled"
        :data-testid="`${testid}-yaml`"
        @change="
          emit('update:yaml', ($event.target as HTMLTextAreaElement).value)
        "
      />
      <p
        v-if="reason"
        class="text-xs text-amber-800 dark:text-amber-200"
        :data-testid="`${testid}-note`"
      >
        Shown as YAML: {{ reason }}.
      </p>
    </div>
    <slot v-else />
    <button
      type="button"
      class="self-start text-xs text-ccf-600 underline dark:text-ccf-400"
      :disabled="disabled || (asYaml && !!reason)"
      :aria-pressed="asYaml"
      :data-testid="`${testid}-toggle`"
      @click="asYaml = !asYaml"
    >
      {{ asYaml ? 'Edit as rows' : 'Edit as YAML' }}
    </button>
  </div>
</template>
