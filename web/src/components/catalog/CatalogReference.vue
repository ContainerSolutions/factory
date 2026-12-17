<script setup lang="ts">
import { computed, nextTick, onMounted, ref, watch } from 'vue';
import { useCatalogStore } from '@/stores/catalog';
import InputText from '@/volt/InputText.vue';
import Message from '@/volt/Message.vue';
import { fieldKey, refId, search } from './reference';

/**
 * The catalog language, searchable: every kind's fields, the rule phases, the CEL variables
 * and functions, and the validation codes (`GET /catalog/reference`). `focus` (an entry's key,
 * from the URL) scrolls to that entry and marks it.
 */
const props = defineProps<{ focus?: string }>();

const store = useCatalogStore();
const query = ref('');

onMounted(async () => {
  await store.loadReference();
  await show(props.focus);
});
watch(() => props.focus, show);

/** Scrolls to the focused entry once it is drawn. */
async function show(key: string | undefined): Promise<void> {
  if (!key) return;
  query.value = '';
  await nextTick();
  document
    .getElementById(refId(key))
    ?.scrollIntoView?.({ block: 'center', behavior: 'smooth' });
}

const matches = computed(() =>
  store.reference ? search(store.reference, query.value) : null,
);
const empty = computed(
  () =>
    matches.value &&
    !matches.value.kinds.length &&
    !matches.value.phases.length &&
    !matches.value.variables.length &&
    !matches.value.functions.length &&
    !matches.value.codes.length,
);

/** Marks the focused entry. */
function mark(key: string): string {
  return key === props.focus
    ? 'rounded bg-amber-50 ring-2 ring-amber-400 dark:bg-amber-950'
    : '';
}
</script>

<template>
  <div class="flex flex-col gap-6 text-sm" data-testid="catalog-reference">
    <p class="text-ccf-600 dark:text-ccf-400">
      What a catalog can say, as this dispatcher reads it: each kind's fields,
      the rule phases, the CEL of <code>where</code> and <code>"="</code>
      values, and what each validation code means.
      <code>factory catalog reference</code> prints the same.
    </p>
    <InputText
      v-model="query"
      type="search"
      placeholder="Search fields, functions, codes…"
      aria-label="Search the reference"
      class="max-w-md"
      data-testid="reference-search"
    />
    <Message v-if="store.referenceError" severity="error" role="alert">
      Couldn't load the reference: {{ store.referenceError }}
    </Message>
    <p v-else-if="!matches" role="status">Loading…</p>
    <p v-else-if="empty" class="text-ccf-600 dark:text-ccf-400">
      Nothing matches “{{ query }}”.
    </p>

    <template v-if="matches">
      <section
        v-for="k in matches.kinds"
        :key="k.kind"
        :aria-labelledby="refId(`kind-${k.kind}`)"
        data-testid="reference-kind"
      >
        <h3 :id="refId(`kind-${k.kind}`)" class="text-base font-semibold">
          {{ k.kind }}
        </h3>
        <p class="mb-2 text-ccf-600 dark:text-ccf-400">{{ k.description }}</p>
        <dl class="flex flex-col gap-2">
          <div
            v-for="f in k.fields"
            :id="refId(fieldKey(k.kind, f.path))"
            :key="f.path"
            :class="['p-1', mark(fieldKey(k.kind, f.path))]"
            data-testid="reference-field"
          >
            <dt class="flex flex-wrap items-baseline gap-2">
              <code class="font-semibold">{{ f.path }}</code>
              <span class="text-xs text-ccf-600 dark:text-ccf-400"
                >{{ f.type }}{{ f.required ? ', required' : ''
                }}{{
                  f.default !== undefined
                    ? `, default ${JSON.stringify(f.default)}`
                    : ''
                }}</span
              >
            </dt>
            <dd class="ps-4">
              {{ f.description }}
              <span
                v-if="f.enum?.length"
                class="block text-xs text-ccf-600 dark:text-ccf-400"
                >One of: <code>{{ f.enum.join(', ') }}</code></span
              >
            </dd>
          </div>
        </dl>
      </section>

      <section v-if="matches.phases.length" aria-labelledby="ref-phases">
        <h3 id="ref-phases" class="text-base font-semibold">Phases</h3>
        <p class="mb-2 text-ccf-600 dark:text-ccf-400">
          Rules run gate, then record, act and notify; a priority orders them
          within their phase's band.
        </p>
        <dl class="flex flex-col gap-2">
          <div
            v-for="p in matches.phases"
            :id="refId(`phase:${p.name}`)"
            :key="p.name"
            :class="['p-1', mark(`phase:${p.name}`)]"
          >
            <dt>
              <code class="font-semibold">{{ p.name }}</code>
              <span class="ms-2 text-xs text-ccf-600 dark:text-ccf-400"
                >priority {{ p.band }}, default {{ p.default }}</span
              >
            </dt>
            <dd class="ps-4">{{ p.description }}</dd>
          </div>
        </dl>
      </section>

      <section
        v-if="matches.variables.length || matches.functions.length"
        aria-labelledby="ref-cel"
      >
        <h3 id="ref-cel" class="text-base font-semibold">CEL</h3>
        <dl class="flex flex-col gap-2">
          <div
            v-for="v in matches.variables"
            :id="refId(`cel:${v.name}`)"
            :key="v.name"
            :class="['p-1', mark(`cel:${v.name}`)]"
            data-testid="reference-variable"
          >
            <dt>
              <code class="font-semibold">{{ v.name }}</code>
              <span class="ms-2 text-xs text-ccf-600 dark:text-ccf-400">{{
                v.type
              }}</span>
            </dt>
            <dd class="ps-4">
              {{ v.description }}
              <details v-if="v.fields.length" class="text-xs">
                <summary class="cursor-pointer text-ccf-600 dark:text-ccf-400">
                  {{ v.fields.length }} fields
                </summary>
                <code class="block leading-5">{{ v.fields.join(', ') }}</code>
              </details>
            </dd>
          </div>
          <div
            v-for="f in matches.functions"
            :id="refId(`cel:${f.name}`)"
            :key="f.name"
            :class="['p-1', mark(`cel:${f.name}`)]"
            data-testid="reference-function"
          >
            <dt>
              <code class="font-semibold">{{ f.name }}</code>
            </dt>
            <dd class="ps-4">
              <code
                v-for="s in f.signatures"
                :key="s"
                class="block text-xs text-ccf-600 dark:text-ccf-400"
                >{{ s }}</code
              >
              {{ f.description }}
            </dd>
          </div>
        </dl>
      </section>

      <section v-if="matches.codes.length" aria-labelledby="ref-codes">
        <h3 id="ref-codes" class="text-base font-semibold">Validation codes</h3>
        <dl class="flex flex-col gap-2">
          <div
            v-for="c in matches.codes"
            :id="refId(c.code)"
            :key="c.code"
            :class="['p-1', mark(c.code)]"
            data-testid="reference-code"
          >
            <dt>
              <code class="font-semibold">{{ c.code }}</code>
              <span class="ms-2 text-xs text-ccf-600 dark:text-ccf-400"
                >{{ c.severities.join(' or ') }}, {{ c.phase }}</span
              >
            </dt>
            <dd class="ps-4">
              {{ c.summary }}
              <span class="block">Fix: {{ c.fix }}</span>
            </dd>
          </div>
        </dl>
      </section>
    </template>
  </div>
</template>
