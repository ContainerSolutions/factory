import type { Schemas } from '@/api/client';

export type Pipeline = Schemas['CatalogPipeline'];
type Edge = Schemas['PipelineEdge'];

export type NodeKind = 'event' | 'rule' | 'taskspec';

/** A node of the flow, placed: `x`, `y` are its top-left corner. */
export interface PlacedNode {
  id: string;
  kind: NodeKind;
  label: string;
  /** A final rule (a gate stops every rule after it). */
  final: boolean;
  /** Another RuleSet's rule, applied to this pipeline's work items: that RuleSet. */
  from?: string;
  /** A rule's phase (gate, record, act, notify). */
  phase?: string;
  layer: number;
  x: number;
  y: number;
  w: number;
  h: number;
}

/** An edge, drawn: an SVG path and where its label goes. */
export interface PlacedEdge {
  from: string;
  to: string;
  kind: Edge['kind'];
  label: string;
  path: string;
  labelX: number;
  labelY: number;
  /** It runs backwards (to an earlier layer, or to itself): a loop in the pipeline. */
  back: boolean;
  /** How the label sits on (labelX, labelY): SVG text-anchor. */
  anchor: 'start' | 'middle' | 'end';
  /** It leads to or from another RuleSet's rule (drawn grey). */
  applied: boolean;
}

export interface Layout {
  nodes: PlacedNode[];
  edges: PlacedEdge[];
  width: number;
  height: number;
}

export const NODE_W = 168;
export const NODE_H = 36;
const COL_GAP = 168;
const ROW_GAP = 22;
const PAD = 16;
/** How far an edge within a layer bulges out to the right. */
const ARC = 40;

/** The kind and name of a node id: `rule:build-single` → ['rule', 'build-single']. */
export function parseNode(id: string): [NodeKind, string] {
  const i = id.indexOf(':');
  return [id.slice(0, i) as NodeKind, id.slice(i + 1)];
}

/** What a trigger edge's label adds to its event node: nothing when it only names the event. */
export function edgeLabel(e: Edge): string {
  if (e.kind === 'dispatch') return '';
  if (e.kind === 'trigger' && e.from === `event:${e.label}`) return '';
  return e.label;
}

/**
 * Lays a pipeline out in layers, left to right: events first, then each node one layer after the
 * nearest node that leads to it (a breadth-first walk, so loops don't stretch the drawing); a
 * node no event reaches starts again from the second layer. Events keep their listed order;
 * each later layer follows the rows of what leads to it, ties in evaluation order (rules, then
 * TaskSpecs). The nodes come back in that listed order.
 */
export function layout(p: Pipeline): Layout {
  const nodes = new Map<string, PlacedNode>();
  const add = (
    id: string,
    kind: NodeKind,
    label: string,
    final = false,
    from?: string,
    phase?: string,
  ) => {
    if (!nodes.has(id))
      nodes.set(id, {
        id,
        kind,
        label,
        final,
        from,
        phase,
        layer: -1,
        x: 0,
        y: 0,
        w: NODE_W,
        h: NODE_H,
      });
  };
  for (const e of p.events)
    add(`event:${e}`, 'event', e === '*' ? 'any event' : e);
  for (const r of p.rules)
    add(`rule:${r.name}`, 'rule', r.name, r.final, r.from, r.phase);
  for (const t of p.taskSpecs) add(`taskspec:${t.name}`, 'taskspec', t.name);
  for (const e of p.edges) {
    for (const id of [e.from, e.to]) {
      const [kind, name] = parseNode(id);
      add(id, kind, name);
    }
  }

  const out = new Map<string, string[]>();
  for (const e of p.edges) out.set(e.from, [...(out.get(e.from) ?? []), e.to]);
  const walk = (start: PlacedNode[]) => {
    const queue = [...start];
    while (queue.length) {
      const n = queue.shift()!;
      for (const id of out.get(n.id) ?? []) {
        const m = nodes.get(id)!;
        if (m.layer < 0) {
          m.layer = n.layer + 1;
          queue.push(m);
        }
      }
    }
  };
  const events = [...nodes.values()].filter((n) => n.kind === 'event');
  for (const n of events) n.layer = 0;
  walk(events);
  // What no event reaches: first the nodes nothing leads to (another RuleSet's dispatch, a
  // run of any TaskSpec), then what is left of a loop.
  const led = new Set(p.edges.map((e) => e.to));
  const unreached = () => [...nodes.values()].filter((n) => n.layer < 0);
  for (const n of unreached().filter((n) => !led.has(n.id))) n.layer = 1;
  walk([...nodes.values()].filter((n) => n.layer === 1));
  for (const n of unreached()) {
    if (n.layer >= 0) continue;
    n.layer = 1;
    walk([n]);
  }

  const layers: PlacedNode[][] = [];
  const order = [...nodes.values()];
  for (const n of order) (layers[n.layer] ??= []).push(n);
  // Fewer crossings: each layer after the first sorted by the mean row of what leads to it
  // (a node nothing earlier leads to keeps its place after them).
  const into = new Map<string, string[]>();
  for (const e of p.edges) into.set(e.to, [...(into.get(e.to) ?? []), e.from]);
  const row = new Map<string, number>();
  layers.forEach((layer, i) => {
    if (i > 0) {
      const rank = (n: PlacedNode) => {
        const from = (into.get(n.id) ?? [])
          .map((id) => row.get(id))
          .filter((r): r is number => r !== undefined);
        return from.length
          ? from.reduce((a, b) => a + b, 0) / from.length
          : Infinity;
      };
      const ranked = layer.map((n, j) => ({ n, r: rank(n), j }));
      ranked.sort((a, b) => a.r - b.r || a.j - b.j);
      layer.splice(0, layer.length, ...ranked.map((x) => x.n));
    }
    layer.forEach((n, j) => row.set(n.id, j));
  });
  let height = 0;
  layers.forEach((layer, i) => {
    layer.forEach((n, j) => {
      n.x = PAD + i * (NODE_W + COL_GAP);
      n.y = PAD + j * (NODE_H + ROW_GAP);
    });
    height = Math.max(
      height,
      PAD * 2 + layer.length * (NODE_H + ROW_GAP) - ROW_GAP,
    );
  });
  // Room on the right for an arc within the last layer.
  const width = PAD * 2 + layers.length * (NODE_W + COL_GAP) - COL_GAP + ARC;

  // Labels of edges that meet at one target stack up rather than overprint.
  const stacked = new Map<string, number>();
  const edges = p.edges.map((e): PlacedEdge => {
    const a = nodes.get(e.from)!;
    const b = nodes.get(e.to)!;
    const back = b.layer < a.layer || a === b;
    const placed = {
      from: e.from,
      to: e.to,
      kind: e.kind,
      label: edgeLabel(e),
      back,
      applied: !!(a.from || b.from),
    };
    if (b.layer > a.layer) {
      const x1 = a.x + a.w;
      const y1 = a.y + a.h / 2;
      const x2 = b.x;
      const y2 = b.y + b.h / 2;
      const dx = (x2 - x1) / 2;
      const k = stacked.get(e.to) ?? 0;
      if (placed.label) stacked.set(e.to, k + 1);
      // The label just before the arrowhead, above the line: clear of the crossings mid-gap.
      return {
        ...placed,
        path: `M${x1},${y1} C${x1 + dx},${y1} ${x2 - dx},${y2} ${x2},${y2}`,
        labelX: x2 - 8,
        labelY: y2 - 6 - k * 11,
        anchor: 'end',
      };
    }
    if (!back) {
      // Within a layer: an arc out of the right of the source into the right of the target.
      const x = a.x + a.w;
      const y1 = a.y + a.h / 2;
      const y2 = b.y + b.h / 2;
      return {
        ...placed,
        path: `M${x},${y1} C${x + ARC},${y1} ${x + ARC},${y2} ${x},${y2}`,
        labelX: x + ARC * 0.75 + 4,
        labelY: (y1 + y2) / 2 + 3,
        anchor: 'start',
      };
    }
    // A loop: out of the bottom of the source, round below both, into the bottom of the target.
    const x1 = a.x + a.w / 2 + (a === b ? -a.w / 4 : 0);
    const y1 = a.y + a.h;
    const x2 = b.x + b.w / 2 + (a === b ? b.w / 4 : 0);
    const y2 = b.y + b.h;
    const dip = Math.max(y1, y2) + ROW_GAP + 18;
    height = Math.max(height, dip + PAD);
    return {
      ...placed,
      path: `M${x1},${y1} C${x1},${dip} ${x2},${dip} ${x2},${y2}`,
      labelX: (x1 + x2) / 2,
      labelY: dip - 6,
      anchor: 'middle',
    };
  });
  return {
    nodes: order,
    edges,
    width: Math.max(width, NODE_W + PAD * 2),
    height,
  };
}

/** The pipelines an object shows up in: a RuleSet's own, the ones that select a Rule or use a TaskSpec. */
export function pipelinesOf(
  kind: string,
  name: string,
  pipelines: readonly Pipeline[],
): Pipeline[] {
  return pipelines.filter((p) => {
    switch (kind) {
      case 'RuleSet':
        return p.ruleSet === name;
      case 'Rule':
        return p.rules.some((r) => r.name === name);
      case 'TaskSpec':
        return p.taskSpecs.some((t) => t.name === name);
      default:
        return false;
    }
  });
}

/** A state write in words: `record-review-outcome: ← run.outcome (approved, …)`. */
export function writeText(w: Schemas['PipelineStateWrite']): string {
  if (!w.value.startsWith('=')) return `${w.rule}: ${w.value}`;
  const vals = w.values?.length ? ` (${w.values.join(', ')})` : '';
  return `${w.rule}: ← ${w.value.slice(1).trim()}${vals}`;
}

/** A state read in words: `merge-whole-stack: == approved`. */
export function readText(r: Schemas['PipelineStateRead']): string {
  return `${r.rule}: ${r.op}${r.values?.length ? ` ${r.values.join(', ')}` : ''}`;
}
