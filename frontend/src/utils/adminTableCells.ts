// Columns containing human-readable text. Numeric and interactive columns retain
// their original unbroken display; complex text slots can opt in explicitly.
const textColumns = new Set([
  'name', 'username', 'email', 'user', 'account', 'group', 'groups', 'title',
  'description', 'desc', 'notes', 'note', 'model', 'model_name', 'endpoint',
  'public-model', 'target', 'spec', 'pricing-model', 'file', 'host', 'address',
  'identity', 'message', 'details', 'preview', 'failure_reason', 'reason',
  'requested_model', 'upstream_model', 'route',
  'inviter', 'invitee', 'api_key', 'api-key', 'key', 'request_id', 'request-id',
  'upstream_request_id', 'upstream_task_id', 'task_id', 'user_agent', 'client_ip',
  'ip_address', 'ip', 'emails', 'rule', 'dimensions', 'conditions',
  'group_name', 'account_name', 'user_name', 'user_email', 'api_key_name',
  'order', 'out_trade_no', 'aff_code', 'code'
])

export function isAdminTextColumn(key: string): boolean {
  return textColumns.has(key) || key.startsWith('attr_')
}
