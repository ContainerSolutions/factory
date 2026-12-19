import { defineStore } from 'pinia';
import { ref } from 'vue';
import { api, describeProblem, type Schemas } from '@/api/client';
import type { PipelineWindow } from '@/components/pipelines/pipelines';

function message(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}

/**
 * The Pipelines page's data: every pipeline's totals (`GET /pipelines`) and the shown one's
 * activity (`GET /pipelines/{ruleSet}`), over a window. A quiet load (a live update) keeps what is
 * shown, and a failure leaves it; only the latest request's response is applied.
 */
export const usePipelinesStore = defineStore('pipelines', () => {
  const list = ref<Schemas['PipelineSummaryList'] | null>(null);
  const listError = ref<string | null>(null);
  const summary = ref<Schemas['PipelineSummary'] | null>(null);
  const summaryError = ref<string | null>(null);
  const summaryNotFound = ref(false);
  const summaryLoading = ref(false);
  let latestList = 0;
  let latestSummary = 0;

  async function loadList(
    window: PipelineWindow,
    { quiet = false }: { quiet?: boolean } = {},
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
      } else if (!quiet) listError.value = describeProblem(error, response);
    } catch (e) {
      if (mine === latestList && !quiet) listError.value = message(e);
    }
  }

  async function loadSummary(
    ruleSet: string,
    window: PipelineWindow,
    { quiet = false }: { quiet?: boolean } = {},
  ): Promise<void> {
    const mine = ++latestSummary;
    if (!quiet || summary.value?.ruleSet !== ruleSet) {
      summary.value = null;
      summaryError.value = null;
      summaryNotFound.value = false;
      summaryLoading.value = true;
    }
    try {
      const { data, error, response } = await api.GET('/pipelines/{ruleSet}', {
        params: { path: { ruleSet }, query: { window } },
      });
      if (mine !== latestSummary) return;
      if (data) {
        summary.value = data;
        summaryError.value = null;
      } else if (quiet) return;
      else if (response.status === 404) summaryNotFound.value = true;
      else summaryError.value = describeProblem(error, response);
    } catch (e) {
      if (mine === latestSummary && !quiet) summaryError.value = message(e);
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
    loadList,
    loadSummary,
  };
});
