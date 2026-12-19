<script setup lang="ts">
import { computed, onMounted, ref, useId, watch } from 'vue';
import {
  RouterLink,
  useRoute,
  useRouter,
  type LocationQueryRaw,
} from 'vue-router';
import type { Schemas } from '@/api/client';
import PipelineGraph from '@/components/catalog/PipelineGraph.vue';
import { heatOpacity } from '@/components/catalog/pipeline';
import { formatTime } from '@/components/shared/format';
import { useCatalogStore } from '@/stores/catalog';
import Message from '@/volt/Message.vue';
import {
  actedOn,
  defaultPipeline,
  missingRules,
  overlayOf,
  stepsOf,
} from './pipelineOverlay';

/**
 * A work item on its pipelines, one at a time: the pipelines that acted on it (latest first,
 * shaded by recency), the picked one's drawing with the item's history on it, a slider to see
 * it as it was right after any of its events, and the rules that fired but the catalog no
 * longer has. The pick is the URL's `pipeline`, else the latest with a task in flight, else the
 * latest; the slider is at "now" unless moved, and stays there as the item changes.
 */
const props = defineProps<{ detail: Schemas['WorkItemDetail'] }>();

const catalog = useCatalogStore();
const route = useRoute();
const router = useRouter();
onMounted(() => {
  if (!catalog.pipelinesLoaded) void catalog.loadPipelines();
});

const acted = computed(() => actedOn(props.detail, catalog.pipelines));
const shown = computed(() => {
  const wanted = route.query.pipeline;
  return (
    catalog.pipelines.find((p) => p.ruleSet === wanted) ??
    catalog.pipelines.find((p) => p.ruleSet === defaultPipeline(acted.value))
  );
});
/**
 * A TaskSpec box: its latest run's page; before that task runs (pending or queued), the LLM
 * tasks tab with that task outlined. Read at click time, so after a redispatch it is the new run.
 */
function openLatest(task: string, run: string | undefined): void {
  if (run) void router.push({ name: 'run', params: { id: run } });
  else void router.push({ query: { ...route.query, tab: 'tasks', task } });
}
function pick(ruleSet: string): void {
  // A task outlined on the LLM tasks tab (?task=) isn't carried along.
  const query: LocationQueryRaw = {
    ...route.query,
    tab: 'pipeline',
    pipeline: ruleSet,
  };
  delete query.task;
  router.replace({ query });
}

// The slider: the item's events, then now. A step is kept by its event id, so new events
// don't move it; `undefined` is now.
const timeline = computed(() => stepsOf(props.detail));
const steps = computed(() => timeline.value.steps);
const atId = ref<string | undefined>();
watch(
  () => props.detail.workItem.metadata.name,
  () => (atId.value = undefined),
);
const index = computed({
  get: () => {
    const i = steps.value.findIndex((s) => s.id === atId.value);
    return i < 0 ? steps.value.length : i;
  },
  set: (i: number) => (atId.value = steps.value[i]?.id),
});
const step = computed(() => steps.value[index.value]);
const stepText = computed(() =>
  step.value
    ? `Right after ${step.value.type} · ${formatTime(step.value.time)} (event ${index.value + 1} of ${steps.value.length})`
    : 'Now (live)',
);

const overlay = computed(() =>
  shown.value
    ? overlayOf(props.detail, shown.value, step.value?.at)
    : undefined,
);
const missing = computed(() =>
  shown.value ? missingRules(props.detail, shown.value, step.value?.at) : [],
);

const sliderId = `${useId()}-at`;
</script>

<template>
  <Message
    v-if="catalog.pipelinesError"
    severity="error"
    class="mb-4"
    role="alert"
  >
    Couldn't load the pipelines: {{ catalog.pipelinesError }}
  </Message>
  <!-- Until the pipelines load, a RuleSet missing from them means nothing: none is called gone. -->
  <p
    v-if="!catalog.pipelinesLoaded && !catalog.pipelinesError"
    class="text-sm text-ccf-600 dark:text-ccf-400"
    role="status"
    data-testid="pipelines-loading"
  >
    Loading pipelines…
  </p>
  <p
    v-else-if="catalog.pipelinesLoaded && !acted.length && !shown"
    class="text-sm text-ccf-600 dark:text-ccf-400"
    data-testid="pipeline-none"
  >
    No pipeline has acted on this work item yet.
  </p>
  <div
    v-else-if="catalog.pipelinesLoaded"
    class="grid gap-4 lg:grid-cols-[fit-content(16rem)_minmax(0,1fr)]"
  >
    <nav aria-label="Pipelines that acted on this work item">
      <p class="mb-1 text-xs text-ccf-600 dark:text-ccf-400">
        Acted on it, latest first
      </p>
      <ul class="flex flex-col gap-1 text-sm">
        <li v-for="(a, i) in acted" :key="a.ruleSet">
          <button
            type="button"
            class="flex w-full gap-2 rounded px-2 py-1 text-left hover:bg-ccf-100 disabled:cursor-not-allowed disabled:opacity-60 dark:hover:bg-ccf-800"
            :class="
              a.ruleSet === shown?.ruleSet ? 'bg-ccf-100 dark:bg-ccf-800' : ''
            "
            :aria-current="a.ruleSet === shown?.ruleSet ? 'true' : undefined"
            :disabled="!a.pipeline"
            :data-rank="i"
            data-testid="acted-pipeline"
            @click="pick(a.ruleSet)"
          >
            <span
              class="w-1 shrink-0 self-stretch rounded bg-violet-600 dark:bg-violet-300"
              :style="{ opacity: heatOpacity(i) }"
              aria-hidden="true"
            />
            <span class="min-w-0">
              <span
                class="block font-mono text-xs [overflow-wrap:anywhere]"
                :class="a.ruleSet === shown?.ruleSet ? 'font-semibold' : ''"
                >{{ a.ruleSet }}</span
              >
              <span class="block text-xs text-ccf-600 dark:text-ccf-400">
                <template v-if="!a.pipeline">no longer in the catalog</template>
                <template v-else-if="a.inFlight"
                  ><span class="text-blue-700 dark:text-blue-300"
                    >in progress</span
                  >
                  · {{ formatTime(a.last) }}</template
                >
                <template v-else>{{ formatTime(a.last) }}</template>
              </span>
            </span>
          </button>
        </li>
      </ul>
    </nav>

    <section v-if="shown" data-testid="workitem-pipeline">
      <div class="mb-2 flex flex-wrap items-baseline gap-2">
        <h3 class="font-mono font-semibold">{{ shown.ruleSet }}</h3>
        <RouterLink
          :to="{
            name: 'catalog',
            query: { tab: 'pipelines', item: shown.ruleSet },
          }"
          class="text-xs text-ccf-600 underline dark:text-ccf-400"
          >in the catalog</RouterLink
        >
        <RouterLink
          :to="{ name: 'pipelines', params: { ruleSet: shown.ruleSet } }"
          class="text-xs text-ccf-600 underline dark:text-ccf-400"
          data-testid="pipeline-all-items"
          >all items on {{ shown.ruleSet }} →</RouterLink
        >
      </div>
      <PipelineGraph
        :pipeline="shown"
        :overlay="overlay"
        @select="
          router.push({
            name: 'catalog',
            query: { tab: 'rules', item: $event },
          })
        "
        @open="
          (tab, item) => router.push({ name: 'catalog', query: { tab, item } })
        "
        @latest="openLatest"
      />

      <div class="mt-3 flex flex-col gap-1 text-xs" data-testid="pipeline-time">
        <label :for="sliderId" class="text-ccf-600 dark:text-ccf-400"
          >Point in time</label
        >
        <input
          :id="sliderId"
          v-model.number="index"
          type="range"
          min="0"
          :max="steps.length"
          step="1"
          class="w-full accent-violet-600 dark:accent-violet-300"
          :aria-valuetext="stepText"
          data-testid="pipeline-slider"
        />
        <p aria-live="polite" data-testid="pipeline-step">{{ stepText }}</p>
        <p
          v-if="timeline.truncated && steps.length"
          class="text-amber-800 dark:text-amber-200"
          data-testid="pipeline-aged-out"
        >
          Older history has aged out: this starts at the oldest event the work
          item still has, {{ formatTime(steps[0]!.time) }}.
        </p>
      </div>

      <div
        v-if="missing.length"
        class="mt-3 text-xs"
        data-testid="pipeline-missing"
      >
        <p class="text-ccf-600 dark:text-ccf-400">
          Fired on this item, no longer in the catalog:
        </p>
        <ul class="mt-1 flex flex-col gap-0.5">
          <li v-for="m in missing" :key="`${m.ruleSet}/${m.rule}`">
            <code>{{ m.ruleSet }} / {{ m.rule }}</code> · last
            {{ formatTime(m.last) }}
          </li>
        </ul>
      </div>
    </section>
  </div>
</template>
