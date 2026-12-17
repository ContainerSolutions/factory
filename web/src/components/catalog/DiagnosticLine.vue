<script setup lang="ts">
import { computed, ref } from 'vue';
import type { Schemas } from '@/api/client';
import { useCatalogStore } from '@/stores/catalog';
import { findCode } from './reference';

/**
 * One validation diagnostic: its code, which opens what the code means and how to fix it
 * (the catalog reference), its line and its message.
 */
const props = defineProps<{
  diagnostic: Schemas['CatalogDiagnostic'];
  /** Names the diagnostic's file first (one in another file than the edited one). */
  withFile?: boolean;
}>();

const store = useCatalogStore();
const open = ref(false);
const doc = computed(() => findCode(store.reference, props.diagnostic.code));
</script>

<template>
  <span data-testid="diagnostic">
    <template v-if="withFile">{{ diagnostic.file }}: </template>
    <button
      v-if="doc"
      type="button"
      class="font-mono underline decoration-dotted underline-offset-2"
      :title="doc.summary"
      :aria-expanded="open"
      data-testid="diagnostic-code"
      @click="open = !open"
    >
      {{ diagnostic.code }}</button
    ><span v-else class="font-mono">{{ diagnostic.code }}</span
    >{{ diagnostic.line ? ` (line ${diagnostic.line})` : '' }}:
    {{ diagnostic.message }}
    <span
      v-if="open && doc"
      class="mt-1 block rounded border border-ccf-200 p-2 text-ccf-800 dark:border-ccf-700 dark:text-ccf-100"
      data-testid="diagnostic-doc"
    >
      {{ doc.summary }} <strong>Fix:</strong> {{ doc.fix }}
    </span>
  </span>
</template>
