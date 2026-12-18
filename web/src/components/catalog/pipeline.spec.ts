import { describe, expect, it } from 'vitest';
import { catalogPipelines } from '@/mocks/catalog';
import {
  gateText,
  layout,
  parseNode,
  pipelinesOf,
  readText,
  writeText,
  type Pipeline,
} from './pipeline';
import bumpsJSON from './testdata/ccf-bumps.pipeline.json';

const docsEpic = catalogPipelines.items[0]!;
/** The live catalog's ccf-bumps pipeline, as `factory catalog describe --format json` reads it. */
const bumps = bumpsJSON as Pipeline;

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

  it('draws a rule that reacts to any run once after each TaskSpec, marked ×N', () => {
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
