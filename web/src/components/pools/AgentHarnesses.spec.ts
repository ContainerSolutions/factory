import { describe, expect, it } from 'vitest';
import { mount } from '@vue/test-utils';
import type { Schemas } from '@/api/client';
import { agents } from '@/mocks/pools';
import AgentHarnesses from './AgentHarnesses.vue';

const offers = agents[0]!.spec.capabilities.harnesses!;
const status = agents[0]!.status!.harnesses;
const now = new Date('2026-10-19T12:00:00Z');

const cells = (wrapper: ReturnType<typeof mount>) =>
  wrapper
    .findAll('[data-testid="harness-offer"]')
    .map((row) => row.findAll('td').map((td) => td.text()));

describe('AgentHarnesses', () => {
  it('shows each offer in order: version, auth, models with the default marked, efforts and its use', () => {
    const wrapper = mount(AgentHarnesses, { props: { offers, status, now } });
    expect(cells(wrapper)).toEqual([
      [
        'codex 0.46.0',
        'subscription',
        'gpt-5-codex(default)',
        'low, medium, high',
        '3 runs · 380,200 tokens',
      ],
      [
        'claude-code 2.1.3',
        'apiKey',
        'claude-sonnet-5-5claude-opus-5-5(default)',
        'low, medium, high, max',
        expect.stringMatching(
          /^throttled until .+ \(in 1 h 30 min\)1 of 10 runs · 50,000 of 10,000,000 tokens · \$2\.40 of \$10\.00 · 4% of 10% of the weekly plan$/,
        ),
      ],
    ]);
    expect(wrapper.findAll('[data-testid="harness-throttle"]')).toHaveLength(1);
    expect(wrapper.findAll('[data-testid="default-model"]')).toHaveLength(2);
  });

  it("shows a default model the offer doesn't list, and an offer with no models", () => {
    const odd: Schemas['HarnessOffer'][] = [
      { name: 'codex', models: ['gpt-5-codex'], defaultModel: 'gpt-5' },
      { name: 'claude-code' },
    ];
    const wrapper = mount(AgentHarnesses, { props: { offers: odd, now } });
    expect(cells(wrapper)).toEqual([
      ['codex', '', 'gpt-5-codex default: gpt-5', '', '0 runs · 0 tokens'],
      ['claude-code', '', 'none reported', '', '0 runs · 0 tokens'],
    ]);
  });

  it('says when there are no offers', () => {
    const wrapper = mount(AgentHarnesses, { props: { offers: [], now } });
    expect(wrapper.find('table').exists()).toBe(false);
    expect(wrapper.text()).toBe('No harness offers.');
  });
});
