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
    time: '统计时间',
    column: '时段统计',
    last30Minutes: '最近 30 分钟',
    lastHour: '最近 1 小时',
    last3Hours: '最近 3 小时',
    failed: '{range}统计加载失败。',
    unavailable: '统计数据暂不可用，请重试。',
    dateChanged: '统计日期已变更，请刷新。',
    groupUpstreamErrors: '上游错误（按运维记录分组）',
    actualCost: '实扣',
  },
  sort: { reset: "恢复原顺序", inputTokens: "输入 Token", outputTokens: "输出 Token", imageCount: "图片数量", errorCount: "错误次数", currentPage: "当前页排序", pickMetric: "选择排序指标", reverse: "反转排序", capacity: "总容量", running: "当前请求数", name: "名称", queue: "排队数", load: "负载", hiddenColumn: "当前按 {column} {arrow} 排序（该列已隐藏）", pageAndGlobal: "本页按 {local} {localArrow} 排序，分页按 {global} {globalArrow} 排序", loadFailed: "排序加载失败，仍显示上次结果" },
  running: {
    title: "运行中请求",
    capacityHint: "真实运行中请求 / 账号并发容量（共享容量不代表本组独享上限），点击查看运行明细",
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
