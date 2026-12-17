/**
 * User Groups API endpoints (non-admin)
 * Handles group-related operations for regular users
 */

import { apiClient, type SessionRequestOptions } from './client'
import type { Group } from '@/types'
import type { ImportApp } from '@/features/brand/config'

export type AutoConnectGroup = Pick<Group, 'id' | 'name' | 'platform'>

/**
 * Get available groups that the current user can bind to API keys
 * This returns groups based on user's permissions:
 * - Standard groups: public (non-exclusive) or explicitly allowed
 * - Subscription groups: user has active subscription
 * @returns List of available groups
 */
export async function getAvailable(options?: SessionRequestOptions): Promise<Group[]> {
  const { data } = await apiClient.get<Group[]>('/groups/available', options)
  return data
}

export async function getAutoConnectGroups(options?: SessionRequestOptions): Promise<Record<ImportApp, AutoConnectGroup | null>> {
  const { data } = await apiClient.get<Record<ImportApp, AutoConnectGroup | null>>('/groups/available', {
    ...options,
    params: { view: 'auto-connect' }
  })
  return data
}

/**
 * Get current user's custom group rate multipliers
 * @returns Map of group_id to custom rate_multiplier
 */
export async function getUserGroupRates(): Promise<Record<number, number>> {
  const { data } = await apiClient.get<Record<number, number> | null>('/groups/rates')
  return data || {}
}

export const userGroupsAPI = {
  getAvailable,
  getAutoConnectGroups,
  getUserGroupRates
}

export default userGroupsAPI
