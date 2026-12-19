import type { Schemas } from '@/api/client';

export type Pipeline = Schemas['CatalogPipeline'];
type Edge = Schemas['PipelineEdge'];
type Rule = Schemas['PipelineRule'];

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
   * has (2 or more). Hovering one lights them all up.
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

/** An edge's key, by the ids of its drawn ends: `rule:a -> taskspec:b`. */
export function edgeKey(e: { from: string; to: string }): string {
  return `${e.from} -> ${e.to}`;
}

/**
 * What a TaskSpec's latest task is doing: `active` (pending, queued or running), or how it
 * ended. `label` says it in a word (running, pending, failed, …); `outcome` is a completed run's.
 */
export interface TaskSpecState {
  state: 'active' | 'completed' | 'failed' | 'cancelled';
  label: string;
  outcome?: string;
  /** The latest task's id. */
  task: string;
  /** The latest task's latest run (then): what a click on the box opens. None before it runs. */
  run?: string;
  /** Its runs, newest first: for the TaskSpec's hover card, each linking to its Run page. */
  runs: OverlayRun[];
}

/** One run of a TaskSpec on a work item, as its hover card lists it. */
export interface OverlayRun {
  name: string;
  attempt: number;
  startedAt?: string;
  /** completed, failed, cancelled, abandoned, lost, or running. */
  status: string;
  outcome?: string;
  /** How long it ran, in milliseconds; none while it runs. */
  durationMs?: number;
}

/**
 * A work item's history laid on a pipeline's drawing. A heat is a recency rank: 0 for the latest
 * event that touched the pipeline, up to RECENT - 1, and RECENT for anything older. Keys are
 * drawn node ids (a copied rule's box is `rule:x@taskspec:t`), edgeKey()s and gate names;
 * what isn't there was never taken.
 */
export interface GraphOverlay {
  nodes: Record<string, number>;
  edges: Record<string, number>;
  gates: Record<string, number>;
  taskSpecs: Record<string, TaskSpecState>;
  /**
   * Many work items at once (the Pipelines page): each TaskSpec's tasks counted by state, drawn
   * like a state with the counts as its text. A click on such a TaskSpec opens it in the catalog.
   */
  counts?: Record<string, TaskSpecCounts>;
}

/** A TaskSpec's tasks across work items: the box's colour (`state`) and its text. */
export interface TaskSpecCounts {
  state: TaskSpecState['state'];
  text: string;
}

/**
 * What lights an overlay's drawing: `fired` a rule that fired on an event of `type` (for a run's
 * event, of TaskSpec `spec`), with its box, the arrows of that event into it and their provider;
 * `dispatched` the arrow from a rule to a TaskSpec it dispatched. Each keeps the lowest (most
 * recent) rank it is given. A rule the pipeline doesn't draw lights nothing.
 */
export function overlayPainter(p: Pipeline, out: GraphOverlay) {
  const rules = new Map(
    p.rules.map((r) => [`${r.from ?? p.ruleSet}/${r.name}`, r]),
  );
  const gates = new Set((p.gates ?? []).map((g) => g.name));
  const edges = drawnEdges(p);
  const copied = new Set(
    p.edges.filter((e) => e.kind === 'outcome' && e.anyRun).map((e) => e.to),
  );
  const heat = (m: Record<string, number>, k: string, rank: number) => {
    m[k] = Math.min(m[k] ?? rank, rank);
  };
  return {
    fired(
      ruleSet: string,
      rule: string,
      type: string,
      spec: string | undefined,
      rank: number,
    ): void {
      const r = rules.get(`${ruleSet}/${rule}`);
      if (!r) return;
      if (gates.has(r.name)) return heat(out.gates, r.name, rank);
      const ruleId = `rule:${r.name}`;
      const node =
        copied.has(ruleId) && spec
          ? copyId(ruleId, `taskspec:${spec}`)
          : ruleId;
      heat(out.nodes, node, rank);
      for (const e of edges) {
        if (e.to !== node || e.kind === 'dispatch') continue;
        const events = e.events ?? [];
        if (!events.includes(type) && !events.includes('*')) continue;
        if (e.kind === 'outcome' && e.from !== `taskspec:${spec}`) continue;
        heat(out.edges, edgeKey(e), rank);
        if (e.from.startsWith('provider:')) heat(out.nodes, e.from, rank);
      }
    },
    dispatched(
      ruleSet: string,
      rule: string,
      taskSpec: string,
      rank: number,
    ): void {
      const r = rules.get(`${ruleSet}/${rule}`);
      if (!r) return;
      for (const e of edges)
        if (
          e.kind === 'dispatch' &&
          e.to === `taskspec:${taskSpec}` &&
          nodeOf(e.from) === `rule:${r.name}`
        )
          heat(out.edges, edgeKey(e), rank);
    },
  };
}

/** How many of the latest events the overlay grades; older ones share the faintest shade. */
export const RECENT = 5;

/**
 * How strong a heat is drawn, from 1 for the latest step down to 0.3 for the RECENT-th; anything
 * older is 0.18. An opacity of one hue, so it reads the same on light and dark.
 */
export function heatOpacity(rank: number): number {
  if (rank >= RECENT) return 0.18;
  return 1 - (rank * 0.7) / (RECENT - 1);
}

/** A duration in words: `42s`, `18m 18s`, `1h 3m`. */
export function durationText(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ${s % 60}s`;
  return `${Math.floor(m / 60)}h ${m % 60}m`;
}

/** A run in a TaskSpec's card: `attempt 1 · failed · 18m 18s`, `attempt 2 · completed: fixed · 8m 2s`. */
export function runText(r: OverlayRun): string {
  const status = r.outcome ? `${r.status}: ${r.outcome}` : r.status;
  const took =
    r.durationMs !== undefined ? ` · ${durationText(r.durationMs)}` : '';
  return `attempt ${r.attempt} · ${status}${took}`;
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
/** The height of a waypoint's row: an edge passing a layer it doesn't stop at. */
const WAYPOINT_H = 6;
const PAD = 16;

/** The kind and name of a node id: `rule:build-single` → ['rule', 'build-single']. */
export function parseNode(id: string): [NodeKind, string] {
  const i = id.indexOf(':');
  return [id.slice(0, i) as NodeKind, id.slice(i + 1)];
}

/** A rule's box drawn after one TaskSpec, for a rule that reacts to any run. */
export function copyId(rule: string, taskSpec: string): string {
  return `${rule}@${taskSpec}`;
}

/** The node id an edge's end is drawn at: a copied rule's box is the one after its TaskSpec. */
export function nodeOf(id: string): string {
  const at = id.indexOf('@');
  return at < 0 ? id : id.slice(0, at);
}

/** Items joined by `sep`, as many as fit in `max` characters, then `+N`; never cut in a word. */
function fitList(items: readonly string[], max: number, sep = ', '): string {
  for (let n = items.length; n > 1; n--) {
    const s =
      items.slice(0, n).join(sep) +
      (n < items.length ? ` +${items.length - n}` : '');
    if (s.length <= max) return s;
  }
  return items.length > 1
    ? `${items[0]} +${items.length - 1}`
    : (items[0] ?? '');
}

/**
 * An arrow's text, at most about `max` characters: a trigger's events (`pr.review.submitted +1`),
 * or a run's endings, every ending kept (`completed: blocked +1; failed`). Lists are shortened
 * with `+N`, never cut inside a word; the whole edge is on hover.
 */
export function arrowText(e: Edge, max = 30): string {
  const events = e.events ?? [];
  if (e.kind === 'dispatch' || !events.length) return '';
  if (e.kind !== 'outcome') return fitList(events, max);
  const heads = events.map((ev) => ev.replace(/^factory\.run\./, ''));
  const others = heads.filter((h) => h !== 'completed');
  if (!heads.includes('completed')) return others.join(', ');
  const outs = e.outcomes ?? [];
  // As the API writes it: `completed, failed`, or `completed: a, b; failed`.
  if (!outs.length) return ['completed', ...others].join(', ');
  const tail = others.length ? `; ${others.join(', ')}` : '';
  return `completed: ${fitList(outs, max - 'completed: '.length - tail.length)}${tail}`;
}

/**
 * The pipeline's edges as drawn: a rule with an `anyRun` edge (it reacts to a run of any
 * TaskSpec) becomes one box after each TaskSpec it has an outcome edge from; its other edges
 * in go to the first box and its edges out leave every box. The rest are as listed.
 */
export function drawnEdges(p: Pipeline): Edge[] {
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

  // An edge that skips layers passes one waypoint per layer between its ends, each in a row of
  // its own there (a slot without a box): its line never crosses a box.
  interface Slot {
    id: string;
    h: number;
    y: number;
    node?: PlacedNode;
  }
  const layers: Slot[][] = [];
  const slots = new Map<string, Slot>();
  const put = (layer: number, slot: Slot) => {
    (layers[layer] ??= []).push(slot);
    slots.set(slot.id, slot);
  };
  for (const n of order) put(n.layer, { id: n.id, h: n.h, y: 0, node: n });
  const slotPreds = new Map<string, string[]>();
  const waypoints = new Map<number, Slot[]>();
  edges.forEach((e, i) => {
    if (back.has(i)) return;
    const a = nodes.get(e.from)!;
    const b = nodes.get(e.to)!;
    let prev = a.id;
    const via: Slot[] = [];
    for (let l = a.layer + 1; l < b.layer; l++) {
      const w: Slot = { id: `~${i}@${l}`, h: WAYPOINT_H, y: 0 };
      put(l, w);
      slotPreds.set(w.id, [prev]);
      prev = w.id;
      via.push(w);
    }
    slotPreds.set(b.id, [...(slotPreds.get(b.id) ?? []), prev]);
    waypoints.set(i, via);
  });
  // Fewer crossings: each layer after the first sorted by the mean row of what leads to it.
  const row = new Map<string, number>();
  layers.forEach((layer, i) => {
    if (i > 0) {
      const rank = (s: Slot) => {
        const from = (slotPreds.get(s.id) ?? [])
          .map((id) => row.get(id))
          .filter((r): r is number => r !== undefined);
        return from.length
          ? from.reduce((a, b) => a + b, 0) / from.length
          : Infinity;
      };
      const ranked = layer.map((s, j) => ({ s, r: rank(s), j }));
      ranked.sort((a, b) => a.r - b.r || a.j - b.j);
      layer.splice(0, layer.length, ...ranked.map((x) => x.s));
    }
    layer.forEach((s, j) => row.set(s.id, j));
  });
  const colX = (layer: number) => PAD + layer * (NODE_W + COL_GAP);
  let height = 0;
  layers.forEach((layer, i) => {
    let y = PAD;
    for (const s of layer) {
      s.y = y;
      if (s.node) {
        s.node.x = colX(i);
        s.node.y = y;
      }
      y += s.h + ROW_GAP;
    }
    height = Math.max(height, y - ROW_GAP + PAD);
  });
  const width = PAD * 2 + layers.length * (NODE_W + COL_GAP) - COL_GAP;

  // Labels of edges that meet at one target stack up rather than overprint.
  const stacked = new Map<string, number>();
  let loops = 0;
  const placed = edges.map((e, i): PlacedEdge => {
    const a = nodes.get(e.from)!;
    const b = nodes.get(e.to)!;
    const base = {
      from: e.from,
      to: e.to,
      kind: e.kind,
      label: arrowText(e),
      edge: e,
      back: back.has(i),
      applied: !!(a.from || b.from),
    };
    if (!base.back) {
      // Box to waypoint to waypoint to box: a curve across each gap, a straight line along
      // each waypoint's row.
      let x = a.x + a.w;
      let y = a.y + a.h / 2;
      let path = `M${x},${y}`;
      const to = (x2: number, y2: number) => {
        const dx = (x2 - x) / 2;
        path += ` C${x + dx},${y} ${x2 - dx},${y2} ${x2},${y2}`;
      };
      (waypoints.get(i) ?? []).forEach((w, n) => {
        const wx = colX(a.layer + 1 + n);
        const wy = w.y + w.h / 2;
        to(wx, wy);
        x = wx + NODE_W;
        y = wy;
        path += ` L${x},${y}`;
      });
      const x2 = b.x;
      const y2 = b.y + b.h / 2;
      to(x2, y2);
      const k = stacked.get(e.to) ?? 0;
      if (base.label) stacked.set(e.to, k + 1);
      // The label just before the arrowhead, above the line: clear of the crossings mid-gap.
      return {
        ...base,
        path,
        labelX: x2 - 8,
        labelY: y2 - 6 - k * 11,
        anchor: 'end',
      };
    }
    // A loop: out of the source's right side, down its gap to below every box of the layers it
    // spans, along there, and up the gap before the target into its left side.
    const lo = Math.min(a.layer, b.layer);
    const hi = Math.max(a.layer, b.layer);
    let bottom = 0;
    for (let l = lo; l <= hi; l++)
      for (const s of layers[l] ?? []) bottom = Math.max(bottom, s.y + s.h);
    const dip = bottom + ROW_GAP / 2 + 10 * loops++;
    height = Math.max(height, dip + PAD);
    const x1 = a.x + a.w;
    const y1 = a.y + a.h / 2;
    const x2 = b.x;
    const y2 = b.y + b.h / 2;
    const g1 = x1 + COL_GAP / 4;
    const g2 = Math.max(4, x2 - COL_GAP / 4);
    const r = 8;
    const path =
      `M${x1},${y1} L${g1 - r},${y1} Q${g1},${y1} ${g1},${y1 + r}` +
      ` L${g1},${dip - r} Q${g1},${dip} ${g1 - r},${dip}` +
      ` L${g2 + r},${dip} Q${g2},${dip} ${g2},${dip - r}` +
      ` L${g2},${y2 + r} Q${g2},${y2} ${g2 + r},${y2} L${x2},${y2}`;
    return {
      ...base,
      path,
      labelX: (g1 + g2) / 2,
      labelY: dip - 4,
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
  const except = g.except?.length ? `, except on ${g.except.join(', ')}` : '';
  return `${g.name}${from}: ${when}, nothing below runs${except}`;
}

/** One line of a hover card: a label and its text, `code` for CEL and names as written. */
export interface CardRow {
  label: string;
  text: string;
  code?: boolean;
}

/** What a hover card says about a node or an edge of the drawing. */
export interface Card {
  title: string;
  rows: CardRow[];
  /** A TaskSpec's runs on a work item, newest first, each linking to its Run page. */
  runs?: OverlayRun[];
}

/** A rule's events in words: its on, or "every event" with its except. */
export function onText(r: Pick<Rule, 'on' | 'except'>): string {
  if (!r.on.includes('*')) return r.on.join(', ');
  return r.except?.length
    ? `every event except ${r.except.join(', ')}`
    : 'every event';
}

const rowIf = (label: string, text: string | undefined, code = false) =>
  text ? [{ label, text, code }] : [];

/** A node's hover card: a rule, a TaskSpec or a provider, read from the pipeline. */
export function nodeCard(p: Pipeline, n: PlacedNode): Card {
  const [, name] = parseNode(nodeOf(n.id));
  if (n.kind === 'taskspec') {
    const t = p.taskSpecs.find((x) => x.name === name);
    return {
      title: `TaskSpec ${name}`,
      rows: [
        ...rowIf('Description', t?.description),
        ...rowIf('Harness', t?.harness),
        ...rowIf('Outcomes', t?.outcomes.join(', ')),
        {
          label: 'Environment',
          text: t?.environment
            ? `${t.environment} (shared)`
            : 'inline, or none',
        },
        ...rowIf('File', t?.file, true),
      ],
    };
  }
  if (n.kind === 'provider') {
    const pv = (p.providers ?? []).find((x) => x.type === name);
    return {
      title: `Provider ${name}`,
      rows: [
        {
          label: 'Providers',
          text: pv?.names.length
            ? pv.names.join(', ')
            : name === 'factory'
              ? 'the factory itself'
              : 'none named',
          code: !!pv?.names.length,
        },
        ...rowIf('Events', pv?.events.join(', '), true),
      ],
    };
  }
  const r = p.rules.find((x) => x.name === name);
  if (!r) return { title: `Rule ${name}`, rows: [] };
  return {
    title: `Rule ${name}`,
    rows: [
      ...rowIf('From RuleSet', r.from, true),
      { label: 'On', text: onText(r), code: true },
      { label: 'Where', text: r.where || 'always', code: !!r.where },
      {
        label: 'Phase',
        text: `${r.phase} (priority ${r.priority})${r.final ? ', final: stops the rules after it' : ''}`,
      },
      ...rowIf('Actions', r.actions.map((a) => a.summary).join('\n')),
      ...rowIf(
        'Drawn',
        n.copies
          ? `${n.copies} times, once after each TaskSpec it reacts to`
          : '',
      ),
      ...rowIf(
        'File',
        r.file ? `${r.file}${r.line ? `:${r.line}` : ''}` : '',
        true,
      ),
    ],
  };
}

/** An edge's hover card: on its events, where the rule it leads to says, and its caps. */
export function edgeCard(p: Pipeline, e: PlacedEdge): Card {
  const [, from] = parseNode(nodeOf(e.from));
  const [, to] = parseNode(nodeOf(e.to));
  const title = `${from} → ${to}`;
  if (e.kind === 'dispatch') {
    const r = p.rules.find((x) => x.name === from);
    const a = r?.actions.find(
      (x) => x.type === 'dispatch' && x.taskSpec === to,
    );
    return { title, rows: rowIf('Dispatch', a?.summary ?? `dispatch ${to}`) };
  }
  const r = p.rules.find((x) => x.name === to);
  const events = e.edge.events ?? [];
  return {
    title,
    rows: [
      ...rowIf(
        'On',
        events.includes('*') && r ? onText(r) : events.join(', '),
        true,
      ),
      ...rowIf(
        'Outcomes',
        e.kind === 'outcome' && events.includes('factory.run.completed')
          ? e.edge.outcomes?.length
            ? e.edge.outcomes.join(', ')
            : 'any'
          : '',
      ),
      { label: 'Where', text: r?.where || 'always', code: !!r?.where },
      ...rowIf('Also', e.edge.detail),
    ],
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
