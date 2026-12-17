<script setup lang="ts">
import { computed, ref } from 'vue';
import SecondaryButton from '@/volt/SecondaryButton.vue';
import Select from '@/volt/Select.vue';
import { stateClause, type Names } from './pickers';

/**
 * A rule's helpers: add an action (dispatch, set, notify or cancel) with its references picked
 * from the catalog, and add a where condition on a state key. The state keys and values are
 * the rule's RuleSets' (stateKeys, stateValues). Each picker takes free text too.
 */
const props = defineProps<{
  names: Names;
  state: { keys: string[]; values: Record<string, string[]> };
  disabled?: boolean;
}>();
const emit = defineEmits<{
  action: [action: Record<string, unknown>];
  where: [clause: string];
}>();

const type = ref('dispatch');
const a = ref<Record<string, string>>({});
const key = ref('');
const value = ref('');

const types = ['dispatch', 'set', 'notify', 'cancel'];
const values = computed(() => props.state.values[key.value] ?? []);

/** The action the pickers make, or null while one it needs is empty. */
const action = computed<Record<string, unknown> | null>(() => {
  const v = a.value;
  switch (type.value) {
    case 'dispatch':
      return v.taskSpec && v.queue
        ? { dispatch: { taskSpec: v.taskSpec, queue: v.queue } }
        : null;
    case 'set':
      return key.value && value.value
        ? { set: { [key.value]: value.value } }
        : null;
    case 'notify':
      return v.template && v.group
        ? {
            notify: {
              template: v.template,
              to: [v.via ? { group: v.group, via: v.via } : { group: v.group }],
            },
          }
        : null;
    default:
      return v.taskSpec ? { cancel: { taskSpec: v.taskSpec } } : null;
  }
});

function add(): void {
  if (action.value) emit('action', action.value);
}
function addWhere(): void {
  if (key.value && value.value)
    emit('where', stateClause(key.value, value.value));
}
const pick = (field: string) => ({
  modelValue: a.value[field] ?? '',
  'onUpdate:modelValue': (v: unknown) =>
    (a.value = { ...a.value, [field]: String(v ?? '') }),
});
</script>

<template>
  <fieldset
    class="flex flex-col gap-3 rounded border border-ccf-200 p-3 text-xs dark:border-ccf-700"
    :disabled="disabled"
    data-testid="rule-helpers"
  >
    <legend class="px-1 font-medium text-ccf-600 dark:text-ccf-400">
      Helpers
    </legend>
    <div class="flex flex-wrap items-end gap-2">
      <Select
        v-model="type"
        :options="types"
        aria-label="Action type"
        data-testid="helper-type"
      />
      <template v-if="type === 'dispatch' || type === 'cancel'">
        <Select
          v-bind="pick('taskSpec')"
          :options="names.TaskSpec"
          editable
          placeholder="TaskSpec"
          aria-label="TaskSpec"
          data-testid="helper-taskSpec"
        />
      </template>
      <Select
        v-if="type === 'dispatch'"
        v-bind="pick('queue')"
        :options="names.Queue"
        editable
        placeholder="Queue"
        aria-label="Queue"
        data-testid="helper-queue"
      />
      <template v-if="type === 'notify'">
        <Select
          v-bind="pick('template')"
          :options="names.Template"
          editable
          placeholder="Template"
          aria-label="Template"
          data-testid="helper-template"
        />
        <Select
          v-bind="pick('group')"
          :options="names.Group"
          editable
          placeholder="Group"
          aria-label="Group"
          data-testid="helper-group"
        />
        <Select
          v-bind="pick('via')"
          :options="names.Provider"
          editable
          placeholder="via Provider (optional)"
          aria-label="Provider"
          data-testid="helper-via"
        />
      </template>
      <span v-if="type === 'set'" class="text-ccf-600 dark:text-ccf-400"
        >the state key and value below</span
      >
      <SecondaryButton
        size="small"
        label="Add action"
        :disabled="!action"
        data-testid="helper-add"
        @click="add"
      />
    </div>
    <div class="flex flex-wrap items-end gap-2">
      <Select
        v-model="key"
        :options="state.keys"
        editable
        placeholder="State key"
        aria-label="State key"
        data-testid="helper-key"
      />
      <Select
        v-model="value"
        :options="values"
        editable
        placeholder="Value"
        aria-label="State value"
        data-testid="helper-value"
      />
      <SecondaryButton
        size="small"
        label="Add to where"
        :disabled="!key || !value"
        data-testid="helper-where"
        @click="addWhere"
      />
      <span class="text-ccf-600 dark:text-ccf-400"
        >keys and values from the rule's RuleSets (stateKeys, stateValues)</span
      >
    </div>
  </fieldset>
</template>
