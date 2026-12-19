<script setup lang="ts">
import {
  computed,
  nextTick,
  onBeforeUnmount,
  onMounted,
  ref,
  useId,
  watch,
} from 'vue';
import { RouterLink } from 'vue-router';
import { formatTime } from '@/components/shared/format';
import {
  firstView,
  fit as fitView,
  reveal,
  STEP,
  wheelFactor,
  zoomAt,
  type View,
} from './panzoom';
import {
  edgeCard,
  edgeKey,
  gateText,
  heatOpacity,
  layout,
  RECENT,
  runText,
  type GraphOverlay,
  type TaskSpecState,
  type Layout,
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
 * once after each TaskSpec. Real loops curve below. Another RuleSet's rules (`from`) and their
 * edges are grey and dotted, the RuleSet on hover. The gates are a line above the drawing; a
 * legend of what this drawing uses sits under it.
 *
 * The panel is the same size for every pipeline. It opens at the fit, or, when that would be
 * smaller than readable (FLOOR), at FLOOR from the left. Drag the background to pan, wheel or
 * pinch to zoom around the pointer, or use the toolbar (+, −, fit, actual size, and expand: the
 * panel fills the window until Escape). Hovering or focusing a node or an
 * arrow shows its card (text, selectable); on a rule, every box of that rule and the arrows
 * into them light up, so a rule drawn after each TaskSpec reads as one. Clicking a rule (or gate) emits `select` with its
 * name; a TaskSpec or a provider emits `open` with the catalog tab and the object.
 *
 * With an `overlay` (a work item's history on the pipeline), the rules, providers, gates and
 * arrows the item went through are violet, the latest strongest and older ones fainter; each
 * TaskSpec shows its latest task's state (blue and pulsing while active, red failed, green
 * completed with its outcome, grey cancelled) and its card lists the item's runs of it.
 * Clicking such a TaskSpec emits `latest` with its latest task and that task's latest run, not
 * `open`: the parent opens the run, so a redispatch's new run is the one opened.
 * It opens moved just enough to show where the item is (its active TaskSpec, else its latest
 * step). An overlay with `counts` (every work item on the pipeline, the Pipelines page) shades
 * the same way and draws each TaskSpec by its counts (`1 running · 4 done`) instead of a state;
 * clicking one opens it in the catalog. Without an overlay the drawing is the catalog's, unchanged.
 */
const props = defineProps<{ pipeline: Pipeline; overlay?: GraphOverlay }>();
const emit = defineEmits<{
  select: [rule: string];
  open: [tab: string, item: string];
  latest: [task: string, run: string | undefined];
}>();

const id = useId();
const drawn = computed(() => layout(props.pipeline));
// An aria-label, not an SVG <title>: a title is also a native tooltip, over the hover cards.
const title = computed(() => `Flow of RuleSet ${props.pipeline.ruleSet}`);

// Pan and zoom: the whole drawing moves; nothing is stored.
const viewport = ref<HTMLElement | null>(null);
const view = ref<View>({ x: 0, y: 0, k: 1 });
/** The viewport's height, whatever the drawing's: the same panel for every pipeline. */
const PANEL_H = 'min(70vh, 720px)';
const zoom = computed(() => `${Math.round(view.value.k * 100)}%`);
const size = () => ({
  w: viewport.value?.clientWidth ?? 0,
  h: viewport.value?.clientHeight ?? 0,
});
function fitToView(): void {
  const { w, h } = size();
  view.value = fitView(drawn.value.width, drawn.value.height, w, h);
}
function open(): void {
  const { w, h } = size();
  const v = firstView(drawn.value.width, drawn.value.height, w, h);
  const at = whereItIs();
  view.value = at ? reveal(v, at.x, at.w, w) : v;
}
/**
 * With an overlay, where the item is, for the first view to show: its active TaskSpec, else the
 * rightmost box of its latest step.
 */
function whereItIs(): PlacedNode | undefined {
  const o = props.overlay;
  if (!o) return undefined;
  const nodes = drawn.value.nodes;
  return (
    nodes.find((n) => boxOf(n)?.state === 'active') ??
    nodes.filter((n) => o.nodes[n.id] === 0).sort((a, b) => b.x - a.x)[0]
  );
}
onMounted(open);
watch(drawn, () => nextTick(open));

// Expanded: the panel fills the window, the view as it was; Escape closes it. The listener
// runs in the capture phase and stops the key, so a Dialog around the graph (the editor, the
// wizard) doesn't close too and lose its edits.
const expanded = ref(false);
function onKey(ev: KeyboardEvent): void {
  if (ev.key !== 'Escape' || !expanded.value) return;
  ev.stopPropagation();
  expanded.value = false;
}
onMounted(() => window.addEventListener('keydown', onKey, true));
onBeforeUnmount(() => window.removeEventListener('keydown', onKey, true));
function actualSize(): void {
  view.value = { x: 0, y: 0, k: 1 };
}
function zoomBy(factor: number): void {
  const { w, h } = size();
  view.value = zoomAt(view.value, factor, w / 2, h / 2);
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
  // Expanded, nothing is below the viewport: a card past its bottom edge moves up.
  if (expanded.value) void nextTick(keepInside);
}
const cardEl = ref<HTMLElement | null>(null);
function keepInside(): void {
  const vh = viewport.value?.clientHeight ?? 0;
  const h = cardEl.value?.offsetHeight ?? 0;
  if (card.value && vh > 0 && card.value.top + h > vh)
    card.value = { ...card.value, top: Math.max(0, vh - h) };
}
function showNode(n: PlacedNode): void {
  const c = nodeCard(props.pipeline, n);
  const st = n.kind === 'taskspec' ? stateOf(n) : undefined;
  if (st)
    c.rows.push(
      {
        label: 'This item',
        text: st.outcome ? `${st.label}: ${st.outcome}` : st.label,
      },
      {
        label: 'Click',
        text: st.run ? 'latest run' : 'no run yet: its LLM task',
      },
    );
  const counts = !st && boxOf(n);
  // Running and queued are as of now; done, failed and cancelled ended in the window.
  if (counts)
    c.rows.push(
      { label: "Items' latest tasks", text: counts.text },
      {
        label: 'Counted',
        text: 'running and queued now; the rest ended in the window',
      },
    );
  show(n.id, st ? { ...c, runs: st.runs } : c, n.x + n.w, n.y);
}
function showEdge(e: PlacedEdge, i: number): void {
  show(`e${i}`, edgeCard(props.pipeline, e), e.labelX, e.labelY);
}
/** The rule whose card is open: all its boxes and the arrows into them are lit. */
const hot = computed(() => {
  const k = card.value?.key;
  return k?.startsWith('rule:') ? nodeOf(k) : undefined;
});
function lit(id: string): boolean {
  return !!hot.value && nodeOf(id) === hot.value;
}
function hideSoon(): void {
  clearTimeout(hideTimer);
  hideTimer = setTimeout(() => (card.value = null), 150);
}
function keep(): void {
  clearTimeout(hideTimer);
}

/** The overlay's heat of a node or an edge key: a recency rank, or none when never taken. */
function heatOf(key: string): number | undefined {
  return props.overlay
    ? (props.overlay.nodes[key] ?? props.overlay.edges[key])
    : undefined;
}
function stateOf(n: PlacedNode): TaskSpecState | undefined {
  return props.overlay?.taskSpecs[parseNode(n.id)[1]];
}
/** How a TaskSpec box is drawn: one item's latest task's state, or many items' counts. */
function boxOf(
  n: PlacedNode,
): { state: TaskSpecState['state']; text: string } | undefined {
  if (n.kind !== 'taskspec') return undefined;
  const st = stateOf(n);
  if (st) return { state: st.state, text: stateText(st) };
  return props.overlay?.counts?.[parseNode(n.id)[1]];
}
/** The heat's hue; its strength is an opacity (heatOpacity). */
const HEAT =
  'fill-violet-500 stroke-violet-600 dark:fill-violet-400 dark:stroke-violet-300';
const HEAT_EDGE = 'stroke-violet-600 dark:stroke-violet-300';
/** A TaskSpec box by its latest task's state. */
const STATE: Record<
  TaskSpecState['state'],
  { box: string; inner: string; text: string }
> = {
  active: {
    box: 'fill-blue-100 stroke-blue-600 dark:fill-blue-950 dark:stroke-blue-400',
    inner: 'stroke-blue-400 dark:stroke-blue-500',
    text: 'fill-blue-700 dark:fill-blue-300',
  },
  failed: {
    box: 'fill-red-100 stroke-red-600 dark:fill-red-950 dark:stroke-red-400',
    inner: 'stroke-red-400 dark:stroke-red-500',
    text: 'fill-red-700 dark:fill-red-300',
  },
  completed: {
    box: 'fill-emerald-100 stroke-emerald-600 dark:fill-emerald-950 dark:stroke-emerald-400',
    inner: 'stroke-emerald-400 dark:stroke-emerald-500',
    text: 'fill-emerald-700 dark:fill-emerald-300',
  },
  cancelled: {
    box: 'fill-gray-200 stroke-gray-500 dark:fill-gray-800 dark:stroke-gray-500',
    inner: 'stroke-gray-400 dark:stroke-gray-600',
    text: 'fill-gray-600 dark:fill-gray-400',
  },
};
/** The text over a TaskSpec with a state: `running`, `completed: fixed`. */
function stateText(st: TaskSpecState): string {
  return st.outcome ? `${st.label}: ${st.outcome}` : st.label;
}
/** The edges in drawing order: with an overlay, the taken ones last (latest on top). */
const edgeOrder = computed(() => {
  const all = drawn.value.edges.map((e, i) => ({ e, i }));
  if (!props.overlay) return all;
  const rank = (e: PlacedEdge) => heatOf(edgeKey(e)) ?? RECENT + 1;
  return all.sort((a, b) => rank(b.e) - rank(a.e) || a.i - b.i);
});

function nodeClass(n: PlacedNode): string {
  const st = boxOf(n);
  if (st) return STATE[st.state].box;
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
      return 'fill-white stroke-ccf-500 dark:fill-ccf-900 dark:stroke-ccf-400';
  }
}

function edgeClass(e: PlacedEdge): string {
  if (lit(e.to)) return LIT;
  if (heatOf(edgeKey(e)) !== undefined) return HEAT_EDGE;
  if (e.back) return 'stroke-amber-500 dark:stroke-amber-400';
  // With an overlay, what the item never took steps back.
  if (e.applied || props.overlay) return 'stroke-ccf-300 dark:stroke-ccf-600';
  return 'stroke-ccf-400 dark:stroke-ccf-500';
}
function edgeWidth(e: PlacedEdge): number {
  if (lit(e.to)) return 2.2;
  const h = heatOf(edgeKey(e));
  return h === undefined ? 1.4 : 1.4 + 1.8 * heatOpacity(h);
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

/** The stroke of what a hovered rule lights up: its boxes' ring and the arrows into them. */
const LIT = 'stroke-fuchsia-500 dark:stroke-fuchsia-400';

/** A label cut to fit its box. */
function fit(text: string, max = 24): string {
  return text.length > max ? `${text.slice(0, max - 1)}…` : text;
}

/** The legend: what each shape, colour and line means, for those this drawing has. */
const LEGEND: {
  text: string;
  shown: (d: Layout) => boolean;
  rect?: { rx: number; cls: string; dash?: string };
  inner?: boolean;
  line?: { cls: string; dash?: string };
}[] = [
  {
    text: 'provider: its events start rules',
    shown: (d) => d.nodes.some((n) => n.kind === 'provider'),
    rect: {
      rx: 6,
      cls: 'fill-ccf-100 stroke-ccf-400 dark:fill-ccf-800 dark:stroke-ccf-500',
    },
  },
  {
    text: 'rule',
    shown: (d) => d.nodes.some((n) => n.kind === 'rule' && !n.from && !n.final),
    rect: {
      rx: 3,
      cls: 'fill-white stroke-ccf-500 dark:fill-ccf-900 dark:stroke-ccf-400',
    },
  },
  {
    text: 'final rule: stops the rules after it',
    shown: (d) => d.nodes.some((n) => n.final),
    rect: {
      rx: 3,
      cls: 'fill-amber-50 stroke-amber-500 dark:fill-amber-950 dark:stroke-amber-400',
    },
  },
  {
    text: 'GATE, RECORD, ACT, NOTIFY over a rule: its phase, the order rules run in',
    shown: (d) => d.nodes.some((n) => n.phase),
  },
  {
    text: 'TaskSpec',
    shown: (d) => d.nodes.some((n) => n.kind === 'taskspec'),
    rect: {
      rx: 3,
      cls: 'fill-sky-50 stroke-sky-500 dark:fill-sky-950 dark:stroke-sky-400',
    },
    inner: true,
  },
  {
    text: 'events on the arrow; from a TaskSpec: completed (with outcomes) or failed',
    shown: (d) => d.edges.length > 0,
    line: { cls: 'stroke-ccf-400 dark:stroke-ccf-500' },
  },
  {
    text: 'a loop: the rule dispatches a TaskSpec before it',
    shown: (d) => d.edges.some((e) => e.back),
    line: { cls: 'stroke-amber-500 dark:stroke-amber-400', dash: '5 3' },
  },
  {
    text: "hover a rule to see every place it's drawn",
    shown: (d) => d.nodes.some((n) => n.copies),
  },
  {
    text: "to or from another RuleSet's rule",
    shown: (d) => d.edges.some((e) => e.applied),
    line: { cls: 'stroke-ccf-300 dark:stroke-ccf-600', dash: '2 3' },
  },
  {
    text: 'applied from another RuleSet (hover: which)',
    shown: (d) => d.nodes.some((n) => n.from),
    rect: {
      rx: 3,
      cls: 'fill-gray-50 stroke-ccf-300 dark:fill-ccf-950 dark:stroke-ccf-600',
      dash: '3 2',
    },
  },
];
const legend = computed(() => LEGEND.filter((l) => l.shown(drawn.value)));

/** The overlay's legend: the shades, then the TaskSpec states the drawing has. */
const overlayLegend = computed(() => {
  const o = props.overlay;
  if (!o) return { heat: false, states: [] as TaskSpecState['state'][] };
  const states = new Set(
    [...Object.values(o.taskSpecs), ...Object.values(o.counts ?? {})].map(
      (s) => s.state,
    ),
  );
  return {
    heat:
      Object.keys(o.nodes).length + Object.keys(o.edges).length > 0 ||
      Object.keys(o.gates).length > 0,
    states: (['active', 'failed', 'completed', 'cancelled'] as const).filter(
      (s) => states.has(s),
    ),
  };
});
const STATE_TEXT: Record<TaskSpecState['state'], string> = {
  active: 'TaskSpec in progress: running, queued or pending',
  failed: 'TaskSpec failed',
  completed: 'TaskSpec completed (its outcome above it)',
  cancelled: 'TaskSpec cancelled',
};
/** The same colours on many items' counts (countsOf): what each says of the items' latest tasks. */
const COUNTS_TEXT: Record<TaskSpecState['state'], string> = {
  active:
    "TaskSpec: counts of the items' latest tasks; blue while any is in flight",
  failed:
    "TaskSpec: counts of the items' latest tasks; red if any failed, none in flight",
  completed:
    "TaskSpec: counts of the items' latest tasks; green when none is in flight or failed",
  cancelled:
    "TaskSpec: counts of the items' latest tasks; grey when all were cancelled",
};

/**
 * A click (or Enter) on a node: a rule's name; a TaskSpec the overlay has a task of, its latest
 * task and run; else its catalog tab and object.
 */
function select(n: PlacedNode): void {
  const [, name] = parseNode(nodeOf(n.id));
  const st = n.kind === 'taskspec' ? stateOf(n) : undefined;
  if (n.kind === 'rule') emit('select', name);
  else if (st) emit('latest', st.task, st.run);
  else if (n.kind === 'taskspec') emit('open', 'taskspecs', name);
  else {
    const pv = props.pipeline.providers?.find((x) => x.type === name);
    if (pv?.names[0]) emit('open', 'providers', pv.names[0]);
  }
}

const gates = computed(() => props.pipeline.gates ?? []);
</script>

<template>
  <div
    :class="
      expanded
        ? 'fixed inset-0 z-50 flex flex-col bg-white dark:bg-ccf-950'
        : 'rounded-lg border border-ccf-200 dark:border-ccf-800'
    "
    :data-testid="expanded ? 'pipeline-expanded' : undefined"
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
        <span
          v-if="overlay?.gates[g.name] !== undefined"
          class="ms-2 font-semibold text-violet-700 dark:text-violet-300"
          :style="{ opacity: heatOpacity(overlay.gates[g.name]!) }"
          data-testid="gate-fired"
          >{{
            overlay.gates[g.name] === 0
              ? 'held the item on its latest event'
              : 'held the item'
          }}</span
        >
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
      <button
        type="button"
        class="min-w-7 rounded border border-ccf-300 bg-white px-1.5 py-0.5 text-ccf-700 dark:border-ccf-600 dark:bg-ccf-900 dark:text-ccf-200"
        :aria-label="expanded ? 'Close the full-window view' : 'Expand'"
        :aria-pressed="expanded"
        data-testid="pipeline-expand"
        @click="expanded = !expanded"
      >
        {{ expanded ? 'Close (Esc)' : 'Expand' }}
      </button>
    </div>
    <!-- The card sits outside the clipped viewport, so it can overhang it. -->
    <div :class="expanded ? 'relative min-h-0 flex-1' : 'relative'">
      <div
        ref="viewport"
        class="relative h-full overflow-hidden"
        :style="expanded ? undefined : { height: PANEL_H }"
        data-testid="pipeline-viewport"
      >
        <svg
          width="100%"
          height="100%"
          role="group"
          :aria-label="title"
          class="cursor-grab touch-none text-ccf-700 select-none active:cursor-grabbing dark:text-ccf-300"
          data-testid="pipeline-graph"
          @pointerdown="onPointerDown"
          @pointermove="onPointerMove"
          @pointerup="onPointerUp"
          @pointercancel="onPointerUp"
          @wheel.prevent="onWheel"
        >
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
            <marker
              v-if="overlay"
              :id="`${id}-arrow-heat`"
              viewBox="0 0 10 10"
              refX="9"
              refY="5"
              markerWidth="5"
              markerHeight="5"
              orient="auto-start-reverse"
            >
              <path
                d="M0,0 L10,5 L0,10 z"
                class="fill-violet-600 dark:fill-violet-300"
              />
            </marker>
          </defs>
          <g
            :transform="`translate(${view.x},${view.y}) scale(${view.k})`"
            data-testid="pipeline-canvas"
          >
            <g fill="none">
              <path
                v-for="{ e, i } in edgeOrder"
                :key="`e${i}`"
                :d="e.path"
                :class="edgeClass(e)"
                :stroke-dasharray="edgeDash(e)"
                :stroke-width="edgeWidth(e)"
                :stroke-opacity="
                  heatOf(edgeKey(e)) === undefined || lit(e.to)
                    ? undefined
                    : Math.max(0.3, heatOpacity(heatOf(edgeKey(e))!))
                "
                :marker-end="
                  heatOf(edgeKey(e)) === undefined || lit(e.to)
                    ? `url(#${id}-arrow)`
                    : `url(#${id}-arrow-heat)`
                "
                :data-edge="`${e.from} -> ${e.to}`"
                :data-heat="heatOf(edgeKey(e))"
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
                lit(n.id) ? 'is-lit' : '',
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
                v-if="lit(n.id)"
                x="-4"
                y="-4"
                :width="n.w + 8"
                :height="n.h + 8"
                rx="9"
                fill="none"
                :class="LIT"
                stroke-width="2"
                data-testid="rule-lit"
              />
              <rect
                :width="n.w"
                :height="n.h"
                :rx="n.kind === 'provider' ? NODE_H / 2 : 6"
                :class="nodeClass(n)"
                :stroke-dasharray="n.from ? '3 2' : undefined"
                :stroke-width="card?.key === n.id ? 2.4 : 1.4"
              />
              <rect
                v-if="heatOf(n.id) !== undefined"
                :width="n.w"
                :height="n.h"
                :rx="n.kind === 'provider' ? NODE_H / 2 : 6"
                :class="HEAT"
                :fill-opacity="0.3 * heatOpacity(heatOf(n.id)!)"
                :stroke-opacity="Math.max(0.3, heatOpacity(heatOf(n.id)!))"
                :stroke-width="1.4 + 1.6 * heatOpacity(heatOf(n.id)!)"
                :data-heat="heatOf(n.id)"
                data-testid="node-heat"
              />
              <rect
                v-if="boxOf(n)?.state === 'active'"
                x="-4"
                y="-4"
                :width="n.w + 8"
                :height="n.h + 8"
                rx="9"
                fill="none"
                class="stroke-blue-500 motion-safe:animate-pulse dark:stroke-blue-400"
                stroke-width="2"
                data-testid="taskspec-active"
              />
              <rect
                v-if="n.kind === 'taskspec'"
                x="4"
                y="4"
                :width="n.w - 8"
                :height="n.h - 8"
                rx="4"
                fill="none"
                :class="
                  boxOf(n)
                    ? STATE[boxOf(n)!.state].inner
                    : 'stroke-sky-400 dark:stroke-sky-500'
                "
              />
              <text
                v-if="boxOf(n)"
                x="6"
                y="-3"
                :class="STATE[boxOf(n)!.state].text"
                class="text-[9px] font-semibold uppercase"
                :data-state="boxOf(n)!.state"
                data-testid="taskspec-state"
              >
                {{ fit(boxOf(n)!.text, stateOf(n) ? 30 : 40) }}
              </text>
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
                v-if="n.final"
                :x="n.w - 6"
                y="-3"
                text-anchor="end"
                class="fill-amber-700 text-[9px] font-semibold uppercase dark:fill-amber-300"
                data-testid="rule-badge"
              >
                final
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
        ref="cardEl"
        role="tooltip"
        class="absolute z-20 max-w-md rounded-lg border border-ccf-300 bg-white p-3 text-xs shadow-lg select-text dark:border-ccf-600 dark:bg-ccf-900"
        :class="expanded ? 'max-h-full overflow-y-auto' : ''"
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
        <template v-if="card.runs?.length">
          <p class="mt-2 mb-1 text-ccf-600 dark:text-ccf-400">
            Runs on this item, newest first
          </p>
          <ul class="flex flex-col gap-0.5" data-testid="pipeline-card-runs">
            <li v-for="r in card.runs" :key="r.name">
              <RouterLink
                :to="{ name: 'run', params: { id: r.name } }"
                class="text-ccf-700 underline dark:text-ccf-200"
                >{{ formatTime(r.startedAt) || r.name }}</RouterLink
              >
              · {{ runText(r) }}
            </li>
          </ul>
        </template>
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
      <li
        v-if="overlayLegend.heat"
        class="flex items-center gap-1"
        data-testid="legend-heat"
      >
        <svg width="62" height="14" aria-hidden="true" class="shrink-0">
          <rect
            v-for="k in RECENT + 1"
            :key="k"
            :x="1 + (k - 1) * 10"
            y="1"
            width="9"
            height="12"
            rx="2"
            :class="HEAT"
            :fill-opacity="0.3 * heatOpacity(k - 1) + 0.1"
            :stroke-opacity="Math.max(0.3, heatOpacity(k - 1))"
          />
        </svg>
        <template v-if="overlay?.counts"
          >what the work items went through: the pipeline's latest event
          strongest, then the {{ RECENT - 1 }} before, then the rest of the
          window; grey not in the window</template
        >
        <template v-else
          >what the item went through: its latest event strongest, then the
          {{ RECENT - 1 }} before, then anything older; grey never</template
        >
      </li>
      <li
        v-for="st in overlayLegend.states"
        :key="st"
        class="flex items-center gap-1"
        :data-testid="`legend-state-${st}`"
      >
        <svg width="26" height="14" aria-hidden="true" class="shrink-0">
          <rect
            x="1"
            y="1"
            width="24"
            height="12"
            rx="3"
            :class="STATE[st].box"
            stroke-width="1.2"
          />
        </svg>
        {{ (overlay?.counts ? COUNTS_TEXT : STATE_TEXT)[st] }}
      </li>
    </ul>
  </div>
</template>
