type SortOrder = 'asc' | 'desc'

const descendingFirst = new Set([
  'id', 'user_id',
  'created_at', 'updated_at', 'last_used_at', 'last_active_at', 'used_at', 'settled_at',
  'last_checkin', 'first_checkin', 'first_date', 'last_date', 'date', 'started_at',
  'schedulable', 'balance', 'concurrency', 'account_count', 'requests', 'total_tokens',
  'total_days', 'total_amount', 'shared_ip_users', 'value', 'bonus_amount',
  'total_rebate', 'order_amount', 'pay_amount', 'amount', 'balance_after',
  'available_quota_after', 'frozen_quota_after', 'history_quota_after'
])

const ascendingFirst = new Set([
  'name', 'email', 'username', 'model', 'endpoint', 'group', 'account', 'user',
  'user_name', 'user_email', 'group_name', 'account_name', 'api_key_name',
  'requested_model', 'upstream_model',
  'api_key', 'inviter', 'invitee', 'title', 'message', 'ip',
  'priority', 'sort_order', 'display_order', 'expires_at', 'expiry'
])

/** Keep the original default for fields with no agreed semantic direction. */
export function adminFirstSortOrder(key: string, fallback: SortOrder): SortOrder {
  if (descendingFirst.has(key)) return 'desc'
  if (ascendingFirst.has(key)) return 'asc'
  return fallback
}
