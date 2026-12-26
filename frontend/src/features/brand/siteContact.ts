import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { SiteBrand } from '@/types'
import { sanitizeUrl } from '@/utils/url'
import { useClipboard } from '@/composables/useClipboard'

export function useSiteContact(source: () => SiteBrand | null | undefined) {
  const { t } = useI18n()
  const contact = computed(() => {
    const brand = source()
    if (!brand?.kind) return null
    const account = brand.account?.trim() || ''
    const link = sanitizeUrl(brand.link || '')
    const qr = sanitizeUrl(brand.qr_url || '', { allowRelative: true })
    const label = brand.label?.trim() || (brand.kind === 'other' ? '' : t('community.' + brand.kind))
    if (!label || !(account || link || qr)) return null
    const groupFile = brand.kind === 'qq_group'
      ? sanitizeUrl(brand.group_file_url || '', { allowRelative: true }) : ''
    return {
      label, account, link, qr, groupFile,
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
