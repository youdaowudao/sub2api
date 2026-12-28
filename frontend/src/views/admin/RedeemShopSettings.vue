<template>
  <fieldset class="space-y-3 border-t border-gray-100 pt-4 dark:border-dark-700">
    <legend class="float-left text-sm font-semibold">{{ t('admin.settings.features.redeemPage.shops') }}</legend>
    <p class="clear-both pt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.settings.features.redeemPage.hint') }}</p>
    <div v-for="(key, index) in slots" :key="key" class="grid items-end gap-3 sm:grid-cols-[8rem_1fr_8rem]">
      <label class="flex min-h-10 cursor-pointer items-center gap-2 text-sm">
        <input v-model="shops.active" type="radio" name="redeem-shop" :value="index + 1" />
        {{ t('admin.settings.features.redeemPage.shop', { n: index + 1 }) }}
      </label>
      <label class="text-xs">
        {{ t('admin.settings.features.redeemPage.shopURL') }}
        <input v-model.trim="shops[key].url" type="url" placeholder="https://" class="input mt-1" />
      </label>
      <label class="text-xs">
        {{ t('admin.settings.features.redeemPage.rate') }}
        <input v-model.number="shops[key].fee_rate" type="number" min="0" step="any" class="input mt-1" />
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
