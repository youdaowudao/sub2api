<template>
  <Teleport to="body">
    <div v-if="open" class="redesign avatar-overlay">
      <div class="modal-mask avatar-modal" @click.self="$emit('close')">
        <div class="modal" role="dialog" aria-modal="true" :aria-label="t('profile.redesign.changeAvatar')" @keydown.esc="$emit('close')">
          <div class="modal-h"><h3>{{ t('profile.redesign.changeAvatar') }}</h3><button type="button" class="ic-btn" :aria-label="t('common.close')" :disabled="saving" @click="$emit('close')"><Icon name="x" size="sm" /></button></div>
          <div class="av-cur"><div class="av-lg"><img data-testid="profile-avatar-modal-preview" :src="preview" :alt="name" /></div><div><b>{{ name }}</b><small>{{ email }}</small></div></div>
          <div class="av-body">
            <section v-for="category in categories" :key="category" class="av-sec">
              <h4>{{ t('profile.redesign.avatarCategory.' + category) }}</h4>
              <div class="av-grid"><button v-for="item in avatarPresets.filter(p => p.cat === category)" :key="item.id" type="button" class="av-opt" :class="{ on: selected === item.url }" :aria-label="item.id" :aria-pressed="selected === item.url" :disabled="saving" @click="$emit('select', item.url)"><img :src="item.url" :alt="item.id" loading="lazy" /></button></div>
            </section>
            <details v-if="credits.length" class="av-credit"><summary>{{ t('profile.redesign.avatarCredit') }}</summary><p><template v-for="credit in credits" :key="credit">{{ credit }}<br /></template>{{ t('profile.redesign.otherAvatarCredits') }}</p></details>
          </div>
          <div class="modal-f">
            <label class="btn btn-sec btn-sm"><Icon name="upload" size="sm" />{{ t('profile.avatar.uploadAction') }}<input type="file" data-testid="profile-avatar-file-input" accept="image/*" class="hidden" :disabled="saving" @change="$emit('upload', $event)" /></label>
            <span class="hint hidden sm:inline">{{ t('profile.redesign.avatarUploadHint') }}</span>
            <span class="flex-1"></span>
            <button type="button" class="btn btn-sec btn-sm" :disabled="saving" @click="$emit('close')">{{ t('common.cancel') }}</button>
            <button type="button" data-testid="profile-avatar-save" class="btn btn-primary btn-sm" :disabled="saving || !selected" @click="$emit('save')">{{ saving ? t('common.loading') : t('common.save') }}</button>
          </div>
        </div>
      </div>
    </div>
  </Teleport>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { avatarPresets } from '@/utils/defaultAvatar'
defineProps<{ open: boolean; preview: string; selected: string; name: string; email: string; saving: boolean }>()
defineEmits<{ close: []; select: [url: string]; upload: [event: Event]; save: [] }>()
const { t } = useI18n()
const categories = ['animal', 'male', 'female']
const credits = [...new Set(avatarPresets.map(p => p.credit).filter(Boolean))]
</script>
