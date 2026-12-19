import type { Schemas } from '@/api/client';
import {
  overlayPainter,
  RECENT,
  type GraphOverlay,
  type TaskSpecCounts,
} from '@/components/catalog/pipeline';

type Summary = Schemas['PipelineSummary'];

/**
 * A TaskSpec's counts in a line, the in-flight first: `1 running · 1 queued · 1 failed · 4 done`;
 * its box is blue while any is in flight, else red when any failed, else green, else grey.
 */
export function countsOf(c: Schemas['PipelineTaskSpecCounts']): TaskSpecCounts {
  const parts = (
    [
      [c.running, 'running'],
      [c.queued, 'queued'],
      [c.failed, 'failed'],
      [c.done, 'done'],
      [c.cancelled, 'cancelled'],
    ] as const
  )
    .filter(([n]) => n > 0)
    .map(([n, w]) => `${n} ${w}`);
  const state =
    c.running + c.queued > 0
      ? 'active'
      : c.failed > 0
        ? 'failed'
        : c.done > 0
          ? 'completed'
          : 'cancelled';
  return { state, text: parts.join(' · ') };
}

/**
 * Every work item of a pipeline on its drawing, over the summary's window: the rules, gates and
 * arrows of its latest RECENT events graded by recency like a work item's (the latest strongest),
 * anything else that fired in the window at the faintest shade, and each TaskSpec's counts.
 */
export function aggregateOverlay(
  sum: Summary,
  p: Schemas['CatalogPipeline'],
): GraphOverlay {
  const out: GraphOverlay = {
    nodes: {},
    edges: {},
    gates: {},
    taskSpecs: {},
    counts: {},
  };
  const paint = overlayPainter(p, out);
  for (const f of sum.firings)
    paint.fired(f.ruleSet, f.rule, f.event, f.taskSpec, RECENT);
  for (const d of sum.dispatches)
    paint.dispatched(d.ruleSet, d.rule, d.taskSpec, RECENT);
  sum.events.slice(0, RECENT).forEach((e, rank) => {
    for (const r of e.fired) {
      paint.fired(r.ruleSet, r.rule, e.type, e.taskSpec, rank);
      // The feed names the TaskSpecs an event dispatched, not by which rule: an arrow from a
      // rule that fired on it to one of them is the one taken.
      for (const t of e.dispatched)
        paint.dispatched(r.ruleSet, r.rule, t, rank);
    }
  });
  for (const c of sum.taskSpecs) out.counts![c.name] = countsOf(c);
  return out;
}
