import type { CustomMenuItem, User } from '@/types'

export function visibleCustomMenuItems(items: CustomMenuItem[] | undefined, user: Pick<User, 'enterprise_id'> | null | undefined, subsite = false) {
  return (items ?? []).filter(item => item.visibility === 'admin' || (
    (!user?.enterprise_id || item.show_for_enterprise !== false) &&
    (!subsite || item.show_for_partner !== false)
  ))
}
