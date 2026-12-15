<script setup lang="ts">
import type { Schemas } from '@/api/client';
import { formatTime } from '@/components/shared/format';
import { harnessUse, throttleUntil } from './pools';

// The offers in the agent's order: the dispatcher takes the first one available.
const props = defineProps<{
  offers: Schemas['HarnessOffer'][];
  status?: Record<string, Schemas['HarnessStatus']>;
  now: Date;
}>();

const throttle = (name: string) =>
  throttleUntil(props.status?.[name]?.throttledUntil, props.now);
</script>

<template>
  <div v-if="offers.length" class="max-w-full overflow-x-auto">
    <table class="w-full text-left text-sm">
      <caption class="sr-only">
        Harness offers
      </caption>
      <thead class="text-xs text-ccf-600 dark:text-ccf-400">
        <tr>
          <th scope="col" class="pr-3 font-medium">Harness</th>
          <th scope="col" class="pr-3 font-medium">Auth</th>
          <th scope="col" class="pr-3 font-medium">Models</th>
          <th scope="col" class="pr-3 font-medium">Reasoning effort</th>
          <th scope="col" class="font-medium">Use today</th>
        </tr>
      </thead>
      <tbody>
        <tr
          v-for="offer in offers"
          :key="offer.name"
          class="align-top"
          data-testid="harness-offer"
        >
          <td class="pr-3">
            {{ offer.name }}
            <span
              v-if="offer.version"
              class="text-xs text-ccf-600 dark:text-ccf-400"
              >{{ offer.version }}</span
            >
          </td>
          <td class="pr-3">{{ offer.auth ?? '' }}</td>
          <td class="pr-3">
            <ul v-if="offer.models?.length" role="list">
              <li
                v-for="model in offer.models"
                :key="model"
                class="font-mono text-xs"
              >
                {{ model
                }}<span
                  v-if="model === offer.defaultModel"
                  class="ml-1 font-sans text-ccf-600 dark:text-ccf-400"
                  data-testid="default-model"
                  >(default)</span
                >
              </li>
            </ul>
            <span v-else class="text-ccf-500">none reported</span>
            <p
              v-if="
                offer.defaultModel &&
                !offer.models?.includes(offer.defaultModel)
              "
              class="text-xs"
              data-testid="default-model"
            >
              default: <span class="font-mono">{{ offer.defaultModel }}</span>
            </p>
          </td>
          <td class="pr-3">{{ offer.reasoningEffort?.join(', ') ?? '' }}</td>
          <td data-testid="harness-use">
            <p
              v-if="throttle(offer.name).state === 'throttled'"
              data-testid="harness-throttle"
            >
              throttled until
              <time :datetime="throttle(offer.name).until">{{
                formatTime(throttle(offer.name).until)
              }}</time>
              <span class="text-xs text-ccf-600 dark:text-ccf-400">
                (in {{ throttle(offer.name).in }})</span
              >
            </p>
            <p class="text-xs">
              {{
                harnessUse(status?.[offer.name], offer.quota, now).join(' · ')
              }}
            </p>
          </td>
        </tr>
      </tbody>
    </table>
  </div>
  <p v-else class="text-sm text-ccf-500 dark:text-ccf-400">
    No harness offers.
  </p>
</template>
