<script setup lang="ts">
import { computed, useId } from 'vue';
import { layout, NODE_H, type Pipeline, type PlacedNode } from './pipeline';

/**
 * A pipeline's flow as an SVG drawing: events (pills) → rules (boxes; final rules amber) →
 * TaskSpecs (double boxes) → outcomes on the edges → the next rules. Loops curve below. A rule
 * is a button: clicking it emits `select` with its name.
 */
const props = defineProps<{ pipeline: Pipeline }>();
const emit = defineEmits<{ select: [rule: string] }>();

const id = useId();
const drawn = computed(() => layout(props.pipeline));
const title = computed(() => `Flow of RuleSet ${props.pipeline.ruleSet}`);

function nodeClass(n: PlacedNode): string {
  switch (n.kind) {
    case 'event':
      return 'fill-ccf-100 stroke-ccf-400 dark:fill-ccf-800 dark:stroke-ccf-500';
    case 'taskspec':
      return 'fill-sky-50 stroke-sky-500 dark:fill-sky-950 dark:stroke-sky-400';
    default:
      return n.final
        ? 'fill-amber-50 stroke-amber-500 dark:fill-amber-950 dark:stroke-amber-400'
        : 'fill-white stroke-ccf-500 dark:fill-ccf-900 dark:stroke-ccf-400';
  }
}

/** A label cut to fit its box. */
function fit(text: string, max = 24): string {
  return text.length > max ? `${text.slice(0, max - 1)}…` : text;
}

function select(n: PlacedNode): void {
  if (n.kind === 'rule') emit('select', n.label);
}
</script>

<template>
  <div
    class="overflow-x-auto rounded-lg border border-ccf-200 dark:border-ccf-800"
  >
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
          :class="
            e.back
              ? 'stroke-amber-500 dark:stroke-amber-400'
              : 'stroke-ccf-400 dark:stroke-ccf-500'
          "
          :stroke-dasharray="e.kind === 'dispatch' ? '' : e.back ? '5 3' : ''"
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
        :class="n.kind === 'rule' ? 'cursor-pointer' : ''"
        :role="n.kind === 'rule' ? 'button' : undefined"
        :tabindex="n.kind === 'rule' ? 0 : undefined"
        :aria-label="n.kind === 'rule' ? `Rule ${n.label}` : undefined"
        @click="select(n)"
        @keydown.enter.prevent="select(n)"
        @keydown.space.prevent="select(n)"
      >
        <title>
          {{
            n.kind === 'taskspec'
              ? `TaskSpec ${n.label}`
              : n.kind === 'event'
                ? `Event ${n.label}`
                : `Rule ${n.label}${n.final ? ' (final)' : ''}`
          }}
        </title>
        <rect
          :width="n.w"
          :height="n.h"
          :rx="n.kind === 'event' ? NODE_H / 2 : 6"
          :class="nodeClass(n)"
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
          v-if="n.final"
          :x="n.w - 6"
          y="-3"
          text-anchor="end"
          class="fill-amber-700 text-[9px] font-semibold uppercase dark:fill-amber-300"
        >
          final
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
          <title>{{ e.label }}</title>
          <tspan>{{ fit(e.label, 30) }}</tspan>
        </text>
      </g>
    </svg>
  </div>
</template>
