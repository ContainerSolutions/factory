<script setup lang="ts">
import { computed } from 'vue';
import InputText from '@/volt/InputText.vue';
import Select from '@/volt/Select.vue';
import Textarea from '@/volt/Textarea.vue';
import BuilderFrame from './BuilderFrame.vue';
import KVRows from './KVRows.vue';
import {
  actionsYaml,
  actionYaml,
  CARD_TYPES,
  readActions,
  mapRows,
  readYaml,
  rowsMap,
  rowText,
  rowValue,
  type ActionCard,
} from './builders';
import { appendAction, type Names } from './pickers';
import type { Reference } from './reference';

/**
 * A rule's `spec.actions` as cards, one per action, in order: add, remove, move up or down.
 * Dispatch: TaskSpec and Queue pickers, inputs as rows, its other fields as YAML values. Set:
 * state keys and values (from the RuleSets' stateKeys and stateValues) or `=CEL`. Notify: a
 * Template picker and its recipients. Cancel: TaskSpecs (one cancel action each). Effect: its op,
 * target, labels and other fields. The fields each type has come from the catalog reference; an
 * action with anything else is YAML on its own card. Each card's "?" opens its reference entry.
 */
const props = defineProps<{
  yaml: string;
  inputId: string;
  disabled?: boolean;
  names: Names;
  state: { keys: string[]; values: Record<string, string[]> };
  /** A TaskSpec's declared inputs, by name. */
  inputsOf: (taskSpec: string) => string[];
  reference: Reference | null;
  /** The Reference tab at a field path (a link). */
  refHref: (path: string) => string;
}>();
const emit = defineEmits<{ 'update:yaml': [text: string] }>();

const ruleFields = computed(
  () => props.reference?.kinds.find((k) => k.kind === 'Rule')?.fields ?? [],
);
/** Each type's fields, as the reference lists them (spec.actions[].<type>.<field>). */
const known = computed(() => {
  const out: Record<string, string[]> = {};
  for (const f of ruleFields.value) {
    const m = /^spec\.actions\[\]\.(\w+)\.(\w+)$/.exec(f.path);
    if (m) (out[m[1]!] ??= []).push(m[2]!);
  }
  return out;
});
const ops = computed(
  () =>
    ruleFields.value.find((f) => f.path === 'spec.actions[].effect.op')?.enum ??
    [],
);

const read = computed(() => readActions(props.yaml, known.value));
const cards = computed(() => (read.value.ok ? read.value.value : []));

function write(next: ActionCard[]): void {
  emit('update:yaml', actionsYaml(next, props.yaml));
}
function edit(i: number, f: (c: ActionCard) => void): void {
  const next = structuredClone(cards.value);
  f(next[i]!);
  write(next);
}
function move(i: number, by: number): void {
  const next = [...cards.value];
  const [c] = next.splice(i, 1);
  next.splice(i + by, 0, c!);
  write(next);
}
function setField(i: number, key: string, text: string): void {
  edit(i, (c) => {
    if (text.trim() === '') delete c.fields[key];
    else c.fields[key] = rowValue(text);
  });
}

/** A new action of a type, as the helpers add one (appendAction): the fields it needs. */
const skeleton: Record<string, Record<string, unknown>> = {
  dispatch: { dispatch: { taskSpec: '', queue: '' } },
  set: { set: { [props.state.keys[0] ?? 'key']: '' } },
  notify: { notify: { template: '', to: [{ item: 'primary' }] } },
  cancel: { cancel: { taskSpec: '' } },
  effect: { effect: { op: 'label.add', target: 'primary', labels: [] } },
};
function add(type: unknown): void {
  if (typeof type === 'string' && skeleton[type])
    emit('update:yaml', appendAction(props.yaml, skeleton[type]));
}

/** The fields a card shows as YAML values: those its type has beyond its own pickers. */
const own: Record<string, string[]> = {
  dispatch: ['taskSpec', 'queue', 'inputs'],
  notify: ['template'],
  cancel: ['taskSpec'],
  effect: ['op', 'target', 'labels'],
};
const others = (c: ActionCard) =>
  c.type === 'set'
    ? []
    : Object.keys(c.fields).filter((k) => !(own[c.type] ?? []).includes(k));
const absent = (c: ActionCard) =>
  (known.value[c.type] ?? []).filter(
    (k) => !(k in c.fields) && !(own[c.type] ?? []).includes(k),
  );
const isLabelOp = (c: ActionCard) => /^label\./.test(String(c.fields.op));
/**
 * An effect's labels as the box shows them: a list (or none) comma-separated; anything else
 * (a `=` expression) as written.
 */
const labelsText = (c: ActionCard) => {
  const l = c.fields.labels;
  if (l === undefined) return '';
  return Array.isArray(l) ? l.map(String).join(', ') : String(l);
};
/** The box's text as labels: `=…` stays the expression; else a list of names. */
function setLabels(i: number, text: string): void {
  const t = text.trim();
  edit(i, (x) => {
    if (!t) delete x.fields.labels;
    else if (t.startsWith('=')) x.fields.labels = t;
    else
      x.fields.labels = t
        .split(',')
        .map((l) => l.trim())
        .filter(Boolean);
  });
}

/** A YAML card's text, written back as its action when it parses. */
function setYaml(i: number, text: string): void {
  const y = readYaml(text);
  // YAML that doesn't parse isn't written: the card shows the action as it is.
  if (!y.ok || y.value === undefined) return;
  edit(i, (c) => {
    c.raw = y.value;
    c.yaml = actionYaml(y.value);
  });
}
</script>

<template>
  <BuilderFrame
    :yaml="yaml"
    :reason="read.ok ? undefined : read.reason"
    :input-id="inputId"
    :disabled="disabled"
    testid="actions"
    @update:yaml="emit('update:yaml', $event)"
  >
    <ol class="flex flex-col gap-2" aria-label="Actions">
      <li
        v-for="(c, i) in cards"
        :key="i"
        class="rounded border border-ccf-200 p-2 dark:border-ccf-700"
        :data-testid="`action-${c.type}`"
      >
        <div class="mb-1 flex items-center gap-2 text-xs">
          <span class="font-mono font-semibold">{{ c.type }}</span>
          <a
            :href="refHref(`spec.actions[].${c.type}`)"
            target="_blank"
            rel="noopener"
            class="rounded-full border border-ccf-300 px-1.5 leading-4 dark:border-ccf-600"
            :aria-label="`About ${c.type}`"
            >?</a
          >
          <span class="grow" />
          <button
            type="button"
            :disabled="disabled || i === 0"
            :aria-label="`Move action ${i + 1} up`"
            @click="move(i, -1)"
          >
            ↑
          </button>
          <button
            type="button"
            :disabled="disabled || i === cards.length - 1"
            :aria-label="`Move action ${i + 1} down`"
            @click="move(i, 1)"
          >
            ↓
          </button>
          <button
            type="button"
            class="underline"
            :disabled="disabled"
            :aria-label="`Remove action ${i + 1}`"
            @click="write(cards.filter((_, j) => j !== i))"
          >
            remove
          </button>
        </div>
        <template v-if="c.yaml !== undefined">
          <Textarea
            :model-value="c.yaml"
            rows="2"
            spellcheck="false"
            class="w-full font-mono text-xs"
            :disabled="disabled"
            :aria-label="`Action ${i + 1} as YAML`"
            data-testid="action-yaml"
            @change="setYaml(i, ($event.target as HTMLTextAreaElement).value)"
          />
          <p class="text-xs text-amber-800 dark:text-amber-200">
            Shown as YAML: {{ c.why }}.
          </p>
        </template>
        <div v-else class="flex flex-col gap-1 text-xs">
          <template v-if="c.type === 'dispatch'">
            <label class="flex items-center gap-1">
              <span class="w-20 font-mono text-ccf-600 dark:text-ccf-400"
                >taskSpec</span
              >
              <Select
                :model-value="String(c.fields.taskSpec ?? '')"
                :options="names.TaskSpec"
                editable
                :aria-label="`Action ${i + 1}: TaskSpec`"
                placeholder="TaskSpec"
                class="w-64 font-mono text-xs"
                @update:model-value="
                  setField(i, 'taskSpec', String($event ?? ''))
                "
              />
            </label>
            <label class="flex items-center gap-1">
              <span class="w-20 font-mono text-ccf-600 dark:text-ccf-400"
                >queue</span
              >
              <Select
                :model-value="String(c.fields.queue ?? '')"
                :options="names.Queue"
                editable
                :aria-label="`Action ${i + 1}: Queue`"
                placeholder="Queue"
                class="w-64 font-mono text-xs"
                @update:model-value="setField(i, 'queue', String($event ?? ''))"
              />
            </label>
            <span class="font-mono text-ccf-600 dark:text-ccf-400">inputs</span>
            <KVRows
              :rows="mapRows(c.fields.inputs)"
              label="Input"
              :keys="inputsOf(String(c.fields.taskSpec ?? ''))"
              :disabled="disabled"
              testid="action-inputs"
              @update:rows="
                edit(
                  i,
                  (x) =>
                    (x.fields.inputs = rowsMap(
                      $event,
                      x.fields.inputs as Record<string, unknown>,
                    )),
                )
              "
            />
          </template>
          <KVRows
            v-else-if="c.type === 'set'"
            :rows="mapRows(c.fields)"
            label="Key"
            :keys="state.keys"
            :values="(k) => state.values[k] ?? []"
            :disabled="disabled"
            testid="action-set"
            @update:rows="
              edit(i, (x) => (x.fields = rowsMap($event, x.fields)))
            "
          />
          <label
            v-else-if="c.type === 'notify'"
            class="flex items-center gap-1"
          >
            <span class="w-20 font-mono text-ccf-600 dark:text-ccf-400"
              >template</span
            >
            <Select
              :model-value="String(c.fields.template ?? '')"
              :options="names.Template"
              editable
              :aria-label="`Action ${i + 1}: Template`"
              placeholder="Template"
              class="w-64 font-mono text-xs"
              @update:model-value="
                setField(i, 'template', String($event ?? ''))
              "
            />
          </label>
          <div
            v-else-if="c.type === 'cancel'"
            class="flex flex-wrap items-center gap-1"
          >
            <span
              v-for="(s, j) in c.specs"
              :key="s"
              class="flex items-center gap-1 rounded-full border border-ccf-300 px-2 font-mono dark:border-ccf-600"
              data-testid="action-cancel-spec"
            >
              {{ s }}
              <button
                type="button"
                :aria-label="`Don't cancel ${s}`"
                @click="edit(i, (x) => x.specs!.splice(j, 1))"
              >
                ×
              </button>
            </span>
            <Select
              :model-value="null"
              :options="names.TaskSpec.filter((s) => !c.specs!.includes(s))"
              filter
              placeholder="Cancel a TaskSpec…"
              :aria-label="`Action ${i + 1}: cancel a TaskSpec`"
              class="w-56 text-xs"
              @update:model-value="
                (s: unknown) => s && edit(i, (x) => x.specs!.push(String(s)))
              "
            />
          </div>
          <template v-else-if="c.type === 'effect'">
            <label class="flex items-center gap-1">
              <span class="w-20 font-mono text-ccf-600 dark:text-ccf-400"
                >op</span
              >
              <Select
                :model-value="String(c.fields.op ?? '')"
                :options="ops"
                filter
                :aria-label="`Action ${i + 1}: op`"
                class="w-56 font-mono text-xs"
                @update:model-value="setField(i, 'op', String($event ?? ''))"
              />
            </label>
            <label class="flex items-center gap-1">
              <span class="w-20 font-mono text-ccf-600 dark:text-ccf-400"
                >target</span
              >
              <InputText
                :model-value="String(c.fields.target ?? '')"
                placeholder="primary, a ref or =CEL"
                :aria-label="`Action ${i + 1}: target`"
                class="font-mono text-xs"
                @change="
                  setField(
                    i,
                    'target',
                    ($event.target as HTMLInputElement).value,
                  )
                "
              />
            </label>
            <label v-if="isLabelOp(c)" class="flex items-center gap-1">
              <span class="w-20 font-mono text-ccf-600 dark:text-ccf-400"
                >labels</span
              >
              <InputText
                :model-value="labelsText(c)"
                placeholder="comma-separated, or =CEL"
                :aria-label="`Action ${i + 1}: labels`"
                class="font-mono text-xs"
                data-testid="action-labels"
                @change="
                  setLabels(i, ($event.target as HTMLInputElement).value)
                "
              />
            </label>
          </template>
          <label
            v-for="k in others(c)"
            :key="k"
            class="flex items-center gap-1"
          >
            <span class="w-20 font-mono text-ccf-600 dark:text-ccf-400">{{
              k
            }}</span>
            <InputText
              :model-value="rowText(c.fields[k])"
              class="grow font-mono text-xs"
              :data-testid="`action-field-${k}`"
              @change="
                setField(i, k, ($event.target as HTMLInputElement).value)
              "
            />
          </label>
          <Select
            v-if="absent(c).length"
            :model-value="null"
            :options="absent(c)"
            :placeholder="`Add a ${c.type} field…`"
            :aria-label="`Action ${i + 1}: add a field`"
            class="w-56 self-start text-xs"
            @update:model-value="
              (k: unknown) => k && edit(i, (x) => (x.fields[String(k)] = ''))
            "
          />
        </div>
      </li>
    </ol>
    <Select
      :model-value="null"
      :options="[...CARD_TYPES]"
      placeholder="Add an action…"
      aria-label="Add an action"
      class="mt-2 w-56 text-xs"
      :disabled="disabled"
      data-testid="actions-add"
      @update:model-value="add"
    />
  </BuilderFrame>
</template>
