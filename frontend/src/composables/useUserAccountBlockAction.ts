import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { createUserAccountBlock, type UserAccountBlockItem } from '@/api/admin/settings'
import { useAppStore } from '@/stores/app'
import { formatDateTime } from '@/utils/format'
import { blockWriteErrorMessage } from '@/views/admin/settings/userAccountBlockErrors'

export function isUserAccountBlockID(value: unknown): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value > 0
}

export function useUserAccountBlockAction() {
  const { t } = useI18n()
  const appStore = useAppStore()
  const blocking = ref(false)

  function label(userID: number | null | undefined, accountID: number | null | undefined, userName?: string | null, accountName?: string | null) {
    return t('admin.ops.errorLog.blockAccount', {
      user: `${userName ? `${userName} ` : ''}#${userID}`,
      account: `${accountName ? `${accountName} ` : ''}#${accountID}`,
    })
  }

  async function block(userID: unknown, accountID: unknown): Promise<UserAccountBlockItem | undefined> {
    if (blocking.value || !isUserAccountBlockID(userID) || !isUserAccountBlockID(accountID)) return
    blocking.value = true
    try {
      const item = await createUserAccountBlock(userID, accountID)
      appStore.showSuccess(t('admin.ops.errorLog.blockAccountSuccess', { time: formatDateTime(item.expires_at) }))
      return item
    } catch (error) {
      const message = blockWriteErrorMessage(error, t, 'admin.ops.errorLog.blockAccountFailed')
      if (message) appStore.showError(message)
    } finally {
      blocking.value = false
    }
  }

  return { blocking, label, block }
}
