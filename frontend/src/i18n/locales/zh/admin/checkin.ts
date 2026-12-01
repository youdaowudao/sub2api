export default {
  "activity":"签到活动",
  "activityOn":"已开启",
  "activityOff":"未开启",
  "repairConfig":"请在签到设置中修复配置，修复后活动保持关闭。",
  "reloadConfig":"重新加载配置",
  "captchaSettingsLink":"前往系统人机验证设置",
  "checkinSettingsLink":"前往签到管理",
  "title": "签到管理",
  "description": "查看签到发放、用户、明细和配置",
  "overview": "概览",
  "users": "用户统计",
  "records": "签到明细",
  "ips": "IP 聚合",
  "settings": "签到设置",
  "loadFailed": "加载失败，请重试",
  "empty": "暂无数据",
  "retry": "重试",
  "save": "保存",
  "saved": "签到配置已保存",
  "saveFailed": "保存失败",
  "invalidConfig": "签到配置异常，请重新保存",
  "captchaUnavailable": "未找到可用的人机验证配置，新用户将无法签到",
  "captchaProvider": "当前验证服务商",
  "none": "无",
  "today": "今日",
  "yesterday": "昨日",
  "last_7_days": "近 7 天",
  "last_30_days": "近 30 天",
  "all_time": "累计",
  "amount": "发放金额",
  "usersCount": "签到人数",
  "email_verifications": "邮箱验证签到次数",
  "trend": "每日签到趋势",
  "days": "近 {count} 天",
  "search": "邮箱 / 用户名 / ID",
  "all": "全部",
  "date_from": "起始日期",
  "date_to": "结束日期",
  "min_users": "最少账号数",
  "viewRecords": "查看明细",
  "manageUser": "用户管理",
  "user_id": "用户 ID",
  "email": "邮箱",
  "username": "用户名",
  "status": "状态",
  "r": "签到口径累计充值",
  "tier": "用户类型",
  "total_days": "签到天数 / 次数",
  "total_amount": "累计领取",
  "first_checkin": "首次签到",
  "last_checkin": "最近签到",
  "last_ip": "最近签到 IP",
  "shared_ip_users": "同 IP 其他账号数",
  "pending_email": "下一次需邮箱验证",
  "actions": "操作",
  "date": "签到日期",
  "created_at": "签到时间",
  "ip": "IP",
  "verification": "验证方式",
  "first_date": "首次日期",
  "last_date": "末次日期",
  "emails": "账号邮箱（最多 5 个）",
  "yes": "是",
  "no": "否",
  "filter": "筛选",
  "rewardPolicy": {
    "title": "分层奖励",
    "presetHelp": "保留老用户门槛，填入推荐的0.01～0.40元奖励范围、近期档位及集中程度，点击保存后生效。",
    "applyPreset": "应用推荐预设",
    "enabled": "按最近30天实充设置平均奖励",
    "enabledHelp": "所有老用户都有基础奖励，最近没有充值也可签到；近期实充仅影响奖励档位。按实际到账的充值本金统计，成功退款扣减，赠送、兑换码及人工加款不计近期档。关闭时使用原来的等概率随机奖励，已配置等级保留。",
    "activityOff": "活动未开启，以下仅为开启后的理论预期。",
    "draft": "未保存的预期",
    "uniformHelp": "分层奖励关闭，使用当前老用户奖励区间等概率抽取；以下分层参数暂不使用。",
    "uniformUnavailable": "奖励上下限无效，当前均匀奖励的预计金额无法计算。",
    "tierInactive": "分层未启用",
    "threshold": "最近30天实充金额区间（元）",
    "mean": "单次目标平均奖励（元）",
    "expected30": "满签30天预计奖励（元）",
    "meanRange": "当前可设置的单次平均奖励：{min}～{max} 元。",
    "rowExpected30": "第 {row} 档满签30天预计奖励",
    "expected30EditHelp": "单次和30天目标金额可双向编辑，30天金额须为0.30元的整数倍。配置有误时仍显示填写的目标金额。",
    "invalidExpected30": "请输入0～3000元之间、0.30元的整数倍；此次输入未应用，已恢复原值。",
    "expected30Unavailable": "请填写0～100元、最多两位小数的单次平均奖励，才能计算30天预计金额。",
    "baseThreshold": "首档从0开始，所有老用户均可领取",
    "baseUpperLabel": "不足以下金额（与下一档起点同步）",
    "baseAll": "及以上（所有老用户）",
    "boundaryPending": "下一档分界线待填写",
    "invalidBoundary": "第 {row} 档充值分界线不合法，请填写0～1000000元、最多两位小数的金额。",
    "rowThreshold": "第 {row} 档近期充值起始金额",
    "rowMean": "第 {row} 档平均奖励",
    "until": "不足 {amount} 元",
    "andAbove": "及以上",
    "removeTier": "删除",
    "removeRow": "删除第 {row} 档",
    "addTier": "添加档位",
    "concentration": "奖励集中程度",
    "concentrationHelp": "数值越大，奖励越靠近目标平均值，仍可能获得较高奖励；目标等于上下限时固定发放，不改变长期平均金额。",
    "previewHelp": "假设30次签到均处于该档的理论期望，实际每日金额随机、近期充值档位会变动，不是未来30天实际领取保证或上限。仅适用于老用户。",
    "invalidRange": "老用户奖励上下限不合法，请检查。",
    "invalidInput": "请检查目标平均奖励、集中程度及档位数量。",
    "invalidTier": "第 {row} 档金额或门槛不合法，请填写最多两位小数的有效金额。",
    "impossibleMean": "第 {row} 档的目标平均奖励必须在老用户最低与最高奖励之间，请调整目标或奖励上下限。",
    "thresholdOrder": "第 {row} 档起始金额必须大于上一档，请调整相邻分界线。",
    "meanOrder": "第 {row} 档平均奖励不能低于上一档，请调整。",
    "notSaved": "本次尚未保存。",
    "savedToggle": "开关已保存，其他草稿仍未保存。"
  },
  "groups": {
    "basic": "基础",
    "veteran": "老用户",
    "reward": "新用户奖励",
    "protection": "新用户防刷",
    "email": "邮箱验证"
  },
  "tiers": {
    "veteran": "老用户",
    "new_funded": "新用户 · 有入账",
    "new_unfunded": "新用户 · 无入账"
  },
  "verifications": {
    "none": "无",
    "captcha": "人机验证",
    "email": "邮箱验证"
  },
  "fields": {
    "enabled": {
      "label": "签到总开关",
      "help": "关闭后首页不显示签到，原仪表盘布局恢复。"
    },
    "veteran_threshold": {
      "label": "老用户门槛（元）",
      "help": "按签到口径累计充值判定，0 表示 R ≥ 0 即归为老用户。"
    },
    "veteran_min": {
      "label": "老用户最小奖励（元）",
      "help": "每次随机奖励下限，0 允许零奖励。"
    },
    "veteran_max": {
      "label": "老用户最大奖励（元）",
      "help": "每次随机奖励上限，不得小于下限。"
    },
    "newcomer_min": {
      "label": "新用户最小奖励（元）",
      "help": "累计金额未达指定金额前随机奖励下限。"
    },
    "newcomer_max": {
      "label": "新用户最大奖励（元）",
      "help": "累计金额未达指定金额前随机奖励上限，不得小于下限。"
    },
    "newcomer_cap": {
      "label": "新用户累计奖励界线（元）",
      "help": "累计达到此金额后改发固定小额；0 表示首次即固定。"
    },
    "newcomer_after_cap": {
      "label": "达到界线后的固定奖励（元）",
      "help": "每次固定发放该金额；0 表示不发余额。"
    },
    "newcomer_captcha": {
      "label": "新用户人机验证",
      "help": "关闭后新用户签到不需要人机验证。"
    },
    "min_account_age_days": {
      "label": "最少注册天数",
      "help": "满指定天数才可签到；0 表示不限。"
    },
    "ip_daily_limit": {
      "label": "同 IP 每日新用户上限",
      "help": "每天同 IP 最多签到账号数；0 表示不限。"
    },
    "email_verify_enabled": {
      "label": "邮箱验证总开关",
      "help": "关闭后任何用户都无需签到邮箱验证。"
    },
    "email_verify_first": {
      "label": "首次邮箱验证前签到次数",
      "help": "无入账新用户签满指定次数后，下次需要验证。"
    },
    "email_verify_every": {
      "label": "复验间隔",
      "help": "首次验证后允许签到的次数；0 表示只验一次。"
    },
    "email_verify_skip_reserved": {
      "label": "第三方登录且未绑定真实邮箱的用户免签到邮箱验证",
      "help": "开启后免签到邮箱验证；关闭后，到需要邮箱验证时须先绑定真实邮箱。其他签到验证和限制仍然适用。"
    }
  }
}
