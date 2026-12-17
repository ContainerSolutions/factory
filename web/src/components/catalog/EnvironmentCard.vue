<script setup lang="ts">
import { computed } from 'vue';
import type { Schemas } from '@/api/client';
import CodeBlock from '@/components/shared/CodeBlock.vue';
import { yamlTokens } from '@/components/shared/highlight';

/**
 * One shared workspace Environment, read-only: what a TaskSpec naming it with
 * workspace.environmentRef brings up before the harness runs.
 */
const props = defineProps<{ environment: Schemas['Environment'] }>();

const name = computed(() => props.environment.metadata.name);
const headingId = computed(() => `environment-${name.value}`);
</script>

<template>
  <section
    :aria-labelledby="headingId"
    class="rounded-lg border border-ccf-200 p-4 dark:border-ccf-800"
    data-testid="environment"
  >
    <h3 :id="headingId" class="mb-2 font-mono font-semibold">{{ name }}</h3>
    <p class="mb-2 text-xs text-ccf-600 dark:text-ccf-400">
      TaskSpecs use it with <code>workspace.environmentRef: {{ name }}</code
      >; their Workspace shows it in place.
    </p>
    <CodeBlock
      :tokens="yamlTokens(environment.spec)"
      :label="`Spec of Environment ${name}`"
    />
  </section>
</template>
