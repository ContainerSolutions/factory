<script setup lang="ts">
import { ref, useId, watch } from 'vue';
import InputText from '@/volt/InputText.vue';

/**
 * A map key's name, renamed when the edit is done (Enter or leaving the box), not on every
 * keystroke: suggestions from `options`, and a name another key has is refused, marked.
 */
const props = defineProps<{
  modelValue: string;
  options: readonly string[];
  /** The names the map's other keys have. */
  taken: readonly string[];
  /** The box's accessible name. */
  label: string;
  disabled?: boolean;
}>();
const emit = defineEmits<{ commit: [name: string] }>();

const list = useId();
const text = ref(props.modelValue);
const refused = ref(false);
watch(
  () => props.modelValue,
  (v) => (text.value = v),
);

function done(): void {
  const t = text.value.trim();
  refused.value = !!t && t !== props.modelValue && props.taken.includes(t);
  if (!t || refused.value) return;
  if (t !== props.modelValue) emit('commit', t);
}
</script>

<template>
  <span class="flex items-center gap-1">
    <InputText
      v-model="text"
      :list="list"
      :aria-label="label"
      :disabled="disabled"
      class="w-48 font-mono text-xs"
      @change="done"
      @keydown.enter.prevent="done"
    />
    <datalist :id="list">
      <option v-for="o in options" :key="o" :value="o" />
    </datalist>
    <span
      v-if="refused"
      class="text-xs text-amber-800 dark:text-amber-200"
      data-testid="name-taken"
    >
      already a key: not renamed
    </span>
  </span>
</template>
