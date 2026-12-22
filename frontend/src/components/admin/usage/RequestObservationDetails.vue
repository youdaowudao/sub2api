<template>
  <details v-if="observation" class="text-xs space-y-1">
    <summary class="cursor-pointer font-medium text-primary-600">
      {{ observation.client_transport.toUpperCase() }} → {{ observation.upstream_transport?.toUpperCase() ?? t(key + 'unknown') }}
      · {{ size(observation.body_bytes) }} · {{ t(key + 'images') }} {{ observation.input_images ?? t(key + 'unknown') }}
    </summary>
    <dl class="grid grid-cols-[auto_1fr] gap-x-2 gap-y-1 whitespace-normal">
      <template v-for="field in fields" :key="field[0]">
        <dt class="text-gray-500">{{ t(key + field[0]) }}</dt>
        <dd class="break-all">{{ field[1] }}</dd>
      </template>
    </dl>
    <div v-if="observation.memory_budget" class="rounded bg-amber-50 p-2 dark:bg-amber-900/20">
      <p class="font-medium">{{ t(key + 'requested') }} {{ size(observation.memory_budget.requested_bytes) }}</p>
      <p v-for="level in memoryLevels" :key="level.label" :class="level.exceeded ? 'font-bold text-rose-600' : ''">
        {{ t(key + level.label) }} {{ size(level.used) }} / {{ size(level.limit) }}
      </p>
    </div>
  </details>
  <span v-else class="text-xs text-gray-400">{{ t(key + 'unknown') }}</span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RequestObservation } from '@/types'

const props = defineProps<{ observation?: RequestObservation | null }>()
const { t } = useI18n()
const key = 'admin.usage.observation.'
const size = (n?: number) => n == null ? t(key + 'unknown') : n < 1024 ? n + ' B' : n < 1048576 ? (n / 1024).toFixed(1) + ' KiB' : (n / 1048576).toFixed(2) + ' MiB'
const ratio = (encoded?: number, decoded?: number) => encoded != null && decoded != null && decoded > 0 ? ' (' + (encoded / decoded * 100).toFixed(1) + '%)' : ''
const flag = (b?: boolean) => b == null ? t(key + 'unknown') : t(key + (b ? 'yes' : 'no'))
const fields = computed<[string, string | number][]>(() => {
  const o = props.observation
  if (!o) return []
  const rows: [string, string | number][] = [
    ['received', o.received_at ? new Date(o.received_at).toLocaleString() : t(key + 'unknown')],
    ['request', o.gateway_request_id ?? t(key + 'unknown')],
    ['body', size(o.body_bytes)],
    ...(o.client_transport === 'http' ? [['uploadTime', uploadTime(o)] as [string, string]] : []),
    ['items', o.input_items ?? t(key + 'unknown')],
    ['images', o.input_images ?? t(key + 'unknown')],
    ['inline', o.inline_images ?? t(key + 'unknown')],
    ['inlineSize', size(o.inline_image_bytes)],
    ['largest', size(o.max_inline_image_bytes)],
    ['previous', flag(o.has_previous_response)],
    ['compaction', flag(o.has_compaction_item)],
    ['outbound', size(o.upstream_body_bytes)],
    ['attempted', size(o.attempted_body_bytes)],
    ['attempts', o.send_attempts],
    ['retries', o.upstream_retries],
    ['switches', o.account_switches],
    ['replay', flag(o.send_attempts > 0 ? o.history_replay : undefined)],
  ]
  if (o.ws_turn != null) rows.push(['turn', o.ws_turn])
  if (o.replay_input_items != null) rows.push(['replayItems', o.replay_input_items])
  if (o.bridge_reason) rows.push(['bridge', t(key + o.bridge_reason)])
  if (o.inbound_encoding) rows.push(['inboundCompression', o.inbound_encoding + ' · ' + size(o.inbound_encoded_bytes) + ' → ' + size(o.inbound_decoded_bytes) + ratio(o.inbound_encoded_bytes, o.inbound_decoded_bytes)])
  if (o.upstream_encoding) rows.push(['outboundCompression', o.upstream_encoding + ' · ' + size(o.upstream_decoded_bytes) + ' → ' + size(o.upstream_encoded_bytes) + ratio(o.upstream_encoded_bytes, o.upstream_decoded_bytes)])
  if (o.failure_kind) rows.push(['failure', t(key + o.failure_kind)])
  if (o.failure_stage) rows.push(['phase', t(key + o.failure_stage)])
  if (o.ws_close_code != null) rows.push(['closeCode',o.ws_close_code])
  if (o.declared_bytes != null) rows.push(['declaredBytes',size(o.declared_bytes)])
  if (o.read_limit != null) rows.push(['readLimit', size(o.read_limit)])
  if (o.bytes_read != null) rows.push(['bytesRead', size(o.bytes_read)])
  return rows
})
function uploadTime(o: RequestObservation): string {
  const ms = o.upload_ms
  if (ms == null) return t(key + 'unknown')
  const duration = t(key + 'uploadSeconds', { seconds: (ms / 1000).toFixed(ms < 1000 ? 3 : 1) })
  const bytes = o.bytes_read ?? o.inbound_encoded_bytes ?? o.body_bytes
  if (ms <= 0 || bytes == null) return duration
  return duration + t(key + 'uploadSpeed', { speed: size(Math.round(bytes * 1000 / ms)) })
}
const memoryLevels = computed(() => {
  const m = props.observation?.memory_budget
  return m ? [
    { label: 'total', used: m.total_used, limit: m.total_limit, exceeded: m.total_exceeded },
    { label: 'ws', used: m.ws_used, limit: m.ws_limit, exceeded: m.ws_exceeded },
    { label: 'connection', used: m.connection_used, limit: m.connection_limit, exceeded: m.connection_exceeded },
    { label: 'user', used: m.user_used, limit: m.user_limit, exceeded: m.user_exceeded }
  ].filter(level => (level.limit ?? 0) > 0) : []
})
</script>
