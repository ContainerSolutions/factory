<script setup lang="ts">
import { computed, onScopeDispose, ref, watch } from 'vue';
import { RouterLink, useRoute, useRouter } from 'vue-router';
import PauseControls from '@/components/controls/PauseControls.vue';
import WorkItemAdmin from '@/components/controls/WorkItemAdmin.vue';
import DecisionWhy from '@/components/shared/DecisionWhy.vue';
import PageHeader from '@/components/shared/PageHeader.vue';
import TabList from '@/components/shared/TabList.vue';
import { pickTab, tabPanelAttrs, type Tab } from '@/components/shared/tabs';
import { titleOf } from '@/components/workitem/board';
import { catalogSHAFor } from '@/components/workitem/timeline';
import LLMTasks from '@/components/workitem/LLMTasks.vue';
import WorkItemHeader from '@/components/workitem/WorkItemHeader.vue';
import WorkItemPipeline from '@/components/workitem/WorkItemPipeline.vue';
import WorkItemTimeline from '@/components/workitem/WorkItemTimeline.vue';
import { useStream } from '@/composables/useStream';
import { useWorkItemsStore } from '@/stores/workitems';
import Message from '@/volt/Message.vue';

const props = defineProps<{ id: string }>();

const store = useWorkItemsStore();
const route = useRoute();
const router = useRouter();

const tabs = computed<Tab[]>(() => [
  { id: 'pipeline', label: 'Pipeline' },
  {
    id: 'tasks',
    label: 'LLM tasks',
    count: detail.value?.tasks.length ?? 0,
  },
  { id: 'timeline', label: 'Timeline' },
]);
/** The tab lives in the URL (?tab=timeline). */
const tab = computed(() => pickTab(tabs.value, route.query.tab));

function selectTab(id: string): void {
  router.replace({ query: { ...route.query, tab: id } });
}

/** A replay recorded decisions: reload the work item, keeping the page as it is meanwhile. */
function replayed(): void {
  store.loadItem(props.id, { quiet: true });
}

/** The work item is gone: back to the board. */
function deleted(): void {
  router.push({ name: 'board' });
}

// Live: the item or one of its tasks changed (a decision, a dispatch, a run starting or ending,
// a redispatch). A burst of updates is one quiet reload.
let reloadTimer: ReturnType<typeof setTimeout> | undefined;
function reloadSoon(): void {
  clearTimeout(reloadTimer);
  reloadTimer = setTimeout(
    () => store.loadItem(props.id, { quiet: true }),
    250,
  );
}
onScopeDispose(() => clearTimeout(reloadTimer));
useStream(
  () => [`workitems/${props.id}`, 'tasks'],
  {
    'workitem.updated': (item) => {
      if (item.metadata.name === props.id) reloadSoon();
    },
    'task.updated': (task) => {
      if (task.metadata.workItem === props.id) reloadSoon();
    },
  },
  { onResync: reloadSoon },
);

const whyIndex = ref<number | null>(null);
const whyVisible = computed({
  get: () => whyIndex.value !== null,
  set: (v) => {
    if (!v) whyIndex.value = null;
  },
});

watch(
  () => props.id,
  (id) => {
    whyIndex.value = null;
    store.loadItem(id);
  },
  { immediate: true },
);

const detail = computed(() => store.current);
const decision = computed(() =>
  whyIndex.value === null
    ? null
    : (detail.value?.workItem.status?.decisions?.[whyIndex.value] ?? null),
);
const catalogSHA = computed(() =>
  decision.value && detail.value
    ? catalogSHAFor(decision.value, detail.value.tasks)
    : undefined,
);
</script>

<template>
  <nav aria-label="Breadcrumb" class="mb-2 text-sm">
    <RouterLink
      :to="{ name: 'board' }"
      class="text-ccf-600 hover:underline dark:text-ccf-400"
      >← Board</RouterLink
    >
  </nav>

  <template v-if="detail">
    <PageHeader :title="titleOf(detail.workItem)">
      Work item <code class="text-xs">{{ detail.workItem.metadata.name }}</code>
    </PageHeader>
    <div class="-mt-3 mb-6 flex flex-wrap items-center gap-4">
      <PauseControls scope="workitem" :name="detail.workItem.metadata.name" />
      <WorkItemAdmin :item="detail.workItem" @deleted="deleted" />
    </div>
    <WorkItemHeader :item="detail.workItem" />
    <TabList
      :tabs="tabs"
      :model-value="tab"
      label="Work item views"
      id-prefix="workitem"
      @update:model-value="selectTab"
    />
    <div v-bind="tabPanelAttrs('workitem', tab)" class="mb-8">
      <WorkItemPipeline v-if="tab === 'pipeline'" :detail="detail" />
      <LLMTasks
        v-else-if="tab === 'tasks'"
        :detail="detail"
        :focus="
          typeof route.query.task === 'string' ? route.query.task : undefined
        "
      />
      <WorkItemTimeline
        v-else
        :detail="detail"
        @why="whyIndex = $event"
        @replayed="replayed"
      />
    </div>
    <DecisionWhy
      v-model:visible="whyVisible"
      :decision="decision"
      :catalog-sha="catalogSHA"
    />
  </template>

  <template v-else-if="store.currentNotFound">
    <PageHeader title="Work item not found">
      There is no work item <code class="text-xs">{{ id }}</code
      >.
    </PageHeader>
  </template>

  <template v-else-if="store.currentError">
    <PageHeader title="Work item" />
    <Message severity="error" role="alert">
      Couldn't load the work item: {{ store.currentError }}
    </Message>
  </template>

  <template v-else>
    <PageHeader title="Work item" />
    <p class="text-sm text-ccf-600 dark:text-ccf-400" role="status">Loading…</p>
  </template>
</template>
