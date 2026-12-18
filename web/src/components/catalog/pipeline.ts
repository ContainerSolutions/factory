import type { Schemas } from '@/api/client';

export type Pipeline = Schemas['CatalogPipeline'];
type Edge = Schemas['PipelineEdge'];

export type NodeKind = 'provider' | 'rule' | 'taskspec';

/** A node of the flow, placed: `x`, `y` are its top-left corner. */
export interface PlacedNode {
  id: string;
  kind: NodeKind;
  /** The object's name: the provider type, the rule or the TaskSpec. */
  label: string;
  /** A final rule (it stops every rule after it). */
  final: boolean;
  /** Another RuleSet's rule, applied to this pipeline's work items: that RuleSet. */
  from?: string;
  /** A rule's phase (gate, record, act, notify). */
  phase?: string;
  /**
   * A rule that reacts to a run of any TaskSpec is drawn once after each: how many boxes it
   * has (2 or more), each marked so they read as one rule.
   */
  copies?: number;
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
  /** The arrow's text: the events (or the run's ending). */
  label: string;
  /** The edge as the API gives it (events, outcomes, detail), for a hover. */
  edge: Edge;
  path: string;
  labelX: number;
  labelY: number;
  /** It closes a real loop: a rule dispatches a TaskSpec upstream of it (or itself). */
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

/** The kind and name of a node id: `rule:build-single` → ['rule', 'build-single']. */
export function parseNode(id: string): [NodeKind, string] {
  const i = id.indexOf(':');
  return [id.slice(0, i) as NodeKind, id.slice(i + 1)];
}

/** A rule's box drawn after one TaskSpec, for a rule that reacts to any run. */
function copyId(rule: string, taskSpec: string): string {
  return `${rule}@${taskSpec}`;
}

/** The node id an edge's end is drawn at: a copied rule's box is the one after its TaskSpec. */
export function nodeOf(id: string): string {
  const at = id.indexOf('@');
  return at < 0 ? id : id.slice(0, at);
}

/**
 * The pipeline's edges as drawn: a rule with an `anyRun` edge (it reacts to a run of any
 * TaskSpec) becomes one box after each TaskSpec it has an outcome edge from; its other edges
 * in go to the first box and its edges out leave every box. The rest are as listed.
 */
function drawnEdges(p: Pipeline): Edge[] {
  const copied = new Map<string, string[]>();
  for (const e of p.edges)
    if (e.kind === 'outcome' && e.anyRun) copied.set(e.to, []);
  for (const e of p.edges)
    if (e.kind === 'outcome' && copied.has(e.to))
      copied.get(e.to)!.push(e.from);
  const out: Edge[] = [];
  for (const e of p.edges) {
    const into = copied.get(e.to);
    const outOf = copied.get(e.from);
    if (into && e.kind === 'outcome')
      out.push({ ...e, to: copyId(e.to, e.from) });
    else if (into) out.push({ ...e, to: copyId(e.to, into[0]!) });
    else if (outOf)
      for (const t of outOf) out.push({ ...e, from: copyId(e.from, t) });
    else out.push(e);
  }
  return out;
}

/**
 * Lays a pipeline out in layers, left to right: provider nodes first, then each node one layer
 * after the furthest node that leads to it, so every edge points right; the edges that close a
 * loop (found walking from the providers, then from what nothing leads to) point back and are
 * drawn below. A node nothing leads to starts at the second layer. Gates aren't nodes: they are
 * `p.gates`, a line above the drawing. Within a layer, nodes sit by the mean row of what leads
 * to them, ties in listed order (providers, rules in evaluation order, TaskSpecs).
 */
export function layout(p: Pipeline): Layout {
  const edges = drawnEdges(p);
  const gates = new Set((p.gates ?? []).map((g) => g.name));
  const rules = new Map(p.rules.map((r) => [`rule:${r.name}`, r]));
  const nodes = new Map<string, PlacedNode>();
  const add = (id: string) => {
    if (nodes.has(id)) return;
    const [kind, name] = parseNode(nodeOf(id));
    const r = kind === 'rule' ? rules.get(nodeOf(id)) : undefined;
    nodes.set(id, {
      id,
      kind,
      label: name,
      final: !!r?.final,
      from: r?.from,
      phase: r?.phase,
      layer: -1,
      x: 0,
      y: 0,
      w: NODE_W,
      h: NODE_H,
    });
  };
  for (const pv of p.providers ?? []) add(`provider:${pv.type}`);
  for (const r of p.rules) {
    const id = `rule:${r.name}`;
    // A copied rule's boxes come from its edges.
    if (
      !gates.has(r.name) &&
      !edges.some((e) => nodeOf(e.to) === id && e.to !== id)
    )
      add(id);
  }
  for (const t of p.taskSpecs) add(`taskspec:${t.name}`);
  for (const e of edges) {
    add(e.from);
    add(e.to);
  }
  const copies = new Map<string, number>();
  for (const n of nodes.values())
    if (n.id !== nodeOf(n.id))
      copies.set(nodeOf(n.id), (copies.get(nodeOf(n.id)) ?? 0) + 1);
  for (const n of nodes.values()) {
    const c = copies.get(nodeOf(n.id));
    if (n.id !== nodeOf(n.id) && c && c > 1) n.copies = c;
  }

  // The loops: a depth-first walk marks each edge into a node on the walk's own path.
  const out = new Map<string, number[]>();
  edges.forEach((e, i) => out.set(e.from, [...(out.get(e.from) ?? []), i]));
  const into = new Set(edges.map((e) => e.to));
  const back = new Set<number>();
  const state = new Map<string, 'open' | 'done'>();
  const visit = (id: string) => {
    state.set(id, 'open');
    for (const i of out.get(id) ?? []) {
      const to = edges[i]!.to;
      if (state.get(to) === 'open') back.add(i);
      else if (!state.has(to)) visit(to);
    }
    state.set(id, 'done');
  };
  const order = [...nodes.values()];
  for (const n of order) if (n.kind === 'provider') visit(n.id);
  for (const n of order) if (!into.has(n.id) && !state.has(n.id)) visit(n.id);
  for (const n of order) if (!state.has(n.id)) visit(n.id);

  // Layers: the longest path from a start over the edges that point right.
  const preds = new Map<string, string[]>();
  edges.forEach((e, i) => {
    if (!back.has(i)) preds.set(e.to, [...(preds.get(e.to) ?? []), e.from]);
  });
  const layerOf = (n: PlacedNode, seen = new Set<string>()): number => {
    if (n.layer >= 0) return n.layer;
    if (seen.has(n.id)) return 1;
    seen.add(n.id);
    const ps = preds.get(n.id) ?? [];
    n.layer = ps.length
      ? Math.max(...ps.map((id) => layerOf(nodes.get(id)!, seen) + 1))
      : n.kind === 'provider'
        ? 0
        : 1;
    return n.layer;
  };
  for (const n of order) layerOf(n);
  // No provider: the drawing starts at the first layer that has a node.
  const first = order.length ? Math.min(...order.map((n) => n.layer)) : 0;
  for (const n of order) n.layer -= first;

  const layers: PlacedNode[][] = [];
  for (const n of order) (layers[n.layer] ??= []).push(n);
  // Fewer crossings: each layer after the first sorted by the mean row of what leads to it.
  const row = new Map<string, number>();
  layers.forEach((layer, i) => {
    if (i > 0) {
      const rank = (n: PlacedNode) => {
        const from = (preds.get(n.id) ?? [])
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
  const width = PAD * 2 + layers.length * (NODE_W + COL_GAP) - COL_GAP;

  // Labels of edges that meet at one target stack up rather than overprint.
  const stacked = new Map<string, number>();
  const placed = edges.map((e, i): PlacedEdge => {
    const a = nodes.get(e.from)!;
    const b = nodes.get(e.to)!;
    const base = {
      from: e.from,
      to: e.to,
      kind: e.kind,
      label: e.label,
      edge: e,
      back: back.has(i),
      applied: !!(a.from || b.from),
    };
    if (!base.back) {
      const x1 = a.x + a.w;
      const y1 = a.y + a.h / 2;
      const x2 = b.x;
      const y2 = b.y + b.h / 2;
      const dx = (x2 - x1) / 2;
      const k = stacked.get(e.to) ?? 0;
      if (base.label) stacked.set(e.to, k + 1);
      // The label just before the arrowhead, above the line: clear of the crossings mid-gap.
      return {
        ...base,
        path: `M${x1},${y1} C${x1 + dx},${y1} ${x2 - dx},${y2} ${x2},${y2}`,
        labelX: x2 - 8,
        labelY: y2 - 6 - k * 11,
        anchor: 'end',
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
      ...base,
      path: `M${x1},${y1} C${x1},${dip} ${x2},${dip} ${x2},${y2}`,
      labelX: (x1 + x2) / 2,
      labelY: dip - 6,
      anchor: 'middle',
    };
  });
  return {
    nodes: order,
    edges: placed,
    width: Math.max(width, NODE_W + PAD * 2),
    height,
  };
}

/**
 * A gate in words, for the line above the drawing: a where that only compares one state key
 * with a value reads "when the item's <key> is <value>"; any other where "when its where
 * holds" (the where itself goes on hover).
 */
export function gateText(g: Schemas['PipelineGate']): string {
  const from = g.from ? ` (from ${g.from})` : '';
  const w = (g.where ?? '').replace(/\s+/g, ' ').trim();
  const m =
    /^(?:has\(item\.state\.(\w+)\) && )?item\.state\.(\w+) == '([^']*)'$/.exec(
      w,
    );
  const when = !w
    ? 'always'
    : m && (!m[1] || m[1] === m[2])
      ? `when the item's ${m[2]} is ${m[3]}`
      : 'when its where holds';
  return `${g.name}${from}: ${when}, nothing below runs`;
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
