<template>
  <div class="ml-auto flex flex-wrap items-center justify-end gap-2">
    <slot name="before"></slot>
    <slot name="after"></slot>
    <slot name="beforeCreate"></slot>
    <button type="button" data-testid="account-create" @click="$emit('create')" class="btn btn-primary btn-sm min-h-9">{{ t('admin.accounts.createAccount') }}</button>
    <slot name="afterCreate"></slot>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'

defineEmits(['create'])

const { t } = useI18n()
</script>
