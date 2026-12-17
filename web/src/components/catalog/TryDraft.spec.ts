import { afterEach, describe, expect, it, vi } from 'vitest';
import { flushPromises, type VueWrapper } from '@vue/test-utils';
import { http, HttpResponse } from 'msw';
import type { Schemas } from '@/api/client';
import { mountWithApp } from '@/__tests__/mount';
import { examples } from '@/mocks/examples';
import { server } from '@/mocks/node';
import { workItemDetails } from '@/mocks/workitems';
import TryDraft from './TryDraft.vue';

const RULE = `kind: Rule
metadata: { name: triage-outside-issues, labels: { pack: intake } }
spec:
  on: [issue.opened]
  where: "actor.tier == 'nobody'"
  actions:
    - dispatch: { taskSpec: triage, queue: triage }
`;
const draft = { path: 'rules/intake/triage-outside-issues.yaml', yaml: RULE };

let mounted: VueWrapper | undefined;

async function mountTry(d = draft) {
  const { wrapper } = await mountWithApp(TryDraft, {
    props: { draft: d },
    attachTo: document.body,
  });
  mounted = wrapper;
  return wrapper;
}

async function tryEvent(w: VueWrapper) {
  await w
    .get('[data-testid="dry-run-event"]')
    .setValue(JSON.stringify(workItemDetails[0]!.events[0]));
  await w.get('form').trigger('submit');
  await flushPromises();
}

afterEach(() => {
  mounted?.unmount();
  mounted = undefined;
  vi.restoreAllMocks();
});

describe('TryDraft', () => {
  it('evaluates the event with and without the draft and lists and highlights what changes', async () => {
    const bodies: Schemas['DryRunRequest'][] = [];
    server.use(
      http.post('/api/v1/catalog/dry-run', async ({ request }) => {
        bodies.push((await request.clone().json()) as Schemas['DryRunRequest']);
        return undefined;
      }),
    );
    const w = await mountTry();
    await tryEvent(w);
    expect(bodies.map((b) => b.drafts)).toEqual([undefined, [draft]]);
    expect(
      w.findAll('[data-testid="try-changes"] li').map((l) => l.text()),
    ).toEqual([
      'removed docs/triage-outside-issues: dispatch triage in triage (Allowed)',
      'removed docs/triage-outside-issues: set triage="running" (Allowed)',
    ]);
    const [loaded, drafted] = w.findAll('[data-testid="evaluation"]');
    expect(
      loaded!
        .findAll('[data-testid="decision"]')
        .map((d) => d.attributes('data-changed')),
    ).toEqual(['true', 'true']);
    expect(drafted!.findAll('[data-testid="decision"]')).toHaveLength(0);
  });

  it('highlights a changed decision, and says when nothing changes', async () => {
    const w = await mountTry({
      ...draft,
      yaml: RULE.replace(
        "actor.tier == 'nobody'",
        "actor.tier != 'maintainer' && !actor.isBot",
      ).replace('taskSpec: triage', 'taskSpec: implement'),
    });
    await tryEvent(w);
    expect(w.get('[data-testid="try-changes"]').text()).toContain(
      'docs/triage-outside-issues: dispatch triage in triage (Allowed) → dispatch implement in triage (Allowed)',
    );
    const [loaded, drafted] = w.findAll('[data-testid="evaluation"]');
    for (const e of [loaded!, drafted!])
      expect(
        e
          .findAll('[data-testid="decision"]')
          .map((d) => d.attributes('data-changed')),
      ).toEqual(['true', undefined]);

    const same = await mountTry({
      ...draft,
      yaml: RULE.replace(
        "actor.tier == 'nobody'",
        "actor.tier != 'maintainer' && !actor.isBot",
      ),
    });
    await tryEvent(same);
    expect(same.get('[data-testid="try-same"]').text()).toBe(
      'The draft changes nothing for this event.',
    );
  });

  it("shows the server's refusal of the drafts", async () => {
    server.use(
      http.post('/api/v1/catalog/dry-run', async ({ request }) => {
        const body = (await request.clone().json()) as Schemas['DryRunRequest'];
        if (!body.drafts) return undefined;
        return HttpResponse.json(
          {
            title: 'Bad Request',
            status: 400,
            code: 'invalid',
            detail: 'the drafts leave the catalog with errors',
            errors: [
              {
                field: 'drafts',
                message:
                  'rules/x.yaml:7: CAT200 TaskSpec "implemnt" does not exist',
              },
            ],
          },
          {
            status: 400,
            headers: { 'Content-Type': 'application/problem+json' },
          },
        );
      }),
    );
    const w = await mountTry();
    await tryEvent(w);
    expect(w.get('[data-testid="try-error"]').text()).toContain(
      'CAT200 TaskSpec "implemnt" does not exist',
    );
  });

  it('shows the offline fixtures command and copies it', async () => {
    const write = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, { clipboard: { writeText: write } });
    const w = await mountTry();
    expect(w.get('[data-testid="try-command"]').text()).toBe(
      'factory rules test --catalog catalog --base-catalog ../main/catalog',
    );
    await w.get('[data-testid="try-copy"]').trigger('click');
    await flushPromises();
    expect(write).toHaveBeenCalledWith(
      'factory rules test --catalog catalog --base-catalog ../main/catalog',
    );
    expect(w.get('[data-testid="try-fixtures"]').text()).toContain('Copied.');
    // What ../main/catalog is, and how to make it.
    expect(w.get('[data-testid="try-fixtures"]').text()).toContain(
      'is a checkout of main next to yours: git worktree add ../main main',
    );
  });

  it('says a draft that only moves a rule reorders, not that it changes nothing', async () => {
    server.use(
      http.post('/api/v1/catalog/dry-run', async ({ request }) => {
        const body = (await request.clone().json()) as Schemas['DryRunRequest'];
        if (!body.drafts) return undefined;
        const e = structuredClone(
          examples.get('dryRunCatalog') as Schemas['Evaluation'],
        );
        e.matches.reverse();
        return HttpResponse.json(e);
      }),
    );
    const w = await mountTry();
    await tryEvent(w);
    expect(w.find('[data-testid="try-same"]').exists()).toBe(false);
    expect(w.get('[data-testid="try-changes"]').text()).toBe(
      'reordered candidate rules: docs/triage-outside-issues, docs/triage-maintainer-issues → docs/triage-maintainer-issues, docs/triage-outside-issues',
    );
  });
});
