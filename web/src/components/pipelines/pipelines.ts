import type { Schemas } from '@/api/client';

export type PipelineItem = Schemas['PipelineSummaryItem'];
export type PipelineSummary = Schemas['PipelineSummary'];

/** The windows the page offers (the API's PipelineWindow), the default last. */
export const WINDOWS = ['1h', '6h', '24h'] as const;
export type PipelineWindow = (typeof WINDOWS)[number];
export const DEFAULT_WINDOW: PipelineWindow = '24h';

/** A query value as a window; anything else is the default. */
export function windowOf(q: unknown): PipelineWindow {
  return WINDOWS.find((w) => w === q) ?? DEFAULT_WINDOW;
}

/** The pipeline to show when the URL names none: the busiest active one, else the latest. */
export function defaultPipeline(
  items: readonly PipelineItem[],
): string | undefined {
  const active = items
    .filter((i) => i.status === 'active')
    .sort(
      (a, b) =>
        b.processing - a.processing || a.ruleSet.localeCompare(b.ruleSet),
    );
  if (active[0]) return active[0].ruleSet;
  const ms = (t?: string) => (t ? Date.parse(t) : 0);
  const latest = [...items].sort(
    (a, b) => ms(b.lastActivity) - ms(a.lastActivity),
  );
  return (latest[0] ?? items[0])?.ruleSet;
}

/** A pipeline's totals in a line: `2 processing · 5 processed`. */
export function totalsText(
  t: Pick<PipelineItem, 'processing' | 'processed'>,
): string {
  return `${t.processing} processing · ${t.processed} processed`;
}

/** A time of day as `14:05 UTC`, as the app shows times (UTC). */
export function clockTime(at: Date): string {
  return `${at.toISOString().slice(11, 16)} UTC`;
}

/** A duration in seconds as the dispatcher's flag would say it: `24h`, `90d`, `30m`. */
export function retentionText(seconds: number): string {
  if (seconds % 86400 === 0 && seconds >= 172800) return `${seconds / 86400}d`;
  if (seconds % 3600 === 0) return `${seconds / 3600}h`;
  if (seconds % 60 === 0) return `${seconds / 60}m`;
  return `${seconds}s`;
}

/** A fired rule as the feed shows it: its name, with its RuleSet when it isn't the pipeline's. */
export function ruleText(
  r: Schemas['PipelineRuleRef'],
  ruleSet: string,
): string {
  return r.ruleSet === ruleSet ? r.rule : `${r.ruleSet}/${r.rule}`;
}
