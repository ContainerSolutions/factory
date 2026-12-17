<script setup lang="ts">
import { ref } from 'vue';
import type { Schemas } from '@/api/client';
import { useCatalogStore } from '@/stores/catalog';
import Button from '@/volt/Button.vue';
import Message from '@/volt/Message.vue';
import EvaluationView from './EvaluationView.vue';
import EventPicker from './EventPicker.vue';
import { parseEvent } from './catalog';

/**
 * Evaluates an event against the loaded catalog (`POST /catalog/dry-run`): a pasted event, or one
 * recorded on a work item, optionally against that work item's state. Nothing is stored and no
 * action is applied, so readers may use it too.
 */
const props = defineProps<{ catalogSha?: string }>();

const store = useCatalogStore();

const source = ref('');
const workItem = ref('');
const running = ref(false);
const parseError = ref<string | null>(null);
const failure = ref<{
  message: string;
  fields: Schemas['FieldError'][];
} | null>(null);
const evaluation = ref<Schemas['Evaluation'] | null>(null);

async function run(): Promise<void> {
  failure.value = null;
  const event = parseEvent(source.value);
  if (typeof event === 'string') {
    parseError.value = event;
    return;
  }
  parseError.value = null;
  running.value = true;
  try {
    const request: Schemas['DryRunRequest'] = { event };
    const item = workItem.value.trim();
    if (item) request.workItem = item;
    const outcome = await store.dryRun(request);
    if (outcome.ok) {
      evaluation.value = outcome.evaluation;
    } else {
      evaluation.value = null;
      failure.value = { message: outcome.message, fields: outcome.fields };
    }
  } finally {
    running.value = false;
  }
}
</script>

<template>
  <section aria-labelledby="dry-run-heading" data-testid="dry-run">
    <h2 id="dry-run-heading" class="mb-1 text-lg font-semibold">Dry run</h2>
    <p class="mb-4 text-sm text-ccf-600 dark:text-ccf-400">
      What the rules would do with an event, against the loaded catalog. Nothing
      is stored and no action is applied.
    </p>

    <form class="flex flex-col gap-3" @submit.prevent="run">
      <EventPicker
        v-model:source="source"
        v-model:work-item="workItem"
        id-prefix="dry-run"
      />
      <div>
        <Button
          type="submit"
          label="Evaluate"
          :loading="running"
          data-testid="dry-run-submit"
        />
      </div>
    </form>

    <Message
      v-if="parseError"
      severity="error"
      class="mt-4"
      role="alert"
      data-testid="dry-run-error"
    >
      {{ parseError }}
    </Message>
    <Message
      v-if="failure"
      severity="error"
      class="mt-4"
      role="alert"
      data-testid="dry-run-error"
    >
      Couldn't evaluate the event: {{ failure.message }}
      <ul v-if="failure.fields.length" class="mt-1 list-disc ps-5">
        <li v-for="f in failure.fields" :key="f.field">
          <code class="text-xs">{{ f.field }}</code
          >: {{ f.message }}
        </li>
      </ul>
    </Message>

    <EvaluationView
      v-if="evaluation"
      class="mt-6"
      :evaluation="evaluation"
      :catalog-sha="props.catalogSha"
    />
  </section>
</template>
