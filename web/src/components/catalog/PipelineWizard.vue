<script setup lang="ts">
import { computed, onMounted, ref } from 'vue';
import type { Schemas } from '@/api/client';
import { useCatalogStore } from '@/stores/catalog';
import Button from '@/volt/Button.vue';
import InputText from '@/volt/InputText.vue';
import Message from '@/volt/Message.vue';
import SecondaryButton from '@/volt/SecondaryButton.vue';
import Select from '@/volt/Select.vue';
import Textarea from '@/volt/Textarea.vue';
import DiagnosticLine from './DiagnosticLine.vue';
import PipelineView from './PipelineView.vue';
import { findField } from './reference';
import { actionSummary } from './tryit';
import {
  addRepos,
  baseRuleSets,
  starterFixture,
  uncoveredBases,
  wizardFiles,
  type WizardFile,
  type WizardInput,
} from './wizard';

/**
 * A new pipeline in four steps: where (provider, repos), the shared rules (the base RuleSets
 * that already apply, the packs it selects, its order), its first rule (an act rule that
 * dispatches a TaskSpec, picked or new), and a review: every file it needs (the base
 * RuleSet's, when its scope must name the repos), validated together, the pipeline drawn, and
 * a starter fixture. It writes nothing: copy each file to
 * its path in the catalog's repository.
 */
const store = useCatalogStore();
onMounted(() => store.loadReference());
const steps = ['Where', 'Shared rules', 'First rule', 'Review'];
const step = ref(0);

const provider = ref('');
const repos = ref('');
const packs = ref<string[]>([]);
const order = ref('0');
const ruleSetName = ref('');
const ruleName = ref('');
const on = ref('issue.opened');
const where = ref('');
const taskSpec = ref('');
const queue = ref('');
const basedOn = ref('');
const description = ref('');
const environmentRef = ref('');

const names = (kind: Schemas['CatalogKind']) => store.namesOf(kind);
const repoList = computed(() =>
  repos.value
    .split(',')
    .map((r) => r.trim())
    .filter(Boolean),
);
const allPacks = computed(
  () =>
    [
      ...new Set(
        store.rules.map((r) => r.metadata.labels?.pack).filter(Boolean),
      ),
    ].sort() as string[],
);
const bases = computed(() =>
  baseRuleSets(store.ruleSets, store.pipelines, repoList.value),
);
// No base covers the repos: offer to add them to the first base's scope, as one more file.
const uncovered = computed(() =>
  bases.value.length
    ? undefined
    : uncoveredBases(store.ruleSets, store.pipelines, repoList.value)[0],
);
const extendBase = ref(true);
const baseEdit = ref<WizardFile | undefined>();
const baseEditError = ref('');

/** The base's file with the repos added (addRepos), read from the catalog. */
async function loadBaseEdit(): Promise<void> {
  baseEdit.value = undefined;
  baseEditError.value = '';
  const b = uncovered.value;
  if (!b || !extendBase.value) return;
  const path = store.fileOf('RuleSet', b.name);
  if (path) await store.loadFile(path);
  const text = path ? store.fileContents[path]?.content : undefined;
  const yaml = text ? addRepos(text, b.name, b.missing) : null;
  if (path && yaml) baseEdit.value = { path, yaml };
  else
    baseEditError.value = `Couldn't add the repos to ${b.name}'s file: add them to its spec.scope.repos yourself.`;
}
const events = computed(
  () => findField(store.reference, 'Rule', ['spec', 'on'])?.enum ?? [],
);
const isNewTaskSpec = computed(
  () => !!taskSpec.value && !names('TaskSpec').includes(taskSpec.value),
);

const input = computed<WizardInput>(() => {
  const p = store.providers.find(
    (v) => v.provider.metadata.name === provider.value,
  );
  const based = store.taskSpecs.find((t) => t.metadata.name === basedOn.value);
  return {
    provider: provider.value,
    providerLabels: p?.provider.metadata.labels ?? {},
    repos: repoList.value,
    packs: packs.value,
    order: Number(order.value) || 0,
    ruleSet: ruleSetName.value,
    rule: {
      name: ruleName.value,
      on: on.value
        .split(',')
        .map((e) => e.trim())
        .filter(Boolean),
      where: where.value,
      taskSpec: taskSpec.value,
      queue: queue.value,
    },
    newTaskSpec:
      isNewTaskSpec.value && based
        ? {
            basedOn: based,
            description: description.value,
            environmentRef: environmentRef.value,
          }
        : undefined,
    baseEdit: baseEdit.value,
  };
});

/** What the step still needs before Next. */
const missing = computed(() => {
  switch (step.value) {
    case 0:
      return !provider.value
        ? 'Pick a provider.'
        : !repoList.value.length
          ? 'Name at least one repo.'
          : '';
    case 2:
      if (!ruleSetName.value || !ruleName.value)
        return 'Name the RuleSet and the rule.';
      if (!input.value.rule.on.length || !taskSpec.value || !queue.value)
        return 'Pick the event, the TaskSpec and the queue.';
      return isNewTaskSpec.value && !basedOn.value
        ? 'Pick a TaskSpec to base the new one on.'
        : '';
    default:
      return '';
  }
});

const files = computed(() => wizardFiles(input.value));
const fixture = computed(() => starterFixture(input.value));
const validation = ref<Schemas['CatalogValidation'] | null>(null);
const failure = ref('');
const decisions = ref<Schemas['EvaluationDecision'][] | null>(null);
const copied = ref('');

async function next(): Promise<void> {
  step.value++;
  if (step.value === 3) {
    await loadBaseEdit();
    await validate();
  }
}

async function validate(): Promise<void> {
  validation.value = null;
  decisions.value = null;
  failure.value = '';
  const r = await store.validateDrafts(files.value);
  if (!r.ok) {
    failure.value = r.message;
    return;
  }
  validation.value = r.validation;
  if (!r.validation.valid) return;
  const d = await store.dryRun({
    event: fixture.value.event,
    drafts: files.value,
  });
  if (d.ok) decisions.value = d.evaluation.decisions;
  else failure.value = d.message;
}

const pipeline = computed(() =>
  validation.value?.pipelines.find((p) => p.ruleSet === ruleSetName.value),
);

async function copy(what: string, text: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(text);
    copied.value = `Copied ${what}.`;
  } catch {
    copied.value = "Couldn't copy: select the text and copy it yourself.";
  }
}
const json = (v: unknown) => `${JSON.stringify(v, null, 2)}\n`;
/** Updates the new case's golden only: --fixtures is its directory. */
const fixtureCommand = computed(
  () =>
    `factory rules test --catalog catalog --fixtures catalog/${fixture.value.dir} --update`,
);
</script>

<template>
  <div class="flex flex-col gap-4 text-sm" data-testid="pipeline-wizard">
    <ol class="flex flex-wrap gap-2 text-xs" aria-label="Steps">
      <li
        v-for="(s, i) in steps"
        :key="s"
        :aria-current="i === step ? 'step' : undefined"
        :class="[
          'rounded-full border px-3 py-1',
          i === step
            ? 'border-ccf-700 font-semibold dark:border-ccf-200'
            : 'border-ccf-300 text-ccf-600 dark:border-ccf-600 dark:text-ccf-400',
        ]"
      >
        {{ i + 1 }}. {{ s }}
      </li>
    </ol>

    <section v-if="step === 0" class="flex flex-col gap-3" aria-label="Where">
      <label class="flex flex-col gap-1">
        <span class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
          >Provider</span
        >
        <Select
          v-model="provider"
          :options="names('Provider')"
          placeholder="Pick a provider"
          class="max-w-sm"
          data-testid="wizard-provider"
        />
      </label>
      <label class="flex flex-col gap-1">
        <span class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
          >Repos — owner/repo or globs, comma-separated</span
        >
        <InputText
          v-model="repos"
          placeholder="compliance-framework/docs"
          class="max-w-xl font-mono text-xs"
          data-testid="wizard-repos"
        />
      </label>
    </section>

    <section
      v-else-if="step === 1"
      class="flex flex-col gap-3"
      aria-label="Shared rules"
    >
      <div data-testid="wizard-bases">
        <template v-if="!bases.length">
          <p class="text-ccf-600 dark:text-ccf-400">
            No RuleSet with a gate covers these repos: the new pipeline needs
            one (CAT1201), in its own rules or a base RuleSet's scope.
          </p>
          <label
            v-if="uncovered"
            class="mt-1 flex items-center gap-2"
            data-testid="wizard-extend"
          >
            <input
              v-model="extendBase"
              type="checkbox"
              data-testid="wizard-extend-base"
            />
            <span
              >Add <code>{{ uncovered.missing.join(', ') }}</code> to
              <code>{{ uncovered.name }}</code
              >'s scope, so its shared rules apply here too: its file is one
              more to copy.</span
            >
          </label>
        </template>
        <p v-for="b in bases" :key="b.name">
          <code>{{ b.name }}</code> (order {{ b.order }}) already applies here
          and brings <code>{{ b.rules.join(', ') }}</code
          >.
        </p>
      </div>
      <fieldset class="flex flex-col gap-1">
        <legend class="text-xs font-medium text-ccf-600 dark:text-ccf-400">
          Also select these rule packs
        </legend>
        <label v-for="p in allPacks" :key="p" class="flex items-center gap-2">
          <input
            v-model="packs"
            type="checkbox"
            :value="p"
            :data-testid="`wizard-pack-${p}`"
          />
          <code>{{ p }}</code>
        </label>
      </fieldset>
      <label class="flex flex-col gap-1">
        <span class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
          >Order — lower runs first among rules of equal priority; 0 unless two
          RuleSets tie (CAT1202)</span
        >
        <InputText
          v-model="order"
          type="number"
          class="w-24"
          data-testid="wizard-order"
        />
      </label>
    </section>

    <section
      v-else-if="step === 2"
      class="grid gap-3 md:grid-cols-2"
      aria-label="First rule"
    >
      <label class="flex flex-col gap-1">
        <span class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
          >RuleSet name</span
        >
        <InputText
          v-model="ruleSetName"
          class="font-mono text-xs"
          data-testid="wizard-ruleset"
        />
      </label>
      <label class="flex flex-col gap-1">
        <span class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
          >First rule (phase act) name</span
        >
        <InputText
          v-model="ruleName"
          class="font-mono text-xs"
          data-testid="wizard-rule"
        />
      </label>
      <label class="flex flex-col gap-1">
        <span class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
          >On — event types, comma-separated</span
        >
        <Select
          v-model="on"
          :options="events"
          editable
          class="font-mono text-xs"
          data-testid="wizard-on"
        />
      </label>
      <label class="flex flex-col gap-1">
        <span class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
          >Where (CEL, optional)</span
        >
        <Textarea
          v-model="where"
          rows="2"
          class="font-mono text-xs"
          data-testid="wizard-where"
        />
      </label>
      <label class="flex flex-col gap-1">
        <span class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
          >Dispatch TaskSpec — pick one, or type a new name</span
        >
        <Select
          v-model="taskSpec"
          :options="names('TaskSpec')"
          editable
          class="font-mono text-xs"
          data-testid="wizard-taskspec"
        />
      </label>
      <label class="flex flex-col gap-1">
        <span class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
          >Queue</span
        >
        <Select
          v-model="queue"
          :options="names('Queue')"
          editable
          class="font-mono text-xs"
          data-testid="wizard-queue"
        />
      </label>
      <template v-if="isNewTaskSpec">
        <label class="flex flex-col gap-1">
          <span class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
            >New TaskSpec {{ taskSpec }}: based on</span
          >
          <Select
            v-model="basedOn"
            :options="names('TaskSpec')"
            class="font-mono text-xs"
            data-testid="wizard-basedon"
          />
        </label>
        <label class="flex flex-col gap-1">
          <span class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
            >Its Environment (workspace.environmentRef)</span
          >
          <Select
            v-model="environmentRef"
            :options="names('Environment')"
            editable
            class="font-mono text-xs"
            data-testid="wizard-environment"
          />
        </label>
        <label class="flex flex-col gap-1 md:col-span-2">
          <span class="text-xs font-medium text-ccf-600 dark:text-ccf-400"
            >Its description</span
          >
          <InputText v-model="description" data-testid="wizard-description" />
        </label>
      </template>
    </section>

    <section v-else class="flex flex-col gap-4" aria-label="Review">
      <Message v-if="failure" severity="error" role="alert"
        >Couldn't check the files: {{ failure }}</Message
      >
      <Message
        v-if="baseEditError"
        severity="warn"
        role="status"
        data-testid="wizard-extend-error"
        >{{ baseEditError }}</Message
      >
      <Message
        v-if="validation"
        :severity="validation.valid ? 'success' : 'error'"
        role="status"
        data-testid="wizard-verdict"
      >
        {{
          validation.valid
            ? 'The files validate together with the catalog.'
            : `${validation.errors} errors: fix them in the steps before.`
        }}
      </Message>
      <ul
        v-if="validation?.diagnostics.length"
        class="list-disc ps-5 text-xs"
        data-testid="wizard-diagnostics"
      >
        <li v-for="(d, i) in validation.diagnostics" :key="i">
          <DiagnosticLine :diagnostic="d" with-file />
        </li>
      </ul>
      <div
        v-for="f in files"
        :key="f.path"
        class="flex flex-col gap-1"
        data-testid="wizard-file"
      >
        <div class="flex flex-wrap items-center gap-2">
          <code class="font-semibold">{{ f.path }}</code>
          <SecondaryButton
            size="small"
            label="Copy"
            @click="copy(f.path, f.yaml)"
          />
        </div>
        <pre
          class="overflow-x-auto rounded bg-ccf-50 p-2 text-xs dark:bg-ccf-900"
          >{{ f.yaml }}</pre
        >
      </div>
      <PipelineView v-if="pipeline" :pipeline="pipeline" />
      <div class="flex flex-col gap-1" data-testid="wizard-fixture">
        <h3 class="text-sm font-semibold">
          A starter fixture: {{ fixture.dir }}/
        </h3>
        <p class="text-xs text-ccf-600 dark:text-ccf-400">
          Copy both files into the catalog's <code>{{ fixture.dir }}</code
          >. This writes that case's <code>expected.json</code>, and only that
          one, from these decisions (a dry run with the files):
        </p>
        <div class="flex flex-wrap items-center gap-2">
          <code
            class="rounded bg-ccf-100 px-2 py-1 text-xs dark:bg-ccf-800"
            data-testid="wizard-fixture-command"
            >{{ fixtureCommand }}</code
          >
          <SecondaryButton
            size="small"
            label="Copy"
            data-testid="wizard-fixture-copy"
            @click="copy('the command', fixtureCommand)"
          />
        </div>
        <ul
          v-if="decisions"
          class="list-disc ps-5 text-xs"
          data-testid="wizard-decisions"
        >
          <li v-for="(d, i) in decisions" :key="i">
            <code>{{ d.ruleSet }}/{{ d.rule }}</code
            >: {{ actionSummary(d.action) }} ({{ d.rail.verdict }})
          </li>
          <li v-if="!decisions.length">
            No decision: check the rule's on and where.
          </li>
        </ul>
        <div class="flex flex-wrap gap-2">
          <SecondaryButton
            size="small"
            label="Copy event.json"
            @click="copy('event.json', json(fixture.event))"
          />
          <SecondaryButton
            size="small"
            label="Copy workitem.json"
            @click="copy('workitem.json', json(fixture.workItem))"
          />
        </div>
      </div>
      <p v-if="copied" class="text-xs" role="status">{{ copied }}</p>
    </section>

    <div
      class="flex flex-wrap items-center gap-2 border-t border-ccf-200 pt-3 dark:border-ccf-800"
    >
      <SecondaryButton
        v-if="step > 0"
        label="Back"
        data-testid="wizard-back"
        @click="step--"
      />
      <Button
        v-if="step < 3"
        label="Next"
        :disabled="!!missing"
        data-testid="wizard-next"
        @click="next"
      />
      <SecondaryButton
        v-else
        label="Validate again"
        data-testid="wizard-validate"
        @click="validate"
      />
      <span
        v-if="missing"
        class="text-xs text-ccf-600 dark:text-ccf-400"
        role="status"
        >{{ missing }}</span
      >
      <span class="ms-auto text-xs text-ccf-600 dark:text-ccf-400"
        >Nothing is saved here: the catalog changes through git.</span
      >
    </div>
  </div>
</template>
