<script setup lang="ts">
import { computed } from 'vue';
import { RouterLink } from 'vue-router';
import StatusPill from '@/components/shared/StatusPill.vue';
import PipelineGraph from './PipelineGraph.vue';
import {
  gateText,
  nodeOf,
  onText,
  parseNode,
  readText,
  writeText,
  type Pipeline,
} from './pipeline';

/**
 * One RuleSet as a pipeline: its flow (provider → rule → TaskSpec → run → rule), its rules in
 * evaluation order, each with its phase (with its base RuleSets' rules, greyed, marked with
 * their RuleSet; the other overlapping RuleSets one entry each) and its state machine, as `factory catalog describe`
 * prints them. Picking a rule (in the drawing or the table) emits `rule`. With `live` (the
 * loaded catalog's, not a draft's), a link opens it on the Pipelines page.
 */
const props = defineProps<{ pipeline: Pipeline; live?: boolean }>();
const emit = defineEmits<{
  rule: [name: string];
  open: [tab: string, item: string];
}>();

const headingId = computed(() => `pipeline-${props.pipeline.ruleSet}`);

/** The flow as sentences, for reading without the drawing: the gates, then each edge. */
const flow = computed(() => [
  ...(props.pipeline.gates ?? []).map((g) => `gate ${gateText(g)}`),
  ...props.pipeline.edges.map((e) => {
    const [, from] = parseNode(nodeOf(e.from));
    const [, to] = parseNode(nodeOf(e.to));
    switch (e.kind) {
      case 'dispatch':
        return `${from} dispatches ${to}`;
      case 'outcome':
        return `${from} ${e.label} → ${to}`;
      default:
        return `${from} (${e.label}) → ${to}`;
    }
  }),
]);
</script>

<template>
  <section :aria-labelledby="headingId" data-testid="pipeline">
    <div class="mb-2 flex flex-wrap items-baseline gap-2">
      <h3 :id="headingId" class="font-mono font-semibold">
        {{ pipeline.ruleSet }}
      </h3>
      <span v-if="pipeline.file" class="font-mono text-xs text-ccf-500">{{
        pipeline.file
      }}</span>
      <RouterLink
        v-if="live"
        :to="{ name: 'pipelines', params: { ruleSet: pipeline.ruleSet } }"
        class="text-xs text-ccf-600 underline dark:text-ccf-400"
        data-testid="pipeline-live"
        >live</RouterLink
      >
    </div>
    <p class="mb-2 text-xs text-ccf-600 dark:text-ccf-400">
      A provider's events (pills, events on the arrow) start rules; a rule
      dispatches a TaskSpec (double box); the TaskSpec's run, completed with an
      outcome or failed, starts the next rule. Edges come from reading each
      rule's <code>where</code>: a rule that doesn't say which TaskSpec it
      reacts to is drawn after every TaskSpec (hover one to light up all). Gates
      are the line above the drawing; final rules are amber; dashed amber arrows
      are real loops. Grey, dotted rules belong to a base RuleSet (it selects a
      gate and covers this one's scope): they run on the same work items, in
      this order. Other RuleSets whose scope overlaps are listed under the
      drawing.
    </p>
    <PipelineGraph
      :pipeline="pipeline"
      @select="emit('rule', $event)"
      @open="(tab, item) => emit('open', tab, item)"
    />
    <p
      v-if="pipeline.alsoEvaluated?.length"
      class="mt-2 flex flex-wrap items-center gap-1 text-xs text-ccf-500 dark:text-ccf-400"
      data-testid="pipeline-also-evaluated"
    >
      Also evaluated here:
      <span
        v-for="a in pipeline.alsoEvaluated"
        :key="a.ruleSet"
        class="rounded-full border border-dashed border-ccf-300 bg-gray-50 px-2 py-0.5 font-mono dark:border-ccf-600 dark:bg-ccf-950"
        :title="`RuleSet ${a.ruleSet} overlaps this one's scope: the engine evaluates its rules on these events too`"
        >{{ a.ruleSet }} ({{ a.rules }}
        {{ a.rules === 1 ? 'rule' : 'rules' }})</span
      >
    </p>
    <details class="mt-2 text-xs">
      <summary class="cursor-pointer text-ccf-600 dark:text-ccf-400">
        The flow as text
      </summary>
      <ul class="mt-1 list-disc ps-5 font-mono" data-testid="pipeline-flow">
        <li v-for="(f, i) in flow" :key="i">{{ f }}</li>
      </ul>
    </details>

    <h4 class="mt-6 mb-2 font-semibold">Rules, in evaluation order</h4>
    <div class="overflow-x-auto">
      <table class="w-full text-left text-xs" data-testid="pipeline-rules">
        <thead class="text-ccf-600 dark:text-ccf-400">
          <tr>
            <th class="py-1 pe-2">#</th>
            <th class="py-1 pe-2">Rule</th>
            <th class="py-1 pe-2">On</th>
            <th class="py-1 pe-2">Where</th>
            <th class="py-1 pe-2">Phase</th>
            <th class="py-1 pe-2">Actions</th>
            <th class="py-1">From</th>
          </tr>
        </thead>
        <tbody>
          <tr
            v-for="(r, i) in pipeline.rules"
            :key="r.name"
            class="border-t border-ccf-100 align-top dark:border-ccf-800"
            :class="r.from ? 'text-ccf-500 dark:text-ccf-400' : ''"
            :data-from="r.from"
          >
            <td class="py-1 pe-2">{{ i + 1 }}</td>
            <td class="py-1 pe-2">
              <button
                type="button"
                class="font-mono underline"
                @click="emit('rule', r.name)"
              >
                {{ r.name }}
              </button>
              <StatusPill v-if="r.gate" class="ms-1" label="gate" tone="warn" />
              <StatusPill
                v-else-if="r.final"
                class="ms-1"
                label="final"
                tone="warn"
              />
              <span
                v-for="c in r.caps ?? []"
                :key="c.taskSpec"
                class="ms-1 text-ccf-500"
                >(while {{ c.taskSpec }} &lt; {{ c.max }})</span
              >
            </td>
            <td class="py-1 pe-2 font-mono">{{ onText(r) }}</td>
            <td class="py-1 pe-2 font-mono break-all">
              {{ r.where || 'always' }}
            </td>
            <td class="py-1 pe-2" data-testid="pipeline-rule-phase">
              {{ r.phase }}
              <span class="text-ccf-500 dark:text-ccf-400">{{
                r.priority
              }}</span>
            </td>
            <td class="py-1 pe-2">
              <ul>
                <li v-for="(a, j) in r.actions" :key="j">{{ a.summary }}</li>
              </ul>
            </td>
            <td class="py-1 font-mono">
              {{ r.from ? `from ${r.from}` : '' }}
            </td>
          </tr>
        </tbody>
      </table>
    </div>

    <template v-if="pipeline.state.length">
      <h4 class="mt-6 mb-2 font-semibold">State</h4>
      <div class="overflow-x-auto">
        <table class="w-full text-left text-xs" data-testid="pipeline-state">
          <thead class="text-ccf-600 dark:text-ccf-400">
            <tr>
              <th class="py-1 pe-2">Key</th>
              <th class="py-1 pe-2">Allowed values</th>
              <th class="py-1 pe-2">Written by</th>
              <th class="py-1">Read by</th>
            </tr>
          </thead>
          <tbody>
            <tr
              v-for="s in pipeline.state"
              :key="s.key"
              class="border-t border-ccf-100 align-top dark:border-ccf-800"
            >
              <td class="py-1 pe-2 font-mono">
                {{ s.key }}
                <span
                  v-if="!s.declared"
                  class="text-amber-700 dark:text-amber-300"
                  >(not in stateKeys)</span
                >
              </td>
              <td class="py-1 pe-2 font-mono">
                {{ s.values.length ? s.values.join(', ') : 'any' }}
              </td>
              <td class="py-1 pe-2 font-mono">
                <div v-for="(w, i) in s.writes" :key="i">
                  {{ writeText(w) }}
                </div>
              </td>
              <td class="py-1 font-mono">
                <div v-for="(r, i) in s.reads" :key="i">{{ readText(r) }}</div>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
  </section>
</template>
