<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import type { Schemas } from '@/api/client';
import { titleOf } from '@/components/workitem/board';
import { formatTime } from '@/components/shared/format';
import { useCatalogStore } from '@/stores/catalog';
import InputText from '@/volt/InputText.vue';
import Message from '@/volt/Message.vue';
import Select from '@/volt/Select.vue';
import Textarea from '@/volt/Textarea.vue';
import { eventLabel } from './catalog';

/**
 * An event to evaluate: one recorded on a work item, picked from the recent ones (which also
 * names that work item), or pasted as JSON; and the work item to evaluate it against. The dry
 * run panel and the editor's "Try it" share it.
 */
const props = defineProps<{
  /** Prefixes the ids, so two pickers can share a page. */
  idPrefix: string;
  /** The event textarea's rows. */
  rows?: number;
}>();
const source = defineModel<string>('source', { required: true });
const workItem = defineModel<string>('workItem', { required: true });

const store = useCatalogStore();

const workItems = ref<Schemas['WorkItem'][]>([]);
const workItemsError = ref<string | null>(null);
const picked = ref('');
const events = ref<Schemas['Event'][]>([]);
const eventsError = ref<string | null>(null);
const pickedEvent = ref('');

const workItemOptions = computed(() =>
  workItems.value.map((w) => ({
    label: titleOf(w),
    value: w.metadata.name,
  })),
);
const eventOptions = computed(() =>
  events.value.map((e) => ({
    label: eventLabel(e, formatTime(e.time)),
    value: e.id,
  })),
);

onMounted(async () => {
  const result = await store.recentWorkItems();
  if ('items' in result) workItems.value = result.items;
  else workItemsError.value = result.error;
});

async function pickWorkItem(value: unknown): Promise<void> {
  picked.value = typeof value === 'string' ? value : '';
  pickedEvent.value = '';
  events.value = [];
  eventsError.value = null;
  if (!picked.value) return;
  const result = await store.recordedEvents(picked.value);
  if ('events' in result) events.value = result.events;
  else eventsError.value = result.error;
}

function pickEvent(value: unknown): void {
  pickedEvent.value = typeof value === 'string' ? value : '';
  const event = events.value.find((e) => e.id === pickedEvent.value);
  if (!event) return;
  source.value = JSON.stringify(event, null, 2);
  workItem.value = picked.value;
}
</script>

<template>
  <div class="flex flex-col gap-3">
    <div class="flex flex-wrap items-end gap-4">
      <div class="flex flex-col gap-1">
        <span
          :id="`${props.idPrefix}-workitem-pick`"
          class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
          >Recorded on work item</span
        >
        <Select
          :model-value="picked"
          :options="workItemOptions"
          option-label="label"
          option-value="value"
          placeholder="Pick a work item"
          :aria-labelledby="`${props.idPrefix}-workitem-pick`"
          data-testid="pick-workitem"
          class="min-w-64"
          @update:model-value="pickWorkItem"
        />
      </div>
      <div class="flex flex-col gap-1">
        <span
          :id="`${props.idPrefix}-event-pick`"
          class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
          >Event</span
        >
        <Select
          :model-value="pickedEvent"
          :options="eventOptions"
          option-label="label"
          option-value="value"
          placeholder="Pick an event"
          :disabled="!events.length"
          :aria-labelledby="`${props.idPrefix}-event-pick`"
          data-testid="pick-event"
          class="min-w-80"
          @update:model-value="pickEvent"
        />
      </div>
    </div>
    <Message v-if="workItemsError" severity="warn" role="status">
      Couldn't list work items to pick an event from: {{ workItemsError }}
    </Message>
    <Message v-if="eventsError" severity="error" role="alert">
      Couldn't load the work item's events: {{ eventsError }}
    </Message>
    <label class="flex flex-col gap-1 text-sm">
      <span class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
        >Event JSON</span
      >
      <Textarea
        v-model="source"
        :rows="props.rows ?? 12"
        spellcheck="false"
        class="font-mono text-xs"
        data-testid="dry-run-event"
      />
    </label>
    <label class="flex flex-col gap-1 text-sm">
      <span class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
        >Against work item (optional; an empty one otherwise)</span
      >
      <InputText
        v-model="workItem"
        placeholder="wi_…"
        class="max-w-md font-mono text-xs"
        data-testid="dry-run-workitem"
      />
    </label>
  </div>
</template>
