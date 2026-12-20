import overview from './overview'
import channels from './channels'
import accounts from './accounts'
import resources from './resources'
import ops from './ops'
import settings from './settings'
import audit from './audit'
import videoTasks from './videoTasks'
import videoRelay from './videoRelay'
import promptAudit from './promptAudit'
import plugins from './plugins'
import forkEmailSignupFilter from './forkEmailSignupFilter'

import checkin from './checkin'

export default {
  usageTableStats: {
    time: 'Statistics period',
    column: 'Period statistics',
    last30Minutes: 'Last 30 minutes',
    lastHour: 'Last hour',
    last3Hours: 'Last 3 hours',
    failed: 'Could not load statistics for {range}.',
    unavailable: 'Statistics are temporarily unavailable. Try again.',
    dateChanged: 'The statistics date changed. Refresh to load the new period.',
    groupUpstreamErrors: 'Upstream errors (by operations log group)',
    actualCost: 'Actual charges',
  },
  sort: { reset: "Restore original order", inputTokens: "Input tokens", outputTokens: "Output tokens", imageCount: "Image count", errorCount: "Error count", currentPage: "Sort current page", pickMetric: "Sort by", reverse: "Reverse sort", capacity: "Total capacity", running: "Current requests", name: "Name", queue: "Queued", load: "Load", hiddenColumn: "Sorted by {column} {arrow} (hidden column)", pageAndGlobal: "Current page: {local} {localArrow}; pagination: {global} {globalArrow}", loadFailed: "Sorting failed. Showing the previous results." },
  running: {
    title: "Running requests",
    capacityHint: "Running requests / account concurrency capacity (shared capacity is not a dedicated group limit). Click for details.",
    current: "Current requests",
    users: "Active users",
    longest: "Longest running",
    refreshInterval: "Refresh interval",
    paused: "Paused",
    seconds: "{seconds} s",
    openUsage: "View running usage",
    updatedAt: "Last updated {time}",
    refreshFailed: "Refresh failed; showing previous data:",
    preparing: "Preparing runtime data. Refresh shortly.",
    unavailable: "Runtime data is temporarily unavailable. Refresh shortly.",
    empty: "No running requests match these filters.",
    ungrouped: "Ungrouped",
    user: "User",
    key: "API key name",
    group: "Group",
    account: "Account",
    model: "Requested model",
    upstream: "Upstream model",
    modelTooLong: "Model name too long to display",
    unknownModel: "Pending / unavailable",
    kind: "Execution type",
    elapsed: "Elapsed",
    actions: "Records",
    finishedHint: "After a request finishes, its result may appear shortly in usage or error records.",
    viewAccounts: "View accounts",
    groupCurrent: "All current requests in group",
    otherModels: "{count} other models",
    filters: {
      user_id: "User ID",
      api_key_id: "API key ID",
      group_id: "Group ID",
      account_id: "Account ID",
      platform: "Platform",
      model: "Requested model",
      q: "Search name / #ID"
    },
    kinds: {
      request: "Request",
      ws_turn: "WS turn",
      live: "Live session",
      video_operation: "Video operation",
      token_count: "Token count",
      cache_operation: "Cache operation"
    }
  },
  checkin,
  ...overview,
  ...channels,
  ...accounts,
  ...resources,
  ...ops,
  ...settings,
  ...audit,
  ...videoTasks,
  ...videoRelay,
  ...promptAudit,
  ...plugins,
  ...forkEmailSignupFilter,
}
