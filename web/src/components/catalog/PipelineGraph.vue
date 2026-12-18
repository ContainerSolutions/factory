<script setup lang="ts">
import { computed, useId } from 'vue';
import {
  arrowText,
  gateText,
  layout,
  NODE_H,
  type Pipeline,
  type PlacedEdge,
  type PlacedNode,
} from './pipeline';

/**
 * A pipeline's flow as an SVG drawing, left to right: providers (pills) → rules (boxes, each
 * with its phase above it; final rules amber) → TaskSpecs (double boxes) → the run's ending on
 * the edges → the next rules. Arrows say the events. A rule that reacts to any run is drawn
 * once after each TaskSpec, its boxes marked ×N. Real loops curve below. Another RuleSet's
 * rules (`from`) and their edges are grey and dotted, the RuleSet on hover. The gates are a
 * line above the drawing, a legend sits under it. A rule (or gate) is a button: clicking it
 * emits `select` with its name.
 */
const props = defineProps<{ pipeline: Pipeline }>();
const emit = defineEmits<{ select: [rule: string] }>();

const id = useId();
const drawn = computed(() => layout(props.pipeline));
const title = computed(() => `Flow of RuleSet ${props.pipeline.ruleSet}`);

function nodeClass(n: PlacedNode): string {
  switch (n.kind) {
    case 'provider':
      return 'fill-ccf-100 stroke-ccf-400 dark:fill-ccf-800 dark:stroke-ccf-500';
    case 'taskspec':
      return 'fill-sky-50 stroke-sky-500 dark:fill-sky-950 dark:stroke-sky-400';
    default:
      // Another RuleSet's: pale, its border dotted; a borrowed gate keeps its amber stroke.
      if (n.from)
        return n.final
          ? 'fill-gray-50 stroke-amber-500 dark:fill-ccf-950 dark:stroke-amber-400'
          : 'fill-gray-50 stroke-ccf-300 dark:fill-ccf-950 dark:stroke-ccf-600';
      if (n.final)
        return 'fill-amber-50 stroke-amber-500 dark:fill-amber-950 dark:stroke-amber-400';
      // The boxes of one rule drawn after each TaskSpec share a colour.
      return n.copies
        ? 'fill-violet-50 stroke-violet-500 dark:fill-violet-950 dark:stroke-violet-400'
        : 'fill-white stroke-ccf-500 dark:fill-ccf-900 dark:stroke-ccf-400';
  }
}

function edgeClass(e: PlacedEdge): string {
  if (e.back) return 'stroke-amber-500 dark:stroke-amber-400';
  if (e.applied) return 'stroke-ccf-300 dark:stroke-ccf-600';
  return 'stroke-ccf-400 dark:stroke-ccf-500';
}

function edgeDash(e: PlacedEdge): string {
  if (e.back) return '5 3';
  return e.applied ? '2 3' : '';
}

function nodeTitle(n: PlacedNode): string {
  if (n.kind === 'taskspec') return `TaskSpec ${n.label}`;
  if (n.kind === 'provider') return `Provider ${n.label}`;
  const copies = n.copies
    ? `, drawn ${n.copies} times: once after each TaskSpec`
    : '';
  const what = `Rule ${n.label}${n.final ? ' (final)' : ''}${copies}`;
  return n.from ? `${what}, from RuleSet ${n.from}` : what;
}

/** A label cut to fit its box. */
function fit(text: string, max = 24): string {
  return text.length > max ? `${text.slice(0, max - 1)}…` : text;
}

/** The legend: what each shape, colour and line of the drawing means. */
const legend: {
  text: string;
  rect?: { rx: number; cls: string; dash?: string };
  inner?: boolean;
  line?: { cls: string; dash?: string };
}[] = [
  {
    text: 'provider: its events start rules',
    rect: {
      rx: 6,
      cls: 'fill-ccf-100 stroke-ccf-400 dark:fill-ccf-800 dark:stroke-ccf-500',
    },
  },
  {
    text: 'rule',
    rect: {
      rx: 3,
      cls: 'fill-white stroke-ccf-500 dark:fill-ccf-900 dark:stroke-ccf-400',
    },
  },
  {
    text: 'final rule: stops the rules after it',
    rect: {
      rx: 3,
      cls: 'fill-amber-50 stroke-amber-500 dark:fill-amber-950 dark:stroke-amber-400',
    },
  },
  {
    text: 'GATE, RECORD, ACT, NOTIFY over a rule: its phase, the order rules run in',
  },
  {
    text: 'TaskSpec',
    rect: {
      rx: 3,
      cls: 'fill-sky-50 stroke-sky-500 dark:fill-sky-950 dark:stroke-sky-400',
    },
    inner: true,
  },
  {
    text: 'events on the arrow; from a TaskSpec: completed (with outcomes) or failed',
    line: { cls: 'stroke-ccf-400 dark:stroke-ccf-500' },
  },
  {
    text: 'a loop: the rule dispatches a TaskSpec before it',
    line: { cls: 'stroke-amber-500 dark:stroke-amber-400', dash: '5 3' },
  },
  {
    text: '×N: one rule that reacts to any run, drawn after each TaskSpec',
  },
  {
    text: "to or from another RuleSet's rule",
    line: { cls: 'stroke-ccf-300 dark:stroke-ccf-600', dash: '2 3' },
  },
  {
    text: 'applied from another RuleSet (hover: which)',
    rect: {
      rx: 3,
      cls: 'fill-gray-50 stroke-ccf-300 dark:fill-ccf-950 dark:stroke-ccf-600',
      dash: '3 2',
    },
  },
];

function select(n: PlacedNode): void {
  if (n.kind === 'rule') emit('select', n.label);
}

const gates = computed(() => props.pipeline.gates ?? []);
</script>

<template>
  <div
    class="overflow-x-auto rounded-lg border border-ccf-200 dark:border-ccf-800"
  >
    <ul
      v-if="gates.length"
      class="border-b border-ccf-200 px-3 py-2 text-xs dark:border-ccf-800"
      data-testid="pipeline-gates"
    >
      <li v-for="g in gates" :key="g.name">
        <button
          type="button"
          class="text-start text-amber-800 underline decoration-dotted dark:text-amber-200"
          :title="g.where ? `where ${g.where}` : 'no where: always'"
          data-testid="pipeline-gate"
          @click="emit('select', g.name)"
        >
          <span class="font-semibold uppercase">Gate</span>
          {{ gateText(g) }}
        </button>
      </li>
    </ul>
    <svg
      :viewBox="`0 0 ${drawn.width} ${drawn.height}`"
      :width="drawn.width"
      :height="drawn.height"
      role="img"
      :aria-labelledby="`${id}-title`"
      class="text-ccf-700 dark:text-ccf-300"
      data-testid="pipeline-graph"
    >
      <title :id="`${id}-title`">{{ title }}</title>
      <defs>
        <marker
          :id="`${id}-arrow`"
          viewBox="0 0 10 10"
          refX="9"
          refY="5"
          markerWidth="7"
          markerHeight="7"
          orient="auto-start-reverse"
        >
          <path d="M0,0 L10,5 L0,10 z" class="fill-current" />
        </marker>
      </defs>
      <g fill="none">
        <path
          v-for="(e, i) in drawn.edges"
          :key="`e${i}`"
          :d="e.path"
          :class="edgeClass(e)"
          :stroke-dasharray="edgeDash(e)"
          stroke-width="1.4"
          :marker-end="`url(#${id}-arrow)`"
          :data-edge="`${e.from} -> ${e.to}`"
        />
      </g>
      <g
        v-for="n in drawn.nodes"
        :key="n.id"
        :transform="`translate(${n.x},${n.y})`"
        :data-node="n.id"
        :data-from="n.from"
        :class="[
          n.kind === 'rule' ? 'cursor-pointer' : '',
          n.from ? 'text-ccf-500 dark:text-ccf-400' : '',
        ]"
        :role="n.kind === 'rule' ? 'button' : undefined"
        :tabindex="n.kind === 'rule' ? 0 : undefined"
        :aria-label="n.kind === 'rule' ? `Rule ${n.label}` : undefined"
        @click="select(n)"
        @keydown.enter.prevent="select(n)"
        @keydown.space.prevent="select(n)"
      >
        <title>{{ nodeTitle(n) }}</title>
        <rect
          :width="n.w"
          :height="n.h"
          :rx="n.kind === 'provider' ? NODE_H / 2 : 6"
          :class="nodeClass(n)"
          :stroke-dasharray="n.from ? '3 2' : undefined"
          stroke-width="1.4"
        />
        <rect
          v-if="n.kind === 'taskspec'"
          x="4"
          y="4"
          :width="n.w - 8"
          :height="n.h - 8"
          rx="4"
          fill="none"
          class="stroke-sky-400 dark:stroke-sky-500"
        />
        <text
          :x="n.w / 2"
          :y="n.h / 2 + 4"
          text-anchor="middle"
          class="fill-current font-mono text-[11px]"
        >
          {{ fit(n.label, 24) }}
        </text>
        <text
          v-if="n.phase"
          x="6"
          y="-3"
          class="fill-ccf-500 text-[9px] font-semibold uppercase dark:fill-ccf-400"
          data-testid="rule-phase"
        >
          {{ n.phase }}
        </text>
        <text
          v-if="n.final || n.copies"
          :x="n.w - 6"
          y="-3"
          text-anchor="end"
          class="text-[9px] font-semibold uppercase"
          :class="
            n.copies
              ? 'fill-violet-700 dark:fill-violet-300'
              : 'fill-amber-700 dark:fill-amber-300'
          "
          data-testid="rule-badge"
        >
          {{
            [n.final ? 'final' : '', n.copies ? `×${n.copies}` : '']
              .filter(Boolean)
              .join(' ')
          }}
        </text>
      </g>
      <g>
        <text
          v-for="(e, i) in drawn.edges.filter((x) => x.label)"
          :key="`l${i}`"
          :x="e.labelX"
          :y="e.labelY"
          :text-anchor="e.anchor"
          paint-order="stroke"
          class="fill-current stroke-white text-[10px] dark:stroke-ccf-950"
          stroke-width="3"
          data-testid="edge-label"
        >
          <title>{{ arrowText(e.edge, Infinity) }}</title>
          <tspan>{{ e.label }}</tspan>
        </text>
      </g>
    </svg>
    <ul
      class="flex flex-wrap gap-x-4 gap-y-1 border-t border-ccf-200 px-3 py-2 text-[11px] text-ccf-600 dark:border-ccf-800 dark:text-ccf-400"
      data-testid="pipeline-legend"
    >
      <li
        v-for="item in legend"
        :key="item.text"
        class="flex items-center gap-1"
      >
        <svg
          v-if="item.rect || item.line"
          width="26"
          height="14"
          aria-hidden="true"
          class="shrink-0"
        >
          <rect
            v-if="item.rect"
            x="1"
            y="1"
            width="24"
            height="12"
            :rx="item.rect.rx"
            :class="item.rect.cls"
            :stroke-dasharray="item.rect.dash"
            stroke-width="1.2"
          />
          <rect
            v-if="item.inner"
            x="4"
            y="4"
            width="18"
            height="6"
            rx="1"
            fill="none"
            class="stroke-sky-400 dark:stroke-sky-500"
          />
          <line
            v-if="item.line"
            x1="1"
            y1="7"
            x2="25"
            y2="7"
            :class="item.line.cls"
            :stroke-dasharray="item.line.dash"
            stroke-width="1.4"
          />
        </svg>
        {{ item.text }}
      </li>
    </ul>
  </div>
</template>
