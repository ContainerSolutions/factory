<script setup lang="ts">
import { computed, nextTick, onMounted, ref, useId, watch } from 'vue';
import {
  fit as fitView,
  STEP,
  wheelFactor,
  zoomAt,
  type View,
} from './panzoom';
import {
  edgeCard,
  gateText,
  layout,
  NODE_H,
  nodeCard,
  nodeOf,
  parseNode,
  type Card,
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
 * line above the drawing, a legend sits under it.
 *
 * Drag the background to pan, wheel or pinch to zoom around the pointer, or use the toolbar
 * (+, −, fit, actual size); the drawing fits on first render. Hovering or focusing a node or an
 * arrow shows its card (text, selectable). Clicking a rule (or gate) emits `select` with its
 * name; a TaskSpec or a provider emits `open` with the catalog tab and the object.
 */
const props = defineProps<{ pipeline: Pipeline }>();
const emit = defineEmits<{
  select: [rule: string];
  open: [tab: string, item: string];
}>();

const id = useId();
const drawn = computed(() => layout(props.pipeline));
const title = computed(() => `Flow of RuleSet ${props.pipeline.ruleSet}`);

// Pan and zoom: the whole drawing moves; nothing is stored.
const viewport = ref<HTMLElement | null>(null);
const view = ref<View>({ x: 0, y: 0, k: 1 });
/** The tallest the viewport gets; a drawing that fits by its width gets a shorter one. */
const MAX_H = 620;
const fitScale = ref(1);
const viewH = computed(() =>
  Math.min(Math.max(drawn.value.height * fitScale.value + 8, 160), MAX_H),
);
const zoom = computed(() => `${Math.round(view.value.k * 100)}%`);
function fitToView(): void {
  const el = viewport.value;
  view.value = fitView(
    drawn.value.width,
    drawn.value.height,
    el?.clientWidth ?? 0,
    MAX_H,
  );
  fitScale.value = view.value.k;
}
onMounted(fitToView);
watch(drawn, () => nextTick(fitToView));
function actualSize(): void {
  view.value = { x: 0, y: 0, k: 1 };
}
function zoomBy(factor: number): void {
  const el = viewport.value;
  view.value = zoomAt(
    view.value,
    factor,
    (el?.clientWidth ?? 0) / 2,
    viewH.value / 2,
  );
}
function onWheel(ev: WheelEvent): void {
  const r = viewport.value!.getBoundingClientRect();
  view.value = zoomAt(
    view.value,
    wheelFactor(ev.deltaY),
    ev.clientX - r.left,
    ev.clientY - r.top,
  );
}
let drag: { x: number; y: number; view: View } | null = null;
function onPointerDown(ev: PointerEvent): void {
  // Only the background pans: a node or an arrow keeps its click and hover.
  if (
    (ev.target as Element).closest(
      '[data-node],[data-edge-hit],[data-edge-label]',
    )
  )
    return;
  drag = { x: ev.clientX, y: ev.clientY, view: view.value };
  (ev.currentTarget as Element).setPointerCapture?.(ev.pointerId);
}
function onPointerMove(ev: PointerEvent): void {
  if (!drag) return;
  view.value = {
    ...drag.view,
    x: drag.view.x + ev.clientX - drag.x,
    y: drag.view.y + ev.clientY - drag.y,
  };
}
function onPointerUp(): void {
  drag = null;
}

// Hover cards: one at a time, next to what it is about, kept open while the pointer is on it.
const card = ref<(Card & { left: number; top: number; key: string }) | null>(
  null,
);
const cardId = `${id}-card`;
let hideTimer: ReturnType<typeof setTimeout> | undefined;
function show(key: string, c: Card, x: number, y: number): void {
  clearTimeout(hideTimer);
  const v = view.value;
  // Inside the viewport: a card past its right edge moves left.
  const vw = viewport.value?.clientWidth || Infinity;
  const left = Math.max(0, Math.min(v.x + x * v.k + 8, vw - 340));
  card.value = { ...c, key, left, top: Math.max(0, v.y + y * v.k) };
}
function showNode(n: PlacedNode): void {
  show(n.id, nodeCard(props.pipeline, n), n.x + n.w, n.y);
}
function showEdge(e: PlacedEdge, i: number): void {
  show(`e${i}`, edgeCard(props.pipeline, e), e.labelX, e.labelY);
}
function hideSoon(): void {
  clearTimeout(hideTimer);
  hideTimer = setTimeout(() => (card.value = null), 150);
}
function keep(): void {
  clearTimeout(hideTimer);
}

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

/** A click (or Enter) on a node: a rule's name, else its catalog tab and object. */
function select(n: PlacedNode): void {
  const [, name] = parseNode(nodeOf(n.id));
  if (n.kind === 'rule') emit('select', name);
  else if (n.kind === 'taskspec') emit('open', 'taskspecs', name);
  else {
    const pv = props.pipeline.providers?.find((x) => x.type === name);
    if (pv?.names[0]) emit('open', 'providers', pv.names[0]);
  }
}

const gates = computed(() => props.pipeline.gates ?? []);
</script>

<template>
  <div class="rounded-lg border border-ccf-200 dark:border-ccf-800">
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
    <div
      role="toolbar"
      aria-label="Zoom"
      class="flex items-center justify-end gap-1 border-b border-ccf-200 px-3 py-1 text-xs dark:border-ccf-800"
      data-testid="pipeline-zoom"
    >
      <span class="me-1 text-ccf-600 dark:text-ccf-400" aria-live="polite">{{
        zoom
      }}</span>
      <button
        v-for="b in [
          { label: '+', aria: 'Zoom in', act: () => zoomBy(STEP) },
          { label: '−', aria: 'Zoom out', act: () => zoomBy(1 / STEP) },
          { label: 'Fit', aria: 'Fit the drawing', act: fitToView },
          { label: '1:1', aria: 'Actual size', act: actualSize },
        ]"
        :key="b.label"
        type="button"
        class="min-w-7 rounded border border-ccf-300 bg-white px-1.5 py-0.5 text-ccf-700 dark:border-ccf-600 dark:bg-ccf-900 dark:text-ccf-200"
        :aria-label="b.aria"
        :data-testid="`zoom-${b.aria.split(' ').pop()!.toLowerCase()}`"
        @click="b.act()"
      >
        {{ b.label }}
      </button>
    </div>
    <!-- The card sits outside the clipped viewport, so it can overhang it. -->
    <div class="relative">
      <div
        ref="viewport"
        class="relative overflow-hidden"
        :style="{ height: `${viewH}px` }"
      >
        <svg
          width="100%"
          :height="viewH"
          role="group"
          :aria-labelledby="`${id}-title`"
          class="cursor-grab touch-none text-ccf-700 select-none active:cursor-grabbing dark:text-ccf-300"
          data-testid="pipeline-graph"
          @pointerdown="onPointerDown"
          @pointermove="onPointerMove"
          @pointerup="onPointerUp"
          @pointercancel="onPointerUp"
          @wheel.prevent="onWheel"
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
          <g
            :transform="`translate(${view.x},${view.y}) scale(${view.k})`"
            data-testid="pipeline-canvas"
          >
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
              <!-- A wider, invisible stroke to hover or focus an arrow by. -->
              <path
                v-for="(e, i) in drawn.edges"
                :key="`h${i}`"
                :d="e.path"
                stroke="transparent"
                stroke-width="10"
                class="cursor-help focus:outline-none"
                :class="card?.key === `e${i}` ? 'stroke-ccf-300/40' : ''"
                tabindex="0"
                :aria-label="`${e.from} to ${e.to}${e.label ? `: ${e.label}` : ''}`"
                :aria-describedby="card?.key === `e${i}` ? cardId : undefined"
                :data-edge-hit="`${e.from} -> ${e.to}`"
                @mouseenter="showEdge(e, i)"
                @mouseleave="hideSoon"
                @focus="showEdge(e, i)"
                @blur="hideSoon"
                @keydown.esc="card = null"
              />
            </g>
            <g
              v-for="n in drawn.nodes"
              :key="n.id"
              :transform="`translate(${n.x},${n.y})`"
              :data-node="n.id"
              :data-from="n.from"
              :class="[
                'cursor-pointer focus:outline-none',
                n.from ? 'text-ccf-500 dark:text-ccf-400' : '',
              ]"
              role="button"
              tabindex="0"
              :aria-label="nodeTitle(n)"
              :aria-describedby="card?.key === n.id ? cardId : undefined"
              @click="select(n)"
              @keydown.enter.prevent="select(n)"
              @keydown.space.prevent="select(n)"
              @keydown.esc="card = null"
              @mouseenter="showNode(n)"
              @mouseleave="hideSoon"
              @focus="showNode(n)"
              @blur="hideSoon"
            >
              <rect
                :width="n.w"
                :height="n.h"
                :rx="n.kind === 'provider' ? NODE_H / 2 : 6"
                :class="nodeClass(n)"
                :stroke-dasharray="n.from ? '3 2' : undefined"
                :stroke-width="card?.key === n.id ? 2.4 : 1.4"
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
              <template v-for="(e, i) in drawn.edges" :key="`l${i}`">
                <!-- The arrow's text shows its card too, as its line does. -->
                <text
                  v-if="e.label"
                  :x="e.labelX"
                  :y="e.labelY"
                  :text-anchor="e.anchor"
                  paint-order="stroke"
                  class="cursor-default fill-current stroke-white text-[10px] dark:stroke-ccf-950"
                  stroke-width="3"
                  data-testid="edge-label"
                  :data-edge-label="`${e.from} -> ${e.to}`"
                  @mouseenter="showEdge(e, i)"
                  @mouseleave="hideSoon"
                >
                  <tspan>{{ e.label }}</tspan>
                </text>
              </template>
            </g>
          </g>
        </svg>
      </div>
      <div
        v-if="card"
        :id="cardId"
        role="tooltip"
        class="absolute z-20 max-w-md rounded-lg border border-ccf-300 bg-white p-3 text-xs shadow-lg select-text dark:border-ccf-600 dark:bg-ccf-900"
        :style="{ left: `${card.left}px`, top: `${card.top}px` }"
        data-testid="pipeline-card"
        @mouseenter="keep"
        @mouseleave="hideSoon"
      >
        <p class="mb-1 font-mono font-semibold">{{ card.title }}</p>
        <dl class="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1">
          <template v-for="r in card.rows" :key="r.label">
            <dt class="text-ccf-600 dark:text-ccf-400">{{ r.label }}</dt>
            <dd
              class="break-words whitespace-pre-wrap"
              :class="r.code ? 'font-mono' : ''"
            >
              {{ r.text }}
            </dd>
          </template>
        </dl>
      </div>
    </div>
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
