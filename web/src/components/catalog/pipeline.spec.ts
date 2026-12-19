import { describe, expect, it } from 'vitest';
import { catalogPipelines } from '@/mocks/catalog';
import { examples } from '@/mocks/examples';
import {
  arrowText,
  durationText,
  gateText,
  heatOpacity,
  layout,
  parseNode,
  pipelinesOf,
  readText,
  RECENT,
  runText,
  writeText,
  type Pipeline,
} from './pipeline';
import bumpsJSON from './testdata/ccf-bumps.pipeline.json';
import issueImplJSON from './testdata/ccf-issue-impl.pipeline.json';

const docsEpic = catalogPipelines.items[0]!;
/** The live catalog's ccf-bumps pipeline, as `factory catalog describe --format json` reads it. */
const bumps = bumpsJSON as Pipeline;
/** The live catalog's ccf-issue-impl pipeline: long edges and a loop back to implement. */
const issueImpl = issueImplJSON as Pipeline;

/** Points along an SVG path of M, L, C and Q commands (absolute), a few per segment. */
function sample(path: string): [number, number][] {
  const nums = (t: string) => t.split(/[ ,]+/).filter(Boolean).map(Number);
  const out: [number, number][] = [];
  let x = 0;
  let y = 0;
  for (const [, cmd, args] of path.matchAll(/([MLCQ])([^MLCQ]*)/g)) {
    const n = nums(args!);
    const end: [number, number] = [n[n.length - 2]!, n[n.length - 1]!];
    for (let t = 0.05; t <= 1; t += 0.05) {
      const u = 1 - t;
      if (cmd === 'C')
        out.push([
          u ** 3 * x +
            3 * u * u * t * n[0]! +
            3 * u * t * t * n[2]! +
            t ** 3 * n[4]!,
          u ** 3 * y +
            3 * u * u * t * n[1]! +
            3 * u * t * t * n[3]! +
            t ** 3 * n[5]!,
        ]);
      else if (cmd === 'Q')
        out.push([
          u * u * x + 2 * u * t * n[0]! + t * t * n[2]!,
          u * u * y + 2 * u * t * n[1]! + t * t * n[3]!,
        ]);
      else if (cmd === 'L')
        out.push([x + (end[0] - x) * t, y + (end[1] - y) * t]);
    }
    [x, y] = end;
  }
  return out;
}

describe('layout', () => {
  it('puts providers first, then each node a layer after the furthest one leading to it', () => {
    const { nodes, edges } = layout(docsEpic);
    const layer = (id: string) => nodes.find((n) => n.id === id)!.layer;
    expect(layer('provider:github')).toBe(0);
    expect(layer('rule:plan-maintainer-epics')).toBe(1);
    expect(layer('taskspec:plan-epic')).toBe(2);
    // Nothing in this pipeline leads to docs-review (another RuleSet's rule dispatches it).
    expect(layer('taskspec:docs-review')).toBe(1);
    expect(layer('rule:fix-stack-review')).toBe(2);
    expect(layer('taskspec:implement')).toBe(3);
    // The gate is the line above the drawing, not a node.
    expect(nodes.some((n) => n.id === 'rule:closed-gate')).toBe(false);
    expect(edges.every((e) => !e.back)).toBe(true);
    expect(edges.map((e) => e.label)).toEqual([
      'issue.opened',
      '',
      'completed: changes-requested',
      '',
    ]);
  });

  it('draws record-bump from bump-fix alone, completed and failed, not as a loop', () => {
    const { nodes, edges } = layout(bumps);
    const into = edges.filter((e) => e.to === 'rule:record-bump');
    expect(into).toHaveLength(1);
    expect(into[0]).toMatchObject({
      from: 'taskspec:bump-fix',
      label: 'completed, failed',
      back: false,
    });
    const layer = (id: string) => nodes.find((n) => n.id === id)!.layer;
    expect(layer('rule:record-bump')).toBe(layer('taskspec:bump-fix') + 1);
  });

  it('routes every line clear of the boxes it does not join, long edges and loops alike', () => {
    for (const p of [issueImpl, bumps]) {
      const { nodes, edges } = layout(p);
      expect(edges.some((e) => e.back)).toBe(true);
      for (const e of edges) {
        const hits = nodes.filter(
          (n) =>
            n.id !== e.from &&
            n.id !== e.to &&
            sample(e.path).some(
              ([x, y]) =>
                x > n.x + 1 &&
                x < n.x + n.w - 1 &&
                y > n.y + 1 &&
                y < n.y + n.h - 1,
            ),
        );
        expect(
          hits.map((n) => n.id),
          `${p.ruleSet} ${e.from} -> ${e.to}`,
        ).toEqual([]);
      }
    }
  });

  it('writes arrows from the events and endings, shortened by +N, never cut in a word', () => {
    const { edges } = layout(bumps);
    const into = (to: string) =>
      edges.filter((e) => e.to.startsWith(to)).map((e) => e.label);
    expect(into('rule:escalate-needs-human')).toEqual([
      'completed: blocked +1; failed',
      'completed: changes-requested +1; failed',
    ]);
    const words = new Set(
      bumps.edges.flatMap((e) => [
        ...(e.events ?? []).map((ev) => ev.replace(/^factory\.run\./, '')),
        ...(e.outcomes ?? []),
      ]),
    );
    for (const e of edges.filter((x) => x.label))
      for (const w of e.label.split(/[:;,]? +|[:;,]$/).filter(Boolean))
        expect(words.has(w) || /^\+\d+$/.test(w), `${e.label}: ${w}`).toBe(
          true,
        );
    expect(
      arrowText({
        from: 'provider:github',
        to: 'rule:r',
        kind: 'trigger',
        label: '',
        events: ['pr.review.submitted', 'pr.check.completed'],
      }),
    ).toBe('pr.review.submitted +1');
  });

  it('draws a rule that reacts to any run once after each TaskSpec', () => {
    const { nodes, edges } = layout(bumps);
    const boxes = nodes.filter((n) => n.label === 'escalate-needs-human');
    expect(boxes.map((n) => n.id)).toEqual([
      'rule:escalate-needs-human@taskspec:bump-fix',
      'rule:escalate-needs-human@taskspec:review',
    ]);
    expect(boxes.every((n) => n.copies === 2 && n.from === 'ccf-base')).toBe(
      true,
    );
    for (const n of boxes) {
      const ts = n.id.slice(n.id.indexOf('@') + 1);
      expect(edges.filter((e) => e.to === n.id).map((e) => e.from)).toEqual([
        ts,
      ]);
      expect(n.layer).toBe(nodes.find((m) => m.id === ts)!.layer + 1);
    }
    expect(nodes.some((n) => n.id === 'rule:escalate-needs-human')).toBe(false);
    // Nothing starts at a factory node: runs start at their TaskSpec.
    expect(nodes.filter((n) => n.kind === 'provider').map((n) => n.id)).toEqual(
      ['provider:github'],
    );
  });

  it('draws only real loops back: a rule dispatching a TaskSpec before it', () => {
    const { edges } = layout(bumps);
    expect(
      edges.filter((e) => e.back).map((e) => `${e.from} -> ${e.to}`),
    ).toEqual([
      'rule:fix-after-rerun -> taskspec:bump-fix',
      'rule:fix-bump-review -> taskspec:bump-fix',
    ]);
    // Every other edge points right.
    const { nodes } = layout(bumps);
    const layer = (id: string) => nodes.find((n) => n.id === id)!.layer;
    for (const e of edges.filter((x) => !x.back))
      expect(layer(e.to)).toBeGreaterThan(layer(e.from));
  });

  it('draws a self-loop below', () => {
    const p: Pipeline = {
      ...docsEpic,
      edges: [
        ...docsEpic.edges,
        {
          from: 'rule:fix-stack-review',
          to: 'rule:fix-stack-review',
          kind: 'trigger',
          label: 'pr.updated',
        },
      ],
    };
    expect(layout(p).edges.at(-1)).toMatchObject({
      back: true,
      anchor: 'middle',
    });
  });
});

describe('labels', () => {
  it('parses node ids and says a gate in words', () => {
    expect(parseNode('rule:a:b')).toEqual(['rule', 'a:b']);
    expect(gateText(bumps.gates![0]!)).toBe(
      "closed-gate (from ccf-base): when the item's lifecycle is closed, nothing below runs",
    );
    expect(
      gateText({ name: 'g', where: "item.state.x == 'y' && run.spec == 'z'" }),
    ).toBe('g: when its where holds, nothing below runs');
    expect(gateText({ name: 'g' })).toBe('g: always, nothing below runs');
    const listed = examples.get('listCatalogPipelines') as {
      items: Pipeline[];
    };
    expect(gateText(listed.items[0]!.gates![0]!)).toBe(
      "closed-gate: when the item's lifecycle is closed, nothing below runs, except on issue.reopened, pr.reopened",
    );
  });

  it('says state writes and reads in words', () => {
    expect(writeText({ rule: 'r', value: 'closed', values: ['closed'] })).toBe(
      'r: closed',
    );
    expect(
      writeText({ rule: 'r', value: '=run.outcome', values: ['a', 'b'] }),
    ).toBe('r: ← run.outcome (a, b)');
    expect(readText({ rule: 'g', op: '==', values: ['closed'] })).toBe(
      'g: == closed',
    );
    expect(readText({ rule: 'g', op: 'has' })).toBe('g: has');
  });

  it('finds the pipelines an object is in', () => {
    const all = catalogPipelines.items;
    expect(pipelinesOf('RuleSet', 'poc-docs-epic', all)).toHaveLength(1);
    expect(pipelinesOf('Rule', 'closed-gate', all)).toHaveLength(2);
    expect(pipelinesOf('TaskSpec', 'implement', all)).toHaveLength(1);
    expect(pipelinesOf('Rule', 'nope', all)).toHaveLength(0);
    expect(pipelinesOf('Queue', 'poc', all)).toHaveLength(0);
  });
});

describe('overlay text', () => {
  it.each([
    [0, 1],
    [RECENT - 1, 0.3],
    [RECENT, 0.18],
    [RECENT + 3, 0.18],
  ])('a heat of rank %i is drawn at %f', (rank, want) => {
    expect(heatOpacity(rank)).toBeCloseTo(want);
  });

  it.each([
    [42_400, '42s'],
    [1_098_000, '18m 18s'],
    [3_780_000, '1h 3m'],
    [-5, '0s'],
  ])('%i ms is %s', (ms, want) => {
    expect(durationText(ms)).toBe(want);
  });

  it.each([
    [{ status: 'running' }, 'attempt 2 · running'],
    [
      { status: 'completed', outcome: 'fixed', durationMs: 482_000 },
      'attempt 2 · completed: fixed · 8m 2s',
    ],
    [{ status: 'lost', durationMs: 60_000 }, 'attempt 2 · lost · 1m 0s'],
  ])('a run %j reads %s', (r, want) => {
    expect(runText({ name: 'run_1', attempt: 2, ...r })).toBe(want);
  });
});
