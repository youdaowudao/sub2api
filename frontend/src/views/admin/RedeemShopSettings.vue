<template>
  <fieldset class="grid min-w-0 gap-4 p-6 md:grid-cols-2" aria-labelledby="main-redeem-shops">
    <div
      v-for="(key, index) in slots"
      :key="key"
      :class="[
        'min-w-0 space-y-4 rounded-xl border p-4',
        shops.active === index + 1
          ? 'border-primary-400 bg-primary-50/40 dark:border-primary-500 dark:bg-primary-900/10'
          : 'border-gray-200 dark:border-dark-600'
      ]"
    >
      <label class="flex cursor-pointer items-center gap-2 text-sm font-semibold">
        <input v-model="shops.active" type="radio" name="redeem-shop" :value="index + 1" />
        {{ t('admin.settings.partner.shop', { n: index + 1 }) }}
      </label>
      <label class="block text-sm">
        {{ t('admin.settings.partner.shopURL') }}
        <input v-model.trim="shops[key].url" type="url" placeholder="https://" autocomplete="off" class="input mt-1" />
      </label>
      <label class="block text-sm">
        {{ t('admin.settings.partner.rate') }}
        <input v-model.number="shops[key].fee_rate" type="number" min="0" step="any" class="input mt-1 tabular-nums" />
      </label>
    </div>
  </fieldset>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { RedeemShops } from '@/api/admin/settings'

const { t } = useI18n()
const shops = defineModel<RedeemShops>({ required: true })
const slots = ['first', 'second'] as const
</script>
