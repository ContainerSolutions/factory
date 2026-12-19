import { defineStore } from 'pinia';
import { ref } from 'vue';
import { api, describeProblem, type Schemas } from '@/api/client';
import type { PipelineWindow } from '@/components/pipelines/pipelines';

function message(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

/** A quiet load that failed: when, and when what is still shown was loaded. */
export interface Stale {
  failedAt: Date;
  dataFrom: Date;
}

/** How a load is made: quiet (a live update) or not, and when (the page's clock). */
interface LoadOptions {
  quiet?: boolean;
  at?: Date;
}

/**
 * The Pipelines page's data: every pipeline's totals (`GET /pipelines`) and the shown one's
 * activity (`GET /pipelines/{ruleSet}`), over a window. A quiet load (a live update) keeps what is
 * shown, and a failure leaves it, marked stale (listStale, summaryStale) until a load works; only
 * the latest request's response is applied.
 */
export const usePipelinesStore = defineStore('pipelines', () => {
  const list = ref<Schemas['PipelineSummaryList'] | null>(null);
  const listError = ref<string | null>(null);
  const summary = ref<Schemas['PipelineSummary'] | null>(null);
  const summaryError = ref<string | null>(null);
  const summaryNotFound = ref(false);
  const summaryLoading = ref(false);
  const listStale = ref<Stale | null>(null);
  const summaryStale = ref<Stale | null>(null);
  let latestList = 0;
  let latestSummary = 0;
  let listAt: Date | undefined;
  let summaryAt: Date | undefined;

  function failedQuietly(
    stale: typeof listStale,
    shownAt: Date | undefined,
    at: Date,
  ): void {
    if (shownAt) stale.value = { failedAt: at, dataFrom: shownAt };
  }

  async function loadList(
    window: PipelineWindow,
    { quiet = false, at = new Date() }: LoadOptions = {},
  ): Promise<void> {
    const mine = ++latestList;
    try {
      const { data, error, response } = await api.GET('/pipelines', {
        params: { query: { window } },
      });
      if (mine !== latestList) return;
      if (data) {
        list.value = data;
        listError.value = null;
        listStale.value = null;
        listAt = at;
      } else if (quiet) failedQuietly(listStale, listAt, at);
      else listError.value = describeProblem(error, response);
    } catch (e) {
      if (mine !== latestList) return;
      if (quiet) failedQuietly(listStale, listAt, at);
      else listError.value = message(e);
    }
  }

  async function loadSummary(
    ruleSet: string,
    window: PipelineWindow,
    { quiet = false, at = new Date() }: LoadOptions = {},
  ): Promise<void> {
    const mine = ++latestSummary;
    if (!quiet || summary.value?.ruleSet !== ruleSet) {
      summary.value = null;
      summaryError.value = null;
      summaryNotFound.value = false;
      summaryLoading.value = true;
      summaryStale.value = null;
      summaryAt = undefined;
    }
    try {
      const { data, error, response } = await api.GET('/pipelines/{ruleSet}', {
        params: { path: { ruleSet }, query: { window } },
      });
      if (mine !== latestSummary) return;
      if (data) {
        summary.value = data;
        summaryError.value = null;
        summaryStale.value = null;
        summaryAt = at;
      } else if (quiet) failedQuietly(summaryStale, summaryAt, at);
      else if (response.status === 404) summaryNotFound.value = true;
      else summaryError.value = describeProblem(error, response);
    } catch (e) {
      if (mine !== latestSummary) return;
      if (quiet) failedQuietly(summaryStale, summaryAt, at);
      else summaryError.value = message(e);
    } finally {
      if (mine === latestSummary) summaryLoading.value = false;
    }
  }

  return {
    list,
    listError,
    summary,
    summaryError,
    summaryNotFound,
    summaryLoading,
    listStale,
    summaryStale,
    loadList,
    loadSummary,
  };
});
