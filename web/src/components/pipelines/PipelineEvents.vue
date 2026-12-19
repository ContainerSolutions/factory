<script setup lang="ts">
import { RouterLink } from 'vue-router';
import type { Schemas } from '@/api/client';
import { formatTime } from '@/components/shared/format';
import { ruleText } from './pipelines';

/**
 * A pipeline's latest events, latest first: when, what, on which work item (a link to its
 * Pipeline tab, on this pipeline), the rules that fired and the TaskSpecs dispatched.
 */
defineProps<{
  ruleSet: string;
  events: Schemas['PipelineEvent'][];
  more: number;
}>();
</script>

<template>
  <section aria-labelledby="pipeline-events-h" data-testid="pipeline-events">
    <h3 id="pipeline-events-h" class="mb-2 text-sm font-semibold">
      Latest events
    </h3>
    <p
      v-if="!events.length"
      class="text-sm text-ccf-600 dark:text-ccf-400"
      data-testid="pipeline-events-none"
    >
      No event touched this pipeline in the window.
    </p>
    <ol
      v-else
      class="flex flex-col divide-y divide-ccf-200 dark:divide-ccf-800"
    >
      <li
        v-for="e in events"
        :key="`${e.workItem}/${e.id}`"
        class="flex flex-wrap items-baseline gap-x-3 gap-y-0.5 py-1.5 text-sm"
        data-testid="pipeline-event"
      >
        <span class="text-xs text-ccf-600 tabular-nums dark:text-ccf-400">{{
          formatTime(e.time)
        }}</span>
        <code class="text-xs">{{ e.type }}</code>
        <span v-if="e.taskSpec" class="text-xs text-ccf-600 dark:text-ccf-400"
          >of {{ e.taskSpec }}</span
        >
        <RouterLink
          :to="{
            name: 'workitem',
            params: { id: e.workItem },
            query: { tab: 'pipeline', pipeline: ruleSet },
          }"
          class="font-mono text-xs underline [overflow-wrap:anywhere]"
          >{{ e.title }}</RouterLink
        >
        <span class="text-xs text-ccf-700 dark:text-ccf-300">
          <template v-if="e.fired.length"
            >fired
            {{ e.fired.map((r) => ruleText(r, ruleSet)).join(', ') }}</template
          >
          <template v-if="e.dispatched.length">
            → dispatched {{ e.dispatched.join(', ') }}</template
          >
        </span>
      </li>
    </ol>
    <p
      v-if="more"
      class="mt-1 text-xs text-ccf-600 dark:text-ccf-400"
      data-testid="pipeline-events-more"
    >
      {{ more }} older in the window not shown.
    </p>
  </section>
</template>
