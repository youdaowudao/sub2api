export type ProfileTab = 'checkin' | 'recharge' | 'account' | 'security' | 'notify' | 'enterprise'
export const profileTabs: ProfileTab[] = ['checkin', 'recharge', 'account', 'security', 'notify', 'enterprise']
export function validProfileTab(value: unknown, notify: boolean): value is ProfileTab {
  return typeof value === 'string' && profileTabs.includes(value as ProfileTab) && (value !== 'notify' || notify)
}
export function initialProfileTab(value: unknown, notify: boolean, checkinEnabled: boolean | undefined): ProfileTab {
  return validProfileTab(value, notify) ? value : checkinEnabled === false ? 'recharge' : 'checkin'
}
