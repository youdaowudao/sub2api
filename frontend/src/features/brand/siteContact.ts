import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { SiteBrand } from '@/types'
import { sanitizeUrl } from '@/utils/url'
import { useClipboard } from '@/composables/useClipboard'

function brandImage(raw?: string) {
  const value = raw?.trim() || ''
  return sanitizeUrl(value, {
    allowRelative: true,
    allowDataUrl: /^data:image\/(?:png|jpeg|gif|webp);base64,[A-Za-z0-9+/]+=*$/.test(value)
  })
}

export function useSiteContact(source: () => SiteBrand | null | undefined) {
  const { t } = useI18n()
  const contact = computed(() => {
    const brand = source()
    if (!brand?.kind || !['qq_group', 'qq', 'wechat', 'other'].includes(brand.kind)) return null
    const account = brand.account?.trim() || ''
    const link = sanitizeUrl(brand.link || '')
    const qr = brandImage(brand.qr_url)
    const label = brand.label?.trim() || (brand.kind === 'other' ? (qr ? t('community.contactName') : '') : t('community.' + brand.kind))
    if (!label || !(account || link || qr)) return null
    const groupFile = brand.kind === 'qq_group'
      ? brandImage(brand.group_file_url) : ''
    return {
      label, account, link, qr, groupFile,
      scanText: t('community.scanToAdd'),
      isQQ: brand.kind === 'qq' || brand.kind === 'qq_group',
      help: brand.help?.trim(),
      reward: brand.reward?.trim(),
      welcome: brand.welcome?.trim()
    }
  })

  function copyNumber() {
    const account = contact.value?.account
    if (account) void useClipboard().copyToClipboard(account, t('community.copied'))
  }
  return { contact, copyNumber }
}
