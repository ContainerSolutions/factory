import { describe, expect, it } from 'vitest';
import { catalogPipelines } from '@/mocks/catalog';
import {
  edgeLabel,
  layout,
  parseNode,
  pipelinesOf,
  readText,
  writeText,
  type Pipeline,
} from './pipeline';

const docsEpic = catalogPipelines.items[0]!;

describe('layout', () => {
  it('puts events first, then each node a layer after the nearest one leading to it', () => {
    const { nodes, edges } = layout(docsEpic);
    const layer = (id: string) => nodes.find((n) => n.id === id)!.layer;
    expect(layer('event:issue.opened')).toBe(0);
    expect(layer('event:*')).toBe(0);
    expect(layer('rule:plan-maintainer-epics')).toBe(1);
    expect(layer('taskspec:plan-epic')).toBe(2);
    expect(layer('rule:closed-gate')).toBe(1);
    // Nothing in this pipeline leads to docs-review (another RuleSet's rule dispatches it).
    expect(layer('taskspec:docs-review')).toBe(1);
    expect(layer('rule:fix-stack-review')).toBe(2);
    expect(layer('taskspec:implement')).toBe(3);
    expect(nodes.find((n) => n.id === 'rule:closed-gate')!.final).toBe(true);
    expect(edges.every((e) => !e.back)).toBe(true);
    expect(edges.map((e) => e.label)).toEqual([
      'every event except issue.reopened, pr.reopened',
      '',
      '',
      'changes-requested (while docs-review < 3)',
      '',
    ]);
  });

  it('draws an edge back to an earlier layer as a loop below', () => {
    const p: Pipeline = {
      ...docsEpic,
      edges: [
        ...docsEpic.edges,
        {
          from: 'taskspec:implement',
          to: 'rule:fix-stack-review',
          kind: 'outcome',
          outcomes: ['pr-updated'],
          label: 'pr-updated',
        },
      ],
    };
    const loop = layout(p).edges.at(-1)!;
    expect(loop.back).toBe(true);
    expect(loop.anchor).toBe('middle');
    expect(loop.path).toMatch(/^M\d+(\.\d+)?,\d+ C/);
  });

  it('arcs an edge within a layer out to the right, and loops a node to itself', () => {
    const p: Pipeline = {
      ...docsEpic,
      edges: [
        ...docsEpic.edges,
        {
          from: 'rule:plan-maintainer-epics',
          to: 'taskspec:implement',
          kind: 'dispatch',
          label: 'dispatch',
        },
        {
          from: 'rule:fix-stack-review',
          to: 'rule:fix-stack-review',
          kind: 'trigger',
          label: 'any run',
        },
      ],
    };
    const { nodes, edges } = layout(p);
    const layer = (id: string) => nodes.find((n) => n.id === id)!.layer;
    expect(layer('taskspec:implement')).toBe(2);
    const same = edges.find(
      (e) =>
        e.from === 'rule:fix-stack-review' && e.to === 'taskspec:implement',
    )!;
    expect(same).toMatchObject({ back: false, anchor: 'start' });
    expect(edges.at(-1)).toMatchObject({ back: true, anchor: 'middle' });
  });
});

describe('labels', () => {
  it('parses node ids and drops labels that only repeat the event', () => {
    expect(parseNode('rule:a:b')).toEqual(['rule', 'a:b']);
    expect(
      edgeLabel({
        from: 'event:pr.opened',
        to: 'rule:x',
        kind: 'trigger',
        label: 'pr.opened',
      }),
    ).toBe('');
    expect(
      edgeLabel({
        from: 'event:*',
        to: 'rule:x',
        kind: 'trigger',
        label: 'any run',
      }),
    ).toBe('any run');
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
    expect(pipelinesOf('Rule', 'closed-gate', all)).toHaveLength(1);
    expect(pipelinesOf('TaskSpec', 'implement', all)).toHaveLength(1);
    expect(pipelinesOf('Rule', 'nope', all)).toHaveLength(0);
    expect(pipelinesOf('Queue', 'poc', all)).toHaveLength(0);
  });
});
