// Use the ledger precision for both the display and the exhaustion check.
const quotaFormatter = new Intl.NumberFormat('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 8 })

export function formatQuotaAmount(amount: number, symbol = '¥') {
  return Number.isFinite(amount) ? symbol + quotaFormatter.format(amount) : '—'
}

export function remainingQuota(limit: number, used: number, held = 0) {
  return Math.max(0, Number((limit - used - held).toFixed(8)))
}
