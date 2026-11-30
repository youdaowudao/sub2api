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
  running: {
    title: "运行中请求",
    current: "当前请求",
    users: "使用人数",
    longest: "最长运行",
    refreshInterval: "刷新间隔",
    paused: "已暂停",
    seconds: "{seconds} 秒",
    openUsage: "查看运行中使用记录",
    updatedAt: "上次更新 {time}",
    refreshFailed: "刷新失败，正在显示上次数据：",
    preparing: "数据准备中，稍后刷新",
    unavailable: "实时数据暂不可用，稍后刷新",
    empty: "当前筛选下没有运行中的请求",
    ungrouped: "未分组",
    user: "用户",
    key: "API Key 名称",
    group: "分组",
    account: "账号",
    model: "请求模型",
    upstream: "上游模型",
    modelTooLong: "模型名超长，无法完整显示",
    unknownModel: "待确定 / 未提供",
    kind: "执行类型",
    elapsed: "已运行",
    actions: "相关记录",
    finishedHint: "请求已结束，结果可能稍后出现在使用记录或错误记录中。",
    viewAccounts: "查看账号",
    groupCurrent: "本组全部当前请求",
    otherModels: "其他 {count} 种模型",
    filters: {
      user_id: "用户 ID",
      api_key_id: "API Key ID",
      group_id: "分组 ID",
      account_id: "账号 ID",
      platform: "平台",
      model: "请求模型",
      q: "搜索名称 / #ID"
    },
    kinds: {
      request: "请求",
      ws_turn: "WS 请求轮次",
      live: "Live 会话",
      video_operation: "视频操作",
      token_count: "Token 计数",
      cache_operation: "缓存操作"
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
