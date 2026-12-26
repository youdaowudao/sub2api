<template>
  <div v-if="contact" class="qq-card" data-testid="qq-card">
    <div class="qq-icon">
      <img v-if="contact.isQQ" src="/brand/qq-penguin.png" alt="" />
      <Icon v-else name="chat" size="md" />
    </div>
    <div class="qq-text">
      <div class="qq-label">{{ contact.label }}</div>
      <div v-if="contact.account" class="qq-number">{{ contact.account }}</div>
    </div>
    <div class="qq-actions">
      <button v-if="contact.account" type="button" class="qq-pill" data-testid="qq-copy" @click="copyNumber">
        <Icon name="copy" size="sm" />
        {{ t('community.copyNumber') }}
      </button>
      <button v-if="contact.qr" type="button" class="qq-pill qq-pill-solid" data-testid="qq-scan" @click="showDialog = true">
        <svg width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <rect width="5" height="5" x="3" y="3" rx="1" />
          <rect width="5" height="5" x="16" y="3" rx="1" />
          <rect width="5" height="5" x="3" y="16" rx="1" />
          <path d="M21 16h-3a2 2 0 0 0-2 2v3M21 21v.01M12 7v3a2 2 0 0 1-2 2H7M3 12h.01M12 3h.01M12 16v.01M16 12h1M21 12v.01M12 21v-1" />
        </svg>
        {{ contact.scanText }}
      </button>
      <a v-if="contact.link" class="qq-pill" :href="contact.link" target="_blank" rel="noopener noreferrer" data-testid="qq-link">
        {{ t('community.openLink') }}
      </a>
    </div>
    <QqGroupDialog v-if="contact.qr" :brand="brand" :show="showDialog" @close="showDialog = false" />
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { SiteBrand } from '@/types'
import { useSiteContact } from '../siteContact'
import QqGroupDialog from './QqGroupDialog.vue'

const props = defineProps<{ brand?: SiteBrand | null }>()
const { contact, copyNumber } = useSiteContact(() => props.brand)
const { t } = useI18n()
const showDialog = ref(false)
</script>

<style scoped>
.qq-card {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px 14px;
  width: min(520px, 100%);
  margin-top: 34px;
  padding: 14px 14px 14px 16px;
  border-radius: 18px;
  text-align: left;
  background: rgba(255, 255, 255, 0.66);
  border: 1px solid rgba(15, 23, 42, 0.09);
  -webkit-backdrop-filter: blur(16px);
  backdrop-filter: blur(16px);
  box-shadow: 0 14px 36px -16px rgba(15, 23, 42, 0.24);
}

.qq-icon {
  display: flex;
  flex: none;
  align-items: center;
  justify-content: center;
  width: 48px;
  height: 48px;
  border-radius: 14px;
  background: #fff;
  border: 1px solid rgba(15, 23, 42, 0.08);
  box-shadow: 0 6px 14px -6px rgba(15, 23, 42, 0.25);
}

.qq-icon img {
  width: 30px;
  height: auto;
}

.qq-text {
  min-width: 0;
  overflow-wrap: anywhere;
  flex: 1 1 auto;
}

.qq-label {
  font-size: 13px;
  white-space: nowrap;
  color: #566275;
}

.qq-number {
  margin-top: 2px;
  font-size: 22px;
  font-weight: 800;
  line-height: 1.2;
  letter-spacing: 0.02em;
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
  color: #0b1220;
}

.qq-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-left: auto;
}

.qq-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 38px;
  padding: 0 14px;
  border-radius: 11px;
  font-size: 14px;
  font-weight: 650;
  white-space: nowrap;
  cursor: pointer;
  color: #0b1220;
  background: rgba(255, 255, 255, 0.92);
  border: 1px solid rgba(15, 23, 42, 0.09);
  transition: border-color 0.2s, opacity 0.2s;
}

.qq-pill:hover {
  border-color: rgb(var(--p600));
}

.qq-pill-solid {
  color: #f4f7fa;
  background: #0b1220;
  border-color: transparent;
}

.qq-pill-solid:hover {
  opacity: 0.88;
  border-color: transparent;
}

.dark .qq-card {
  background: rgba(15, 23, 42, 0.55);
  border-color: rgba(148, 163, 184, 0.15);
  box-shadow: 0 16px 40px -16px rgba(0, 0, 0, 0.75);
}

.dark .qq-label {
  color: #9aa6b8;
}

.dark .qq-number {
  color: #eef2f7;
}

.dark .qq-pill {
  color: #eef2f7;
  background: rgba(12, 19, 36, 0.92);
  border-color: rgba(148, 163, 184, 0.15);
}

.dark .qq-pill:hover {
  border-color: #2dd4bf;
}

.dark .qq-pill-solid {
  color: #030712;
  background: #eef2f7;
  border-color: transparent;
}

@media (max-width: 640px) {
  .qq-card {
    padding: 14px;
  }

  .qq-actions {
    width: 100%;
  }

  .qq-actions .qq-pill {
    flex: 1;
    justify-content: center;
  }
}
</style>
