<script setup lang="ts">
import { computed, onMounted, onScopeDispose, watch } from 'vue';
import { RouterLink, useRoute, useRouter } from 'vue-router';
import PipelineGraph from '@/components/catalog/PipelineGraph.vue';
import PipelineEvents from '@/components/pipelines/PipelineEvents.vue';
import { aggregateOverlay } from '@/components/pipelines/aggregateOverlay';
import {
  clockTime,
  defaultPipeline,
  retentionText,
  totalsText,
  windowOf,
  WINDOWS,
  type PipelineWindow,
} from '@/components/pipelines/pipelines';
import PageHeader from '@/components/shared/PageHeader.vue';
import StatusPill from '@/components/shared/StatusPill.vue';
import { useClock } from '@/composables/useClock';
import { useStream } from '@/composables/useStream';
import { useCatalogStore } from '@/stores/catalog';
import { usePipelinesStore } from '@/stores/pipelines';
import Message from '@/volt/Message.vue';

/**
 * Every pipeline at once, live: the list (status and totals), and the picked one's dashboard
 * over a window: how many work items are processing and processed, its drawing (shaded by
 * recency, each TaskSpec with its counts), and its latest events, each linking to its work
 * item's Pipeline tab. The pick is the path's RuleSet; on `/pipelines` alone, the busiest active
 * pipeline when the list arrives, put in the path once (a live refetch never moves it). The
 * window is `?window=` (1h, 6h, 24h). A burst of work item or task updates is one quiet
 * refetch, at least every 5 s while it lasts.
 */
const store = usePipelinesStore();
const catalog = useCatalogStore();
const route = useRoute();
const router = useRouter();
const clock = useClock();

const win = computed(() => windowOf(route.query.window));
const items = computed(() => store.list?.items ?? []);
const shown = computed(() => {
  const r = route.params.ruleSet;
  return typeof r === 'string' && r ? r : undefined;
});
const pipeline = computed(() =>
  catalog.pipelines.find((p) => p.ruleSet === shown.value),
);
const sum = computed(() =>
  store.summary?.ruleSet === shown.value ? store.summary : null,
);
/** Every item's activity on the drawing: recency shading, and counts on the TaskSpecs. */
const overlay = computed(() =>
  sum.value && pipeline.value
    ? aggregateOverlay(sum.value, pipeline.value)
    : undefined,
);

function load(quiet = false): void {
  void store.loadList(win.value, { quiet, at: clock() });
  if (shown.value)
    void store.loadSummary(shown.value, win.value, { quiet, at: clock() });
}
onMounted(() => {
  if (!catalog.pipelinesLoaded) void catalog.loadPipelines();
});
watch(win, (w) => void store.loadList(w, { at: clock() }), {
  immediate: true,
});
watch(
  [shown, win],
  ([r, w]) => {
    if (r) void store.loadSummary(r, w, { at: clock() });
  },
  { immediate: true },
);
// The default pick, once: into the path, so the list's next refetch can't move it.
watch(
  [shown, items],
  ([r, list]) => {
    const pick = r ? undefined : defaultPipeline(list);
    if (pick)
      void router.replace({
        name: 'pipelines',
        params: { ruleSet: pick },
        query: route.query,
      });
  },
  { immediate: true },
);

function pickWindow(w: PipelineWindow): void {
  void router.replace({ query: { ...route.query, window: w } });
}

// Live: any work item or task change may move a total. A burst is one quiet refetch QUIET after
// its last update; a long one refetches at least every MAX_WAIT, and once more when it ends.
const QUIET = 1000;
const MAX_WAIT = 5000;
let timer: ReturnType<typeof setTimeout> | undefined;
let first: number | undefined; // the burst's first update since the last refetch
let last = 0; // its latest update
function schedule(): void {
  clearTimeout(timer);
  const at = Math.min(last + QUIET, (first ?? last) + MAX_WAIT);
  timer = setTimeout(fire, Math.max(0, at - Date.now()));
}
function fire(): void {
  load(true);
  const now = Date.now();
  if (now - last < QUIET) {
    first = now;
    schedule();
  } else {
    first = timer = undefined;
  }
}
function refreshSoon(): void {
  last = Date.now();
  first ??= last;
  schedule();
}
onScopeDispose(() => clearTimeout(timer));
useStream(
  () => ['workitems', 'tasks'],
  { 'workitem.updated': refreshSoon, 'task.updated': refreshSoon },
  { onResync: refreshSoon },
);

// A quiet refetch that failed: what is shown is from the last one that worked.
const stale = computed(() => {
  const failed = [store.listStale, store.summaryStale].filter(
    (s) => s !== null,
  );
  if (!failed.length) return undefined;
  const at = Math.max(...failed.map((s) => s.failedAt.getTime()));
  const from = Math.min(...failed.map((s) => s.dataFrom.getTime()));
  return `Couldn't refresh at ${clockTime(new Date(at))}, showing data from ${clockTime(new Date(from))}.`;
});

const retention = computed(() => {
  const s = store.list?.retentionSeconds;
  return s === undefined ? undefined : retentionText(s);
});
</script>

<template>
  <PageHeader title="Pipelines">
    Every work item on each pipeline, live. A work item's own Pipeline tab shows
    one item; this shows them all.
  </PageHeader>
  <Message v-if="store.listError" severity="error" class="mb-4" role="alert">
    Couldn't load the pipelines: {{ store.listError }}
  </Message>
  <p
    v-if="stale"
    class="mb-4 text-xs text-ccf-600 dark:text-ccf-300"
    role="status"
    data-testid="pipelines-stale"
  >
    {{ stale }}
  </p>
  <div class="grid gap-6 lg:grid-cols-[fit-content(18rem)_minmax(0,1fr)]">
    <nav aria-label="Pipelines" data-testid="pipelines-list">
      <ul class="flex flex-col gap-1 text-sm">
        <li v-for="p in items" :key="p.ruleSet">
          <RouterLink
            :to="{
              name: 'pipelines',
              params: { ruleSet: p.ruleSet },
              query: route.query.window ? { window: win } : {},
            }"
            class="flex items-start gap-2 rounded px-2 py-1 hover:bg-ccf-100 dark:hover:bg-ccf-800"
            :class="p.ruleSet === shown ? 'bg-ccf-100 dark:bg-ccf-800' : ''"
            :aria-current="p.ruleSet === shown ? 'page' : undefined"
            data-testid="pipelines-item"
          >
            <span
              class="mt-1.5 size-2 shrink-0 rounded-full"
              :class="
                p.status === 'active'
                  ? 'animate-pulse bg-blue-600 dark:bg-blue-400'
                  : 'bg-ccf-300 dark:bg-ccf-600'
              "
              :title="p.status"
              aria-hidden="true"
            />
            <span class="min-w-0">
              <span
                class="block font-mono text-xs [overflow-wrap:anywhere]"
                :class="p.ruleSet === shown ? 'font-semibold' : ''"
                >{{ p.ruleSet }}</span
              >
              <span class="block text-xs text-ccf-600 dark:text-ccf-400"
                ><span class="sr-only">{{ p.status }}: </span
                >{{ totalsText(p) }}</span
              >
            </span>
          </RouterLink>
        </li>
      </ul>
    </nav>

    <section v-if="shown" :aria-label="shown" data-testid="pipeline-dashboard">
      <div class="mb-3 flex flex-wrap items-center gap-3">
        <h2 class="font-mono text-lg font-semibold">{{ shown }}</h2>
        <StatusPill
          v-if="sum"
          :label="sum.status"
          :tone="sum.status === 'active' ? 'info' : 'neutral'"
        />
        <RouterLink
          :to="{ name: 'catalog', query: { tab: 'pipelines', item: shown } }"
          class="text-xs text-ccf-600 underline dark:text-ccf-400"
          >in the catalog</RouterLink
        >
        <div
          role="group"
          aria-label="Window"
          class="ms-auto flex overflow-hidden rounded border border-ccf-300 text-xs dark:border-ccf-700"
          data-testid="pipeline-window"
        >
          <button
            v-for="w in WINDOWS"
            :key="w"
            type="button"
            class="px-2 py-1"
            :class="
              w === win
                ? 'bg-ccf-800 text-white dark:bg-ccf-200 dark:text-ccf-900'
                : 'hover:bg-ccf-100 dark:hover:bg-ccf-800'
            "
            :aria-pressed="w === win"
            @click="pickWindow(w)"
          >
            {{ w }}
          </button>
        </div>
      </div>
      <p
        v-if="retention"
        class="mb-3 text-xs text-ccf-600 dark:text-ccf-400"
        data-testid="pipeline-retention"
      >
        The dispatcher keeps {{ retention }} of history: nothing older than that
        exists, whatever the window.
      </p>

      <Message
        v-if="store.summaryError"
        severity="error"
        class="mb-4"
        role="alert"
      >
        Couldn't load {{ shown }}: {{ store.summaryError }}
      </Message>
      <p
        v-else-if="store.summaryNotFound"
        class="text-sm text-ccf-600 dark:text-ccf-400"
      >
        The catalog has no RuleSet {{ shown }}.
      </p>
      <p
        v-else-if="!sum"
        class="text-sm text-ccf-600 dark:text-ccf-400"
        role="status"
      >
        Loading…
      </p>
      <template v-else>
        <div
          class="mb-4 grid gap-3 sm:grid-cols-2"
          data-testid="pipeline-tiles"
        >
          <div
            class="rounded border border-blue-300 bg-blue-50 p-3 dark:border-blue-800 dark:bg-blue-950"
            data-testid="tile-processing"
          >
            <p class="text-xs text-blue-800 dark:text-blue-200">Processing</p>
            <p class="text-2xl font-semibold tabular-nums">
              {{ sum.processing }}
            </p>
            <p class="text-xs text-ccf-600 dark:text-ccf-400">
              now: a task pending, queued or running
            </p>
          </div>
          <div
            class="rounded border border-emerald-300 bg-emerald-50 p-3 dark:border-emerald-800 dark:bg-emerald-950"
            data-testid="tile-processed"
          >
            <p class="text-xs text-emerald-800 dark:text-emerald-200">
              Processed
            </p>
            <p class="text-2xl font-semibold tabular-nums">
              {{ sum.processed }}
            </p>
            <p class="text-xs text-ccf-600 dark:text-ccf-400">
              in the last {{ sum.window }}: closed, or its last task ended
            </p>
          </div>
        </div>
        <PipelineGraph
          v-if="pipeline"
          :pipeline="pipeline"
          :overlay="overlay"
          class="mb-4"
          @select="
            router.push({
              name: 'catalog',
              query: { tab: 'rules', item: $event },
            })
          "
          @open="
            (tab, item) =>
              router.push({ name: 'catalog', query: { tab, item } })
          "
        />
        <PipelineEvents
          :rule-set="shown"
          :events="sum.events"
          :more="sum.moreEvents"
        />
      </template>
    </section>
    <p v-else-if="store.list" class="text-sm text-ccf-600 dark:text-ccf-400">
      The catalog has no pipeline yet.
    </p>
  </div>
</template>
