export default {
  partner: {
    admin: {
      invitations: 'Invitation codes',
      directory: 'Manage sites',
      search: 'Search name, address, site ID or email',
      owner: 'Owner',
      site: 'Site',
      customers: 'Customers',
      events: 'Activity',
      hostname: 'Host',
      customerCount: 'Customers',
      total: '{count} sites',
      running: '{count} active',
      state: 'State',
      since: 'Time',
      reason: 'Reason',
      suspend: 'Pause',
      resume: 'Resume',
      back: 'All sites',
      customer: 'Customer',
      account: 'Email',
      amount: 'Balance',
      concurrency: 'Default concurrency',
      rpm: 'Default requests per minute',
      activated: 'Enable',
      disabled: 'Disable',
      audit: 'Activity',
      actor: 'Actor',
      action: 'Action',
      before: 'Before',
      after: 'After',
      ip: 'Source IP',
      scopes: 'Registration',
      defaults: 'Customer defaults',
      check: 'Review',
      first: 'Previous',
      last: 'Next',
      noRows: 'No entries',
      retry: 'Retry',
      confirmClose: 'Pause all partner sites',
      review: 'This pauses {sites} sites with {customers} customers.',
      closeText: 'Pause partner sites',
      closeHelp: 'Enter “{text}” and verify your identity. Individually paused sites will stay paused after reopening.',
      closeFailed: 'Could not load the impact. Try again.'
    },
    wallet: 'Top up',
    topUp: {
      shortcut: 'Quick top-up',
      balance: 'Site wallet balance',
      target: 'Top up the wallet for {site}',
      preview: 'Preview. You can buy and redeem site wallet codes here once billing is connected.',
      buy: 'Buy a code',
      store: 'Site store address pending',
      code: 'Site wallet code',
      paste: 'Paste the code for this site wallet',
      submit: 'Redeem',
      history: 'Site wallet activity',
      when: 'Date',
      amount: 'Amount credited',
      after: 'Balance after',
    },
    verification: {
      mail: 'Site email delivery',
      mailHint: 'Registration and email changes use this sender. Mail delivery requires a public server address and an encrypted connection.',
      smtp_host: 'SMTP host',
      smtp_port: 'Port',
      smtp_username: 'Username',
      smtp_password: 'App password',
      smtp_from: 'Sender address',
      smtp_from_name: 'Sender name',
      smtp_use_tls: 'Use implicit TLS (typically port 465). Otherwise use STARTTLS.',
      human: 'Human verification',
      humanHint: 'Use your own provider settings. Leave a secret blank to keep the saved value.',
      provider: 'Provider',
      none: 'None',
      turnstile: 'Cloudflare Turnstile',
      tencent: 'Tencent Captcha',
      aliyun: 'Alibaba Cloud CAPTCHA',
      register: 'Registration',
      login: 'Login',
      configured: 'Configured',
      turnstile_site_key: 'Site key',
      turnstile_secret_key: 'Secret key',
      tencent_captcha_app_id: 'App ID',
      tencent_captcha_region: 'Region',
      tencent_captcha_app_secret_key: 'App secret',
      tencent_captcha_cloud_secret_id: 'Cloud API ID',
      tencent_captcha_cloud_secret_key: 'Cloud API secret',
      aliyun_captcha_scene_id: 'Scene ID',
      aliyun_captcha_prefix: 'Prefix',
      aliyun_captcha_region: 'Region',
      aliyun_captcha_access_key_id: 'AccessKey ID',
      aliyun_captcha_access_key_secret: 'AccessKey secret',
    },
    registration: {
      registration_enabled: 'Allow registration',
      email_verify_enabled: 'Verify email',
      registration_email_suffix_whitelist: 'Allowed email suffixes',
      registration_email_domain_quota_enabled: 'Allow one account per domain outside the list',
      registration_overseas_verify_enabled: 'Overseas human verification',
      registration_overseas_email_verify_enabled: 'Overseas email verification',
      registration_repeat_ip_verify_enabled: 'Repeat IP verification',
      invitation_code_enabled: 'Require an invitation code',
      registration_email_blacklist: 'Blocked email addresses',
      registration_ip_blacklist: 'Blocked registration IPs',
      default_concurrency: 'Default concurrency',
      default_user_rpm_limit: 'Default requests per minute',
      captcha_scene_policy: 'Captcha'
    },
    invitations: {
      quantity: 'Quantity',
      issue: 'Generate codes',
      copy: 'Copy batch',
      export: 'Export all',
      cancel: 'Void selected',
      unused: 'Unused',
      used: 'Used by customer #{id}',
      void: 'Voided',
      confirm: 'Void the {count} selected invitations?',
      copyFailed: 'Copy failed. Copy the codes manually.',
      issued: 'Issued {count} invitations',
      canceled: 'Voided {count} invitations',
      copied: 'Copied',
      exportFailed: 'Export failed',
    },
    actions: {
      issue_invitations: 'Issued invitations',
      void_invitations: 'Voided invitations',
      create: 'Created site',
      brand: 'Edited branding',
      registration: 'Changed registration',
      pause: 'Suspended site',
      resume: 'Resumed site',
      enable_customer: 'Reactivated customer',
      disable_customer: 'Deactivated customer'
    },
    rechargeLeft: '{amount} CNY left',
    daysLeft: '{amount} days left',
    title: 'Partner site',
    policy: 'Site creation requirements',
    enable: 'Enable partner sites',
    either: 'Meet either the total top-up or the account age requirement to open a site.',
    recharge: 'Total top-ups (CNY)',
    days: 'Account age (days)',
    progress: 'Progress',
    create: 'Create site',
    home: 'Overview',
    settings: 'Site settings',
    active: 'Active',
    paused: 'Suspended',
    openSite: 'View my site',
    address: 'Test address',
    name: 'Site name',
    logo: 'Logo image URL',
    save: 'Save changes',
    saved: 'Site settings saved',
    refresh: 'Refresh',
    loadFailed: 'Could not load your site. Try again.',
    closed: 'New sites are disabled.',
    rechargeHint: 'Uses the total in the main admin panel, including codes and admin credits.',
    intro: 'Manage your site here once you qualify.',
    qualified: 'Ready to create your site',
    pausedAll: 'Partner sites have been paused by the main site.'
  },
  community: {
    settings: 'Site branding',
    notice: 'These details are public. Clearing the contact also hides help and reward messages. The signup message is independent.',
    kind: 'Contact method',
    none: 'Hide contact',
    qq_group: 'QQ group',
    qq: 'Personal QQ',
    wechat: 'WeChat',
    other: 'Other',
    label: 'Display name',
    account: 'Number or account',
    link: 'Contact link',
    qr_url: 'QR image URL',
    group_file_url: 'Group file instructions image URL',
    welcome: 'Sign-in and registration message',
    help: 'Quick start help',
    reward: 'Top-up message',
    signup: 'Signup message',
    preview: 'Preview',
    desktop: 'Desktop',
    mobile: 'Mobile',
    hidden: 'Contact hidden',
    clear: 'Clear branding',
    copyNumber: 'Copy account',
    copied: 'Account copied',
    scanToJoin: 'Show QR code',
    saveHint: 'On mobile, long-press to save the QR code',
    openLink: 'Open link',
    qrAlt: '{label} QR code'
  },
  batchImageGuide: {
    title: 'Batch Image Generation',
    description: 'Submit multiple prompts in one job and download the generated images when complete'
  },
  // Home Page
  home: {
    viewOnGithub: 'View on GitHub',
    viewDocs: 'View Documentation',
    docs: 'Docs',
    switchToLight: 'Switch to Light Mode',
    switchToDark: 'Switch to Dark Mode',
    dashboard: 'Dashboard',
    login: 'Login',
    getStarted: 'Get Started',
    goToDashboard: 'Go to Dashboard',
    // User-focused value proposition
    heroSubtitle: 'One Key, All AI Models',
    heroDescription: 'No need to manage multiple subscriptions. Access Claude, GPT, Gemini and more with a single API key',
    tags: {
      subscriptionToApi: 'Subscription to API',
      stickySession: 'Session Persistence',
      realtimeBilling: 'Pay As You Go'
    },
    // Pain points section
    painPoints: {
      title: 'Sound Familiar?',
      items: {
        expensive: {
          title: 'High Subscription Costs',
          desc: 'Paying for multiple AI subscriptions that add up every month'
        },
        complex: {
          title: 'Account Chaos',
          desc: 'Managing scattered accounts and API keys across different platforms'
        },
        unstable: {
          title: 'Service Interruptions',
          desc: 'Single accounts hitting rate limits and disrupting your workflow'
        },
        noControl: {
          title: 'No Usage Control',
          desc: "Can't track where your money goes or limit team member usage"
        }
      }
    },
    // Solutions section
    solutions: {
      title: 'We Solve These Problems',
      subtitle: 'Three simple steps to stress-free AI access'
    },
    features: {
      unifiedGateway: 'One-Click Access',
      unifiedGatewayDesc: 'Get a single API key to call all connected AI models. No separate applications needed.',
      multiAccount: 'Always Reliable',
      multiAccountDesc: 'Smart routing across multiple upstream accounts with automatic failover. Say goodbye to errors.',
      balanceQuota: 'Pay What You Use',
      balanceQuotaDesc: 'Usage-based billing with quota limits. Full visibility into team consumption.'
    },
    // Comparison section
    comparison: {
      title: 'Why Choose Us?',
      headers: {
        feature: 'Comparison',
        official: 'Official Subscriptions',
        us: 'Our Platform'
      },
      items: {
        pricing: {
          feature: 'Pricing',
          official: 'Fixed monthly fee, pay even if unused',
          us: 'Pay only for what you use'
        },
        models: {
          feature: 'Model Selection',
          official: 'Single provider only',
          us: 'Switch between models freely'
        },
        management: {
          feature: 'Account Management',
          official: 'Manage each service separately',
          us: 'Unified key, one dashboard'
        },
        stability: {
          feature: 'Stability',
          official: 'Single account rate limits',
          us: 'Multi-account pool, auto-failover'
        },
        control: {
          feature: 'Usage Control',
          official: 'Not available',
          us: 'Quotas & detailed analytics'
        }
      }
    },
    providers: {
      title: 'Supported AI Models',
      description: 'One API, Multiple Choices',
      supported: 'Supported',
      soon: 'Soon',
      claude: 'Claude',
      gemini: 'Gemini',
      antigravity: 'Antigravity',
      more: 'More'
    },
    // CTA section
    cta: {
      title: 'Ready to Get Started?',
      description: 'Sign up now and get free trial credits to experience seamless AI access',
      button: 'Sign Up Free'
    },
    footer: {
      allRightsReserved: 'All rights reserved.'
    }
  },

  // Key Usage Query Page
  keyUsage: {
    title: 'API Key Usage',
    subtitle: 'Enter your API Key to view real-time spending and usage status',
    placeholder: 'sk-ant-mirror-xxxxxxxxxxxx',
    query: 'Query',
    querying: 'Querying...',
    privacyNote: 'Your Key is processed locally in the browser and will not be stored',
    dateRange: 'Date Range:',
    dateRangeToday: 'Today',
    dateRange7d: '7 Days',
    dateRange30d: '30 Days',
    dateRange90d: '90 Days',
    dateRangeCustom: 'Custom',
    apply: 'Apply',
    used: 'Used',
    detailInfo: 'Detail Information',
    tokenStats: 'Token Statistics',
    dailyDetail: 'Daily Detail',
    modelStats: 'Model Usage Statistics',
    // Table headers
    date: 'Date',
    model: 'Model',
    requests: 'Requests',
    inputTokens: 'Input Tokens',
    outputTokens: 'Output Tokens',
    cacheCreationTokens: 'Cache Creation',
    cacheReadTokens: 'Cache Read',
    cacheWriteTokens: 'Cache Write',
    totalTokens: 'Total Tokens',
    cost: 'Cost',
    // Status
    quotaMode: 'Key Quota Mode',
    walletBalance: 'Wallet Balance',
    // Ring card titles
    totalQuota: 'Total Quota',
    limit5h: '5-Hour Limit',
    limitDaily: 'Daily Limit',
    limit7d: '7-Day Limit',
    limitWeekly: 'Weekly Limit',
    limitMonthly: 'Monthly Limit',
    // Detail rows
    remainingQuota: 'Remaining Quota',
    expiresAt: 'Expires At',
    todayExpires: '(expires today)',
    daysLeft: '({days} days)',
    usedQuota: 'Used Quota',
    resetNow: 'Resetting soon',
    subscriptionType: 'Subscription Type',
    billingType: 'Billing Type',
    subscriptionExpires: 'Subscription Expires',
    // Usage stat cells
    todayRequests: 'Today Requests',
    todayInputTokens: 'Today Input',
    todayOutputTokens: 'Today Output',
    todayTokens: 'Today Tokens',
    todayCacheCreation: 'Today Cache Creation',
    todayCacheRead: 'Today Cache Read',
    todayCost: 'Today Cost',
    rpmTpm: 'RPM / TPM',
    totalRequests: 'Total Requests',
    totalInputTokens: 'Total Input',
    totalOutputTokens: 'Total Output',
    totalTokensLabel: 'Total Tokens',
    totalCacheCreation: 'Total Cache Creation',
    totalCacheRead: 'Total Cache Read',
    totalCost: 'Total Cost',
    avgDuration: 'Avg Duration',
    // Messages
    enterApiKey: 'Please enter an API Key',
    querySuccess: 'Query successful',
    queryFailed: 'Query failed',
    queryFailedRetry: 'Query failed, please try again later',
    noDailyUsage: 'No daily usage data',
  },

  // Setup Wizard
  setup: {
    title: 'Sub2API Setup',
    description: 'Configure your Sub2API instance',
    database: {
      title: 'Database Configuration',
      description: 'Connect to your PostgreSQL database',
      host: 'Host',
      port: 'Port',
      username: 'Username',
      password: 'Password',
      databaseName: 'Database Name',
      sslMode: 'SSL Mode',
      passwordPlaceholder: 'Password',
      ssl: {
        disable: 'Disable',
        require: 'Require',
        verifyCa: 'Verify CA',
        verifyFull: 'Verify Full'
      }
    },
    redis: {
      title: 'Redis Configuration',
      description: 'Connect to your Redis server',
      host: 'Host',
      port: 'Port',
      username: 'Username (optional)',
      password: 'Password (optional)',
      database: 'Database',
      usernamePlaceholder: 'Leave empty for default user',
      passwordPlaceholder: 'Password',
      enableTls: 'Enable TLS',
      enableTlsHint: 'Use TLS when connecting to Redis (public CA certs)'
    },
    admin: {
      title: 'Admin Account',
      description: 'Create your administrator account',
      email: 'Email',
      password: 'Password',
      confirmPassword: 'Confirm Password',
      passwordPlaceholder: 'Min 8 characters',
      confirmPasswordPlaceholder: 'Confirm password',
      passwordMismatch: 'Passwords do not match'
    },
    ready: {
      title: 'Ready to Install',
      description: 'Review your configuration and complete setup',
      database: 'Database',
      redis: 'Redis',
      adminEmail: 'Admin Email'
    },
    status: {
      testing: 'Testing...',
      success: 'Connection Successful',
      testConnection: 'Test Connection',
      installing: 'Installing...',
      completeInstallation: 'Complete Installation',
      completed: 'Installation completed!',
      redirecting: 'Redirecting to login page...',
      restarting: 'Service is restarting, please wait...',
      timeout: 'Service restart is taking longer than expected. Please refresh the page manually.'
    }
  },

  // Common
}
