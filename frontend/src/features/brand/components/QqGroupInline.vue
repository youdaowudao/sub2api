<template>
  <div v-if="contact" class="qq-inline" data-testid="qq-inline">
    <span class="qq-tile">
      <img v-if="contact.isQQ" src="/brand/qq-penguin.png" alt="" />
      <Icon v-else name="chat" size="md" />
    </span>
    <div class="qq-body">
      <div class="qq-line1">
        <span class="qq-join">{{ contact.label }}</span>
        <button
          type="button"
          v-if="contact.account"
          class="qq-num"
          :title="t('community.copyNumber')"
          data-testid="qq-copy"
          @click="copyNumber"
        >
          {{ contact.account }}
        </button>
      </div>
      <div v-if="contact.welcome" class="qq-line2">{{ contact.welcome }}</div>
    </div>
    <button v-if="contact.qr" type="button" class="qq-scan" data-testid="qq-scan" @click="showDialog = true">
      {{ contact.scanText }}
    </button>
    <a v-if="contact.link" class="qq-scan" :href="contact.link" target="_blank" rel="noopener noreferrer" data-testid="qq-link">
      {{ t('community.openLink') }}
    </a>
    <QqGroupDialog v-if="contact.qr" :brand="brand" :show="showDialog" @close="showDialog = false" />
  </div>
</template>

<script setup lang="ts">
import Icon from '@/components/icons/Icon.vue'
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { SiteBrand } from '@/types'
import { useSiteContact } from '../siteContact'
import QqGroupDialog from './QqGroupDialog.vue'

const props = defineProps<{ brand?: SiteBrand | null }>()
const { contact, copyNumber } = useSiteContact(() => props.brand)
const { t } = useI18n()
const showDialog = ref(false)
</script>

<style scoped>
.qq-inline {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
  margin-top: 16px;
  padding: 10px 10px 10px 12px;
  border-radius: 14px;
  text-align: left;
  background: rgb(var(--p600) / 0.09);
}

.qq-tile {
  display: flex;
  flex: none;
  align-items: center;
  justify-content: center;
  width: 40px;
  height: 40px;
  border-radius: 11px;
  background: #fff;
  box-shadow: 0 4px 10px -4px rgba(15, 23, 42, 0.22);
}

.qq-tile img {
  width: 25px;
  height: auto;
}

.qq-body {
  flex: 1;
  min-width: 0;
}

.qq-line1 {
  font-size: 14px;
  color: #334155;
  overflow-wrap: anywhere;
}

.qq-join {
  margin-right: 4px;
}

.qq-num {
  padding: 0;
  border: 0;
  border-bottom: 1px dashed #8a94a6;
  background: none;
  font: inherit;
  font-weight: 800;
  font-variant-numeric: tabular-nums;
  color: #0b1220;
  cursor: pointer;
}

.qq-num:hover {
  color: rgb(var(--p700));
  border-bottom-color: currentColor;
}

.qq-line2 {
  overflow-wrap: anywhere;
  margin-top: 2px;
  font-size: 13px;
  font-weight: 650;
  color: rgb(var(--p700));
}

.qq-scan {
  flex: none;
  height: 34px;
  padding: 0 12px;
  border: 0;
  border-radius: 10px;
  font-size: 13px;
  font-weight: 650;
  white-space: nowrap;
  cursor: pointer;
  color: #fff;
  background: #111827;
}

.qq-scan:hover {
  background: #1f2937;
}

.dark .qq-inline {
  background: rgba(45, 212, 191, 0.12);
}

.dark .qq-line1 {
  color: #cbd5e1;
}

.dark .qq-num {
  color: #eef2f7;
  border-bottom-color: #5f6b7f;
}

.dark .qq-num:hover,
.dark .qq-line2 {
  overflow-wrap: anywhere;
  color: #5eead4;
}

.dark .qq-scan {
  color: #111827;
  background: #fff;
}

.dark .qq-scan:hover {
  background: #e5e7eb;
}

@media (max-width: 420px) {
  .qq-inline {
    gap: 10px;
  }

  .qq-body {
    flex: 1 1 110px;
  }
}
</style>
