<script setup lang="ts">
import { computed, ref } from 'vue';
import type { Schemas } from '@/api/client';
import { useCatalogStore } from '@/stores/catalog';
import Button from '@/volt/Button.vue';
import Message from '@/volt/Message.vue';
import SecondaryButton from '@/volt/SecondaryButton.vue';
import EvaluationView from './EvaluationView.vue';
import EventPicker from './EventPicker.vue';
import { parseEvent } from './catalog';
import {
  changedIndexes,
  decisionDiff,
  FIXTURES_BASE,
  FIXTURES_COMMAND,
  type Change,
} from './tryit';

/**
 * "Try it": evaluates an event with the loaded catalog and with the draft overlaid
 * (`POST /catalog/dry-run`, with and without `drafts`), side by side, with what the draft
 * changes listed and highlighted. The catalog's fixtures replay offline: the command to run
 * is shown here. Nothing is stored or applied.
 */
const props = defineProps<{ draft: Schemas['CatalogDraft'] }>();

const store = useCatalogStore();
const source = ref('');
const workItem = ref('');
const running = ref(false);
const error = ref<{ message: string; fields: Schemas['FieldError'][] } | null>(
  null,
);
const result = ref<{
  before: Schemas['Evaluation'];
  after: Schemas['Evaluation'];
} | null>(null);
const copied = ref('');

const changes = computed(() =>
  result.value ? decisionDiff(result.value.before, result.value.after) : [],
);
const highlight = computed(() =>
  result.value
    ? {
        before: changedIndexes(result.value.after, result.value.before),
        after: changedIndexes(result.value.before, result.value.after),
      }
    : { before: [], after: [] },
);

async function run(): Promise<void> {
  error.value = null;
  result.value = null;
  const event = parseEvent(source.value);
  if (typeof event === 'string') {
    error.value = { message: event, fields: [] };
    return;
  }
  const request: Schemas['DryRunRequest'] = { event };
  if (workItem.value.trim()) request.workItem = workItem.value.trim();
  running.value = true;
  try {
    const [before, after] = await Promise.all([
      store.dryRun(request),
      store.dryRun({ ...request, drafts: [props.draft] }),
    ]);
    if (!before.ok) error.value = before;
    else if (!after.ok) error.value = after;
    else result.value = { before: before.evaluation, after: after.evaluation };
  } finally {
    running.value = false;
  }
}

async function copyCommand(): Promise<void> {
  try {
    await navigator.clipboard.writeText(FIXTURES_COMMAND);
    copied.value = 'Copied.';
  } catch {
    copied.value = "Couldn't copy: select the command and copy it yourself.";
  }
}

function changeLine(c: Change): string {
  const arrow = c.before && c.after ? ' → ' : '';
  return `${c.what}: ${c.before ?? ''}${arrow}${c.after ?? ''}`;
}

const tone: Record<string, string> = {
  added: 'text-green-800 dark:text-green-300',
  removed: 'text-red-800 dark:text-red-300',
  changed: 'text-amber-800 dark:text-amber-300',
  reordered: 'text-amber-800 dark:text-amber-300',
};
</script>

<template>
  <section
    aria-labelledby="try-heading"
    class="flex flex-col gap-3"
    data-testid="try-draft"
  >
    <h3 id="try-heading" class="text-sm font-semibold">Try it</h3>
    <p class="text-xs text-ccf-600 dark:text-ccf-400">
      Evaluate an event with the loaded catalog and with this draft, side by
      side. Nothing is stored or applied.
    </p>
    <form class="flex flex-col gap-3" @submit.prevent="run">
      <EventPicker
        v-model:source="source"
        v-model:work-item="workItem"
        id-prefix="try"
        :rows="6"
      />
      <div>
        <Button
          type="submit"
          label="Try with this draft"
          :loading="running"
          data-testid="try-run"
        />
      </div>
    </form>
    <Message v-if="error" severity="error" role="alert" data-testid="try-error">
      Couldn't try the draft: {{ error.message }}
      <ul v-if="error.fields.length" class="mt-1 list-disc ps-5">
        <li v-for="(f, i) in error.fields" :key="i">{{ f.message }}</li>
      </ul>
    </Message>

    <template v-if="result">
      <p
        v-if="!changes.length"
        class="text-sm"
        role="status"
        data-testid="try-same"
      >
        The draft changes nothing for this event.
      </p>
      <ul v-else class="flex flex-col gap-1 text-sm" data-testid="try-changes">
        <li v-for="(c, i) in changes" :key="i" :class="tone[c.kind]">
          <span class="font-medium">{{ c.kind }}</span
          >{{ ` ${changeLine(c)}` }}
        </li>
      </ul>
      <div class="grid gap-4 lg:grid-cols-2">
        <div>
          <h4 class="mb-2 text-xs font-semibold">Loaded catalog</h4>
          <EvaluationView
            :evaluation="result.before"
            :highlight="highlight.before"
          />
        </div>
        <div>
          <h4 class="mb-2 text-xs font-semibold">With this draft</h4>
          <EvaluationView
            :evaluation="result.after"
            :highlight="highlight.after"
          />
        </div>
      </div>
    </template>

    <div class="flex flex-col gap-1 text-xs" data-testid="try-fixtures">
      <span class="font-medium text-ccf-600 dark:text-ccf-400"
        >Run the catalog's fixtures</span
      >
      <span
        >In a clone of the catalog with this draft pasted in, replay every case
        under <code>testdata/</code> with and without it; it lists the cases
        whose decisions change. <code>../main/catalog</code> is a checkout of
        main next to yours: <code>{{ FIXTURES_BASE }}</code
        >.</span
      >
      <div class="flex flex-wrap items-center gap-2">
        <code
          class="rounded bg-ccf-100 px-2 py-1 dark:bg-ccf-800"
          data-testid="try-command"
          >{{ FIXTURES_COMMAND }}</code
        >
        <SecondaryButton
          size="small"
          label="Copy"
          data-testid="try-copy"
          @click="copyCommand"
        />
        <span v-if="copied" role="status">{{ copied }}</span>
      </div>
    </div>
  </section>
</template>
