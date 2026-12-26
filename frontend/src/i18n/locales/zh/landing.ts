export default {
  partner: {
    admin: {
      invitations: '注册邀请码',
      directory: '分站管理',
      search: '搜索站名、测试地址、站号或邮箱',
      owner: '站长',
      site: '分站',
      customers: '客户',
      events: '操作记录',
      hostname: '网址',
      customerCount: '客户数',
      total: '共 {count} 站',
      running: '营业中 {count} 站',
      state: '状态',
      since: '时间',
      reason: '原因',
      suspend: '暂停',
      resume: '恢复',
      back: '返回分站列表',
      customer: '客户',
      account: '邮箱',
      amount: '余额',
      concurrency: '默认并发',
      rpm: '默认每分钟请求数',
      activated: '启用',
      disabled: '停用',
      audit: '操作记录',
      actor: '操作人',
      action: '操作',
      before: '变更前',
      after: '变更后',
      ip: '来源 IP',
      scopes: '注册设置',
      defaults: '新客户默认值',
      check: '核对',
      first: '上一页',
      last: '下一页',
      noRows: '暂无记录',
      retry: '重试',
      confirmClose: '确认关闭所有分站',
      review: '将暂停 {sites} 个站点，涉及 {customers} 名客户。',
      closeText: '关闭分站',
      closeHelp: '请输入「{text}」并完成身份验证。恢复后单独暂停的站仍保持暂停。',
      closeFailed: '读取停站影响失败，请重试。'
    },
    wallet: '充值',
    topUp: {
      shortcut: '快速充值',
      balance: '分站钱包余额',
      target: '给「{site}」的分站钱包充值',
      preview: '预览中。钱包接通后可在这里购买和兑换分站进货码。',
      buy: '购买兑换码',
      store: '本站进货码店铺地址待接入',
      code: '站长进货码',
      paste: '粘贴本站分站钱包的兑换码',
      submit: '兑换',
      history: '分站钱包充值记录',
      when: '时间',
      amount: '本次到账',
      after: '充值后余额',
    },
    verification: {
      mail: '本站注册发信',
      mailHint: '注册和换绑邮箱使用本站发件人。连接邮件服务器时会校验公网地址，并使用加密连接。',
      smtp_host: '邮件服务器',
      smtp_port: '端口',
      smtp_username: '发件账号',
      smtp_password: '邮箱授权码',
      smtp_from: '发件人邮箱',
      smtp_from_name: '发件人名称',
      smtp_use_tls: '连接时立即启用 TLS（常用端口 465）。关闭后使用 STARTTLS。',
      human: '人机验证',
      humanHint: '为本站填写服务商提供的配置。留空的密钥沿用已保存的值。',
      provider: '验证服务',
      none: '未选择',
      turnstile: 'Cloudflare Turnstile',
      tencent: '腾讯云验证码',
      aliyun: '阿里云验证码',
      register: '注册时验证',
      login: '登录时验证',
      configured: '已设置',
      turnstile_site_key: '站点公钥',
      turnstile_secret_key: '验证密钥',
      tencent_captcha_app_id: '应用 ID',
      tencent_captcha_region: '服务区域',
      tencent_captcha_app_secret_key: '应用密钥',
      tencent_captcha_cloud_secret_id: '云 API 身份 ID',
      tencent_captcha_cloud_secret_key: '云 API 访问密钥',
      aliyun_captcha_scene_id: '验证场景 ID',
      aliyun_captcha_prefix: '接入前缀',
      aliyun_captcha_region: '地域',
      aliyun_captcha_access_key_id: 'AccessKey ID',
      aliyun_captcha_access_key_secret: 'AccessKey 密钥',
    },
    registration: {
      registration_enabled: '开放注册',
      email_verify_enabled: '注册邮箱验证',
      registration_email_suffix_whitelist: '邮箱后缀白名单',
      registration_email_domain_quota_enabled: '白名单外每个后缀限一个账号',
      registration_overseas_verify_enabled: '海外人机验证',
      registration_overseas_email_verify_enabled: '海外邮箱验证',
      registration_repeat_ip_verify_enabled: '同 IP 重复注册验证',
      invitation_code_enabled: '注册需要邀请码',
      registration_email_blacklist: '邮箱黑名单',
      registration_ip_blacklist: '注册 IP 黑名单',
      default_concurrency: '默认并发',
      default_user_rpm_limit: '默认每分钟请求数',
      captcha_scene_policy: '人机验证'
    },
    invitations: {
      quantity: '生成数量',
      issue: '批量生成',
      copy: '复制本批',
      export: '导出全部',
      cancel: '作废所选',
      unused: '未使用',
      used: '客户 #{id} 已使用',
      void: '已作废',
      confirm: '要作废选中的 {count} 个邀请码吗？',
      copyFailed: '复制失败，请手动复制',
      issued: '已生成 {count} 个邀请码',
      canceled: '已作废 {count} 个邀请码',
      copied: '已复制',
      exportFailed: '导出失败',
    },
    actions: {
      issue_invitations: '生成邀请码',
      void_invitations: '作废邀请码',
      create: '开站',
      brand: '修改品牌',
      registration: '调整注册规则',
      pause: '暂停站点',
      resume: '恢复站点',
      enable_customer: '恢复客户',
      disable_customer: '停用客户'
    },
    rechargeLeft: '还差 {amount} 元',
    daysLeft: '还差 {amount} 天',
    title: '分站',
    policy: '分站开站条件',
    enable: '启用分站',
    either: '累计充值或注册天数，满足其中一项就可以开站。',
    recharge: '累计充值（元）',
    days: '注册天数',
    progress: '开站进度',
    create: '一键分站',
    home: '分站首页',
    settings: '站点设置',
    active: '营业中',
    paused: '已暂停',
    openSite: '查看我的网站',
    address: '测试地址',
    name: '站名',
    logo: 'Logo 图片地址',
    save: '保存设置',
    saved: '站点设置已保存',
    refresh: '刷新',
    loadFailed: '读取分站失败，请重试',
    closed: '当前已关闭新建分站',
    rechargeHint: '按主站后台的总充值统计，包含兑换码和管理员充值。',
    intro: '开站后，在这里管理自己的网站。',
    qualified: '已满足开站条件',
    pausedAll: '主站已暂停分站服务'
  },
  community: {
    settings: '站点品牌设置',
    notice: '以下内容会公开显示在本站。清空联系方式会同时隐藏求助和奖励提示。注册宣传语可单独填写。',
    kind: '联系方式',
    none: '隐藏联系方式',
    qq_group: 'QQ 群',
    qq: '个人 QQ',
    wechat: '微信',
    other: '其他',
    label: '显示名称',
    account: '号码或账号',
    link: '跳转链接',
    qr_url: '二维码图片地址',
    group_file_url: '群文件教程图片地址',
    welcome: '登录和注册页提示',
    help: '快速开始求助说明',
    reward: '充值旁的提示',
    signup: '首页注册宣传语',
    preview: '预览',
    desktop: '电脑',
    mobile: '手机',
    hidden: '已隐藏联系方式',
    clear: '清空品牌资料',
    copyNumber: '复制账号',
    copied: '已复制账号',
    scanToJoin: '查看二维码',
    saveHint: '手机可长按二维码保存',
    openLink: '打开链接',
    qrAlt: '{label}二维码'
  },
  batchImageGuide: {
    title: '图片批量生成',
    description: '一次提交多条提示词，任务完成后可统一下载图片结果'
  },
  // Home Page
  home: {
    viewOnGithub: '在 GitHub 上查看',
    viewDocs: '查看文档',
    docs: '文档',
    switchToLight: '切换到浅色模式',
    switchToDark: '切换到深色模式',
    dashboard: '控制台',
    login: '登录',
    getStarted: '立即开始',
    goToDashboard: '进入控制台',
    // 新增：面向用户的价值主张
    heroSubtitle: '一个密钥，畅用多个 AI 模型',
    heroDescription: '无需管理多个订阅账号，一站式接入 Claude、GPT、Gemini 等主流 AI 服务',
    tags: {
      subscriptionToApi: '订阅转 API',
      stickySession: '会话保持',
      realtimeBilling: '按量计费'
    },
    // 用户痛点区块
    painPoints: {
      title: '你是否也遇到这些问题？',
      items: {
        expensive: {
          title: '订阅费用高',
          desc: '每个 AI 服务都要单独订阅，每月支出越来越多'
        },
        complex: {
          title: '多账号难管理',
          desc: '不同平台的账号、密钥分散各处，管理起来很麻烦'
        },
        unstable: {
          title: '服务不稳定',
          desc: '单一账号容易触发限制，影响正常使用'
        },
        noControl: {
          title: '用量无法控制',
          desc: '不知道钱花在哪了，也无法限制团队成员的使用'
        }
      }
    },
    // 解决方案区块
    solutions: {
      title: '我们帮你解决',
      subtitle: '简单三步，开始省心使用 AI'
    },
    features: {
      unifiedGateway: '一键接入',
      unifiedGatewayDesc: '获取一个 API 密钥，即可调用所有已接入的 AI 模型，无需分别申请。',
      multiAccount: '稳定可靠',
      multiAccountDesc: '智能调度多个上游账号，自动切换和负载均衡，告别频繁报错。',
      balanceQuota: '用多少付多少',
      balanceQuotaDesc: '按实际使用量计费，支持设置配额上限，团队用量一目了然。'
    },
    // 优势对比
    comparison: {
      title: '为什么选择我们？',
      headers: {
        feature: '对比项',
        official: '官方订阅',
        us: '本平台'
      },
      items: {
        pricing: {
          feature: '付费方式',
          official: '固定月费，用不完也付',
          us: '按量付费，用多少付多少'
        },
        models: {
          feature: '模型选择',
          official: '单一服务商',
          us: '多模型随意切换'
        },
        management: {
          feature: '账号管理',
          official: '每个服务单独管理',
          us: '统一密钥，一站管理'
        },
        stability: {
          feature: '服务稳定性',
          official: '单账号易触发限制',
          us: '多账号池，自动切换'
        },
        control: {
          feature: '用量控制',
          official: '无法限制',
          us: '可设配额、查明细'
        }
      }
    },
    providers: {
      title: '已支持的 AI 模型',
      description: '一个 API，多种选择',
      supported: '已支持',
      soon: '即将推出',
      claude: 'Claude',
      gemini: 'Gemini',
      antigravity: 'Antigravity',
      more: '更多'
    },
    // CTA 区块
    cta: {
      title: '准备好开始了吗？',
      description: '注册即可获得免费试用额度，体验一站式 AI 服务',
      button: '免费注册'
    },
    footer: {
      allRightsReserved: '保留所有权利。'
    }
  },

  // Key Usage Query Page
  keyUsage: {
    title: 'API Key 用量查询',
    subtitle: '输入您的 API Key 以查看实时消费金额与使用状态',
    placeholder: 'sk-ant-mirror-xxxxxxxxxxxx',
    query: '查询',
    querying: '查询中...',
    privacyNote: '您的 Key 仅在浏览器本地处理，不会被存储',
    dateRange: '统计范围:',
    dateRangeToday: '今日',
    dateRange7d: '7 天',
    dateRange30d: '30 天',
    dateRange90d: '90 天',
    dateRangeCustom: '自定义',
    apply: '应用',
    used: '已使用',
    detailInfo: '详细信息',
    tokenStats: 'Token 统计',
    dailyDetail: '按日明细',
    modelStats: '模型用量统计',
    // Table headers
    date: '日期',
    model: '模型',
    requests: '请求数',
    inputTokens: '输入 Tokens',
    outputTokens: '输出 Tokens',
    cacheCreationTokens: '缓存创建',
    cacheReadTokens: '缓存读取',
    cacheWriteTokens: '缓存写入',
    totalTokens: '总 Tokens',
    cost: '费用',
    // Status
    quotaMode: 'Key 限额模式',
    walletBalance: '钱包余额',
    // Ring card titles
    totalQuota: '总额度',
    limit5h: '5 小时限额',
    limitDaily: '日限额',
    limit7d: '7 天限额',
    limitWeekly: '周限额',
    limitMonthly: '月限额',
    // Detail rows
    remainingQuota: '剩余额度',
    expiresAt: '过期时间',
    todayExpires: '(今日到期)',
    daysLeft: '({days} 天)',
    usedQuota: '已用额度',
    resetNow: '即将重置',
    subscriptionType: '订阅类型',
    billingType: '计费方式',
    subscriptionExpires: '订阅到期',
    // Usage stat cells
    todayRequests: '今日请求',
    todayInputTokens: '今日输入',
    todayOutputTokens: '今日输出',
    todayTokens: '今日 Tokens',
    todayCacheCreation: '今日缓存创建',
    todayCacheRead: '今日缓存读取',
    todayCost: '今日费用',
    rpmTpm: 'RPM / TPM',
    totalRequests: '累计请求',
    totalInputTokens: '累计输入',
    totalOutputTokens: '累计输出',
    totalTokensLabel: '累计 Tokens',
    totalCacheCreation: '累计缓存创建',
    totalCacheRead: '累计缓存读取',
    totalCost: '累计费用',
    avgDuration: '平均耗时',
    // Messages
    enterApiKey: '请输入 API Key',
    querySuccess: '查询成功',
    queryFailed: '查询失败',
    queryFailedRetry: '查询失败，请稍后重试',
    noDailyUsage: '暂无按日用量数据',
  },

  // Setup Wizard
  setup: {
    title: 'Sub2API 安装向导',
    description: '配置您的 Sub2API 实例',
    database: {
      title: '数据库配置',
      description: '连接到您的 PostgreSQL 数据库',
      host: '主机',
      port: '端口',
      username: '用户名',
      password: '密码',
      databaseName: '数据库名称',
      sslMode: 'SSL 模式',
      passwordPlaceholder: '密码',
      ssl: {
        disable: '禁用',
        require: '要求',
        verifyCa: '验证 CA',
        verifyFull: '完全验证'
      }
    },
    redis: {
      title: 'Redis 配置',
      description: '连接到您的 Redis 服务器',
      host: '主机',
      port: '端口',
      username: '用户名（可选）',
      password: '密码（可选）',
      database: '数据库',
      usernamePlaceholder: '默认用户留空',
      passwordPlaceholder: '密码',
      enableTls: '启用 TLS',
      enableTlsHint: '连接 Redis 时使用 TLS（公共 CA 证书）'
    },
    admin: {
      title: '管理员账户',
      description: '创建您的管理员账户',
      email: '邮箱',
      password: '密码',
      confirmPassword: '确认密码',
      passwordPlaceholder: '至少 8 个字符',
      confirmPasswordPlaceholder: '确认密码',
      passwordMismatch: '密码不匹配'
    },
    ready: {
      title: '准备安装',
      description: '检查您的配置并完成安装',
      database: '数据库',
      redis: 'Redis',
      adminEmail: '管理员邮箱'
    },
    status: {
      testing: '测试中...',
      success: '连接成功',
      testConnection: '测试连接',
      installing: '安装中...',
      completeInstallation: '完成安装',
      completed: '安装完成！',
      redirecting: '正在跳转到登录页面...',
      restarting: '服务正在重启，请稍候...',
      timeout: '服务重启时间超出预期，请手动刷新页面。'
    }
  },

  // Common
}
