// Synthetic data for the real-page group layout checks. No live credentials or services.
export function groupPickerFixtures() {
  const time = '2026-12-05T00:00:00Z'
  const future = '2100-12-31T00:00:00Z'
  const longName = 'Gemini 分组【缓存率70–80%】1x · ' + 'LongUnbrokenGroupName'.repeat(6)
  const group = (id, platform, extra = {}) => ({
    id, platform, name: longName + ' ' + id, description: 'Synthetic group description\nSecond line',
    status: 'active', subscription_type: 'standard', rate_multiplier: 1,
    is_exclusive: false, account_count: 1, sort_order: id, display_order: id,
    daily_limit_usd: 10, weekly_limit_usd: 50, monthly_limit_usd: 200,
    daily_limit: 10, weekly_limit: 50, monthly_limit: 200,
    image_rate_independent: false, image_rate_multiplier: 1,
    video_rate_independent: false, video_rate_multiplier: 1,
    peak_rate_enabled: false, peak_start: '09:00', peak_end: '18:00', peak_rate_multiplier: 2,
    long_context_pricing_enabled: false, claude_code_only: false, fallback_group_id_on_invalid_request: null,
    supported_model_scopes: [], model_allowlist: { enabled: false, models: [] },
    model_pricing: [], model_routing: {}, rpm_limit: 0, created_at: time, updated_at: time,
    ...extra,
  })
  const groups = [
    group(11, 'openai', { is_exclusive: true, peak_rate_enabled: true, allow_image_generation: true }),
    group(12, 'openai', { subscription_type: 'subscription' }),
    group(13, 'anthropic', { claude_code_only: true, fallback_group_id: 14, is_exclusive: true }),
    group(14, 'anthropic', { peak_rate_enabled: true }), group(31, 'gemini', { name: longName + ' 🤖🚀 31', allow_batch_image_generation: true }),
    group(41, 'antigravity', { display_category: 'image' }), group(51, 'grok'), group(61, 'kimi'),
  ]
  for (const id of [11, 12, 14, 41]) {
    const source = groups.find(group => group.id === id)
    groups.push({ ...source, id: id + 1000, name: 'Short ' + id, display_order: id + 1000, sort_order: id + 1000 })
  }
  groups.push(group(15, 'openai'))
  const admin = { id: 1, username: 'Fixture administrator', email: 'admin@example.invalid', role: 'admin', run_mode: 'standard', balance: 100, concurrency: 2, status: 'active', allowed_groups: groups.map(g => g.id), created_at: time }
  const user = { id: 2, username: 'Fixture user', email: 'user@example.invalid', role: 'user', balance: 100, concurrency: 2, status: 'active', allowed_groups: groups.filter(g => g.is_exclusive && g.subscription_type === 'standard').map(g => g.id), group_rates: { 11: 0.8 }, restrict_public_groups: false, notes: '', created_at: time }
  const subscription = { id: 71, user_id: 2, group_id: 12, group: groups[1], user: { id: 2, username: user.username, email: user.email },
    status: 'active', starts_at: time, expires_at: future, daily_usage_usd: 1,
    weekly_usage_usd: 2, monthly_usage_usd: 3, daily_window_start: time,
    weekly_window_start: time, monthly_window_start: time, created_at: time, updated_at: time }
  user.subscriptions = [subscription]
  const adminSubscription = { ...subscription, id: 171, user_id: 1, user: { id: 1, username: admin.username, email: admin.email } }
  const progress = { subscription_id: 71, daily: { used: 1, limit: 10, percentage: 10, reset_in_seconds: 3600 },
    weekly: { used: 2, limit: 50, percentage: 4, reset_in_seconds: 3600 },
    monthly: { used: 3, limit: 200, percentage: 1.5, reset_in_seconds: 3600 }, expires_at: future, days_remaining: 1000 }
  const key = { id: 23, key: 'fixture-only-placeholder-key', name: 'Fixture Key', user_id: 2,
    group_id: 11, group: groups[0], status: 'active', ip_whitelist: [], ip_blacklist: [],
    quota: 0, quota_used: 0, current_concurrency: 0, concurrency: 2, last_used_at: null,
    rate_limit_5h: 0, rate_limit_1d: 0, rate_limit_7d: 0, usage_5h: 0, usage_1d: 0, usage_7d: 0,
    expires_at: null, created_at: time, updated_at: time }
  const adminKey = { ...key, id: 123, user_id: 1, name: 'Fixture administrator key' }
  const geminiKey = { ...key, id: 24, name: 'Fixture Gemini Key', group_id: 31, group: groups[4] }
  const account = { id: 21, name: 'Fixture account', platform: 'openai', type: 'apikey', status: 'active',
    schedulable: true, priority: 1, concurrency: 2, current_concurrency: 0, rate_multiplier: 1,
    group_ids: groups.filter(g => g.platform === 'openai').map(g => g.id), groups: groups.filter(g => g.platform === 'openai'), extra: {}, proxy_id: null,
    credentials_status: { has_api_key: true }, credentials: { base_url: 'https://fixture.example.invalid', api_key: 'synthetic-placeholder' },
    created_at: time, updated_at: time, last_used_at: null, error_message: '',
    scheduler_scores: [{ group_id: 11, group_name: groups[0].name, base_score: 1, sticky_score: 1 }],
  }
  const usage = { id: 101, user_id: 2, user, api_key_id: 23, api_key: key, group_id: 11, group: groups[0],
    account_id: 21, account, model: 'fixture-model', upstream_model: 'fixture-model', platform: 'openai',
    request_id: 'fixture-request', input_tokens: 100, output_tokens: 10, cache_creation_tokens: 0,
    cache_read_tokens: 40, total_cost: 0.01, actual_cost: 0.008, account_cost: 0.005,
    duration_ms: 500, first_token_ms: 100, streaming: true, created_at: time, billing_type: 0 }
  const errorRow = { ...usage, group_name: groups[0].name, account_name: account.name,
    user_name: user.username, api_key_name: key.name, user_email: user.email, status_code: 400,
    upstream_status_code: 400, category: 'invalid_request', message: 'Synthetic validation error',
    error_message: 'Synthetic validation error', error_type: 'invalid_request',
    resolved: false, error_phase: 'upstream', retryable: false, members: [], request_body: '{}' }
  const page = items => ({ items, total: items.length, page: 1, page_size: 20, pages: items.length ? 1 : 0 })
  const settings = { site_name: 'Sub2API', registration_enabled: false, backend_mode_enabled: false,
    guide_enabled: false, available_channels_enabled: true, channel_monitor_enabled: true, custom_menu_items: [], subscription_enabled: true, payment_enabled: true,
    model_plaza_enabled: true, model_plaza_require_auth: false, redeem_page_enabled: true,
    risk_control_enabled: true, allow_user_view_error_requests: true, channel_monitor_mode: 'v2',
    server_utc_offset: 8, default_subscriptions: [{ group_id: 12, validity_days: 30 }],
    auth_source_default_email_grant_on_signup: true, auth_source_default_email_grant_on_first_bind: false,
    auth_source_default_email_subscriptions: [{ group_id: 12, validity_days: 30 }],
    quick_import_image_group_id: 11, quick_import_gpt_group_ids: [12],
    auth_source_defaults: { email: { enabled: true, subscriptions: [{ group_id: 12, validity_days: 30 }] } },
    smtp_host: '', payment_visible_methods: [], openai_passthrough_enabled: false,
  }
  const pricing = { billing_mode: 'token', input_price: 1, output_price: 2, cache_write_price: null,
    cache_read_price: 0.1, image_input_price: null, per_request_price: null, intervals: [] }
  const models = [{ name: 'fixture-model', platform: 'openai', pricing, official_pricing: null }]
  const channel = { id: 81, name: 'Fixture channel', description: 'Synthetic channel', status: 'active',
    group_ids: [11, 12], groups: groups.slice(0, 2), platform: 'openai', model_pricing: [],
    platforms: [{ platform: 'openai', groups: groups.slice(0, 2), supported_models: models }],
    model_mapping: {}, billing_model_source: 'manual', restrict_models: false, apply_pricing_to_account_stats: true,
    account_stats_pricing_rules: [{ name: 'Fixture rule', group_ids: [11], account_ids: [21], pricing: [] }],
    sections: [{ platform: 'openai', group_ids: [11, 12], model_pricing: [], model_mapping: {},
      account_stats_rules: [{ name: 'Fixture rule', group_ids: [11], account_ids: [] }] }], created_at: time, updated_at: time }
  const plan = { id: 91, name: 'Fixture subscription', group_id: 12, group_name: groups[1].name,
    group_platform: 'openai', group: groups[1], price: 5, original_price: 6, validity_days: 30, validity_unit: 'day', description: 'Synthetic subscription plan', for_sale: true,
    enabled: true, status: 'active', sort_order: 1, features: [], currency: 'USD',
    daily_limit_usd: 10, weekly_limit_usd: 50, monthly_limit_usd: 200, rate_multiplier: 1, created_at: time }
  const latency = { sample_count: 10, p50_ms: 50, p95_ms: 100, avg_ms: 60 }
  const metrics = { success_requests: 9, error_requests: 1, request_count: 10, token_count: 100,
    rpm: 1, tpm: 10, error_rate: 0.1, cache_rate: 0.8, cache_rate_numerator: 80,
    cache_rate_denominator: 100, ttft: latency, duration: latency }
  const health = { overall: 'healthy', error_rate: 'healthy', ttft: 'healthy', score: 90, minimum_sample: 1 }
  const coverage = { requested_start: time, requested_end: time, coverage_start: time, data_through: time,
    computed_at: time, aggregation_lag_seconds: 0, coverage_complete: true, bootstrap: { active: false, progress_percent: 100 } }
  const monitorConfig = { version: 1, enabled: true, refresh_interval_seconds: 300,
    platforms: [{ platform: 'openai', enabled: true, models: ['fixture-model'] }], group_ids: [11],
    health_thresholds: { minimum_sample: 1, warning_error_rate: 0.2, critical_error_rate: 0.5,
      target_ttft_ms: 100, warning_ttft_ms: 200, critical_ttft_ms: 500,
      warning_cache_rate: 0.5, critical_cache_rate: 0.1, error_weight: 1, ttft_weight: 1, cache_weight: 1 }, ignored_error_categories: [] }
  const promptConfig = { enabled: true, blocking_enabled: false, blocking_latest_turn_only: false,
    store_pass_events: true, effective_mode: 'async_audit', strategy: 'priority', worker_count: 1,
    queue_capacity: 10, scanners: [], all_groups: false, group_ids: [11], endpoints: [],
    config_version: 1, updated_at: time, updated_by: 1, change_summary: '' }
  const promptEvent = { id: 111, job_id: 1, snapshot: { request_id: 'fixture-request', user_id: 2,
    username: user.username, user_email: user.email, api_key_id: 23, api_key_name: key.name,
    group_id: 11, group_name: groups[0].name, provider: 'openai', endpoint: '/v1/chat/completions',
    protocol: 'chat_completions', model: 'fixture-model', prompt_hash: 'synthetic-hash',
    redacted_preview: 'Synthetic prompt', full_prompt: 'Synthetic prompt', prompt_length: 16,
    message_count: 1, stage: 'request' }, decision: 'flag', risk_level: 'low', action: 'Warn',
    categories: [], matched_scanners: [], scanner_scores: {}, scanner_evidence: {},
    scanner_backend: 'fixture', scanner_version: '1', guard_endpoint_id: '', policy_id: '',
    policy_version: 1, config_version: 1, chunk_total: 1, latency_ms: 1, issue_summaries: [], created_at: time }
  const stats = { total_users: 1, active_users: 1, today_new_users: 0, hourly_active_users: 0,
    total_api_keys: 2, active_api_keys: 2, total_accounts: 1, normal_accounts: 1, error_accounts: 0,
    ratelimit_accounts: 0, overload_accounts: 0, total_requests: 10, total_tokens: 110,
    total_input_tokens: 100, total_output_tokens: 10, total_cache_creation_tokens: 0, total_cache_read_tokens: 40,
    total_cost: 0.01, total_actual_cost: 0.008, total_account_cost: 0.005, today_requests: 10,
    today_input_tokens: 100, today_output_tokens: 10, today_tokens: 110, today_cost: 0.01,
    today_actual_cost: 0.008, today_account_cost: 0.005, average_duration_ms: 500, rpm: 1, tpm: 10,
    uptime: 1000, stats_updated_at: time, stats_stale: false }
  const opsOverview = { ...stats, start_time: time, end_time: time, platform: '', success_count: 9, error_count_total: 1, business_limited_count: 0, error_count_sla: 1, request_count_total: 10, request_count_sla: 10, token_consumed: 100, sla: 0.9, error_rate: 0.1, upstream_error_rate: 0.1, qps: { current: 1, peak: 1, avg: 1 }, tps: { current: 10, peak: 10, avg: 10 }, duration: latency, ttft: latency }
  const groupStats = groups.map(g => ({ group_id: g.id, group_name: g.name, requests: 10,
    total_requests: 10, total_cost: 0.01, cost: 0.01, account_cost: 0.005, actual_cost: 0.008, total_tokens: 110, cache_hit_rate: 0.8 }))
  const video = { task_id: 'video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa', user_id: 2, user_email: user.email,
    user_name: user.username, group_id: 11, group_name: groups[0].name, account_id: 21,
    account_name: account.name, model: 'fixture-video', upstream_model: 'fixture-video', seconds: 5,
    resolution: '720p', hold_amount: 1, status: 'completed', billing_state: 'charged', created_at: time,
    settled_at: time, upstream_cost: 0.5, profit: 0.5, account_deleted: false, risk: false }
  const videoSource = { account_id: 21, name: account.name, status: 'active', base_model: 'fixture-video', group_ids: account.group_ids, groups, videos_configured: true, has_settings_object: true, has_valid_route: true, spec_state: 'valid', defaults: { resolutions: ['720p'], min_seconds: 5, max_seconds: 5, default_seconds: 5 }, overrides: {}, expected_revision: 'fixture-revision' }
  const videoModel = { id: 'fixture-video', name: 'fixture-video', source: { price_card_index: 0, accounts: [videoSource] }, platform: 'openai', pricing: null, official_pricing: null,
    video: { protocol: 'openai_video_relay', operations: ['create', 'status', 'download', 'list'],
      max_create_body_bytes: 1000000, combinations: [{ resolution: '720p', seconds: { values: [5] },
        references: { min_videos: 0, max_total: 0 }, price: { unit: 'per_item', amount: 1 } }] } }
  const state = { role: 'admin', allowKeyUpdate: false, requests: [], unknown: [], fail: null, groups, key, user, admin,
    userTableRows: [user], omittedPermissionGroupId: null,
    longName, settings, page, groupStats, account, subscription, plan, channel, promptEvent }
  const readBody = async req => { let raw = ''; for await (const chunk of req) raw += chunk; return raw ? JSON.parse(raw) : {} }
  const reply = (res, data, status = 200) => { res.statusCode = status; res.setHeader('content-type', 'application/json'); res.end(JSON.stringify({ code: status === 200 ? 0 : status, message: status === 200 ? 'ok' : 'Synthetic expected failure', data })) }
  state.api = async (req, res, url) => {
    const p = url.pathname.replace(/^\/api\/v1/, '')
    const method = req.method
    const requestRecord = { method, path: p, params: Object.fromEntries(url.searchParams) }
    state.requests.push(requestRecord)
    const readPosts = ['/admin/accounts/today-stats/batch', '/admin/accounts/usage/batch', '/usage/dashboard/api-keys-usage', '/admin/dashboard/api-keys-usage', '/admin/dashboard/users-usage']
    const allowed = method === 'GET' || (method === 'POST' && (readPosts.includes(p) || /^\/admin\/groups\/\d+\/test$/.test(p))) || (method === 'PUT' && p === '/keys/23' && state.allowKeyUpdate) || (method === 'POST' && p === '/redeem')
    if (!allowed) { state.unknown.push({ method, path: p, error: 'Undeclared mutation' }); reply(res, null, 501); return }
    if (state.fail?.path === p && state.fail.method === method) { reply(res, null, state.fail.status); return }
    if (p === '/v1/images/batches' || p === '/v1/images/batches/models') {
      res.setHeader('content-type', 'application/json')
      res.end(JSON.stringify({ object: 'list', data: p.endsWith('/models') ? [{ id: 'fixture-image', object: 'model', provider: 'gemini_api' }] : [], has_more: false }))
      return
    }
    const selectedGroup = id => groups.find(g => g.id === Number(id)) ?? groups[0]
    const groupId = Number(url.searchParams.get('group_id')) || 0
    const filterGroup = rows => rows.filter(row => !groupId || row.group_id === groupId)
    let data
    if (p === '/settings/public') data = settings
    else if (p === '/setup/status') data = { needs_setup: false, step: 'completed' }
    else if (p === '/admin/compliance') data = { required: false, version: 'synthetic', document_path_zh: '', document_path_en: '', document_url_zh: '', document_url_en: '', ack_phrase_zh: '', ack_phrase_en: '', acknowledgement: { version: 'synthetic', document_zh: '', document_en: '', admin_user_id: 1, accepted_at: time } }
    else if (p === '/plugins/entries') data = []
    else if (p === '/admin/payment/config') data = { enabled: true, min_amount: 1, max_amount: 100, daily_limit: 100, order_timeout_minutes: 15, max_pending_orders: 3, enabled_payment_types: ['alipay'], balance_disabled: false, balance_recharge_multiplier: 1, subscription_usd_to_cny_rate: 0, recharge_fee_rate: 0, load_balance_strategy: 'round_robin', product_name_prefix: '', product_name_suffix: '', help_image_url: '', help_text: '' }
    else if (p === '/auth/me') data = state.role === 'admin' ? admin : user
    else if (p === '/admin/settings') data = settings
    else if (p === '/admin/system/check-updates') data = { current_version: '0.2.27-3', latest_version: '0.2.27-3', has_update: false, cached: true, build_type: 'source' }
    else if (p === '/admin/settings/registration-email-blacklist') data = { emails: [], max: 1000 }
    else if (p === '/admin/fork/email-signup-filter') data = { enabled: false, trusted_domains: [], time_window_enabled: false, window_start: '00:00', window_end: '23:59', server_timezone: 'UTC', config_invalid: false }
    else if (p === '/admin/settings/email-templates') data = { events: [], locales: ['en', 'zh'], templates: [], placeholders: [] }
    else if (p === '/admin/backups/s3-config') data = { endpoint: '', region: '', bucket: '', access_key_id: '', prefix: '', force_path_style: false }
    else if (p === '/admin/backups/image-storage') data = { config: { enabled: false, video_storage_enabled: false, reuse_backup_s3: true, bucket: '', prefix: '', public_base_url: '', presign_expiry_hours: 24, max_download_bytes: 1048576, endpoint: '', region: '', access_key_id: '', force_path_style: false }, secret_configured: false, image_storage: { mode: 'local', local_dir: '', local_base_url: '' } }
    else if (p === '/admin/backups/reference-media') data = { config: { revision: 1, enabled: false, max_video_bytes: 1048576, max_audio_bytes: 1048576, max_batch_bytes: 1048576, max_user_bytes: 1048576, max_site_bytes: 1048576, max_user_items: 10, max_site_items: 100 }, secret_configured: false, usage: { site_bytes: 0, site_items: 0, active_batches: 0, confirmed_bytes: 0, confirmed_items: 0, anomaly_batches: 0 } }
    else if (p === '/admin/backups/schedule') data = { enabled: false, cron_expr: '0 0 * * *', retain_days: 7, retain_count: 3 }
    else if (p === '/admin/backups') data = { items: [] }
    else if (p === '/user/profile') data = state.role === 'admin' ? admin : user
    else if (p === '/admin/accounts/upstream-billing-probe/settings') data = { enabled: false, interval_minutes: 60, schedule_mode: 'interval' }
    else if (p === '/admin/accounts/ollama-cloud-usage/settings' || p === '/admin/accounts/opencode-go-usage/settings') data = { enabled: false, interval_minutes: 60, debounce_minutes: 5 }
    else if (p === '/admin/settings/overload-cooldown') data = { enabled: false, cooldown_minutes: 5 }
    else if (p === '/admin/settings/rate-limit-429-cooldown') data = { enabled: false, cooldown_seconds: 60 }
    else if (p === '/admin/settings/panel-rate-limit') data = { enabled: false, user_rpm: 100, heavy_rpm: 20, public_ip_rpm: 100, exempt_admin: true }
    else if (p === '/admin/settings/stream-timeout') data = { enabled: false, action: 'none', temp_unsched_minutes: 5, threshold_count: 3, threshold_window_minutes: 5 }
    else if (p === '/admin/settings/rectifier') data = { enabled: false, thinking_signature_enabled: false, thinking_budget_enabled: false, apikey_signature_enabled: false, apikey_signature_patterns: [] }
    else if (p === '/admin/settings/web-search-emulation') data = { enabled: false, providers: [] }
    else if (p === '/admin/settings/beta-policy') data = { rules: [] }
    else if (p === '/groups/available') data = groups.filter(g => g.subscription_type !== 'subscription' || g.id === 12)
    else if (p === '/admin/groups/all') data = groups
    else if (p === '/groups/rates') data = { 11: 0.8 }
    else if (p === '/admin/groups') data = page(groups.filter(group => group.id !== state.omittedPermissionGroupId))
    else if (p === '/admin/groups/live-capability') data = { supported: false }
    else if (p === '/admin/groups/usage-summary') data = groupStats
    else if (p === '/admin/groups/capacity-summary') data = groups.map(g => ({ group_id: g.id, concurrency_used: 0, concurrency_max: 2, rpm_used: 0, rpm_max: 0 }))
    else if (/^\/admin\/groups\/\d+\/deletion-preview$/.test(p)) data = { bound_key_count: 1, migration_supported: true, targets: groups.filter(g => g.id !== Number(p.split('/').at(-2)) && g.subscription_type === 'standard') }
    else if (/^\/admin\/groups\/\d+\/test-models$/.test(p)) data = { protocol: 'messages', models: [{ id: 'fixture-model', testable: true }] }
    else if (/^\/admin\/groups\/\d+\/test$/.test(p) && method === 'POST') {
      requestRecord.body = await readBody(req)
      res.setHeader('content-type', 'text/event-stream')
      const attempt = { sequence: 1, group_id: 13, group_name: groups[2].name, account_id: 22,
        account_name: 'Fixture anthropic account', status: 'success', action: 'first', elapsed_ms: 1 }
      res.end('data: ' + JSON.stringify({ type: 'attempt', attempt }) + '\n\ndata: ' + JSON.stringify({ type: 'complete', complete: { status: 'success', elapsed_ms: 1 } }) + '\n\n'); return
    }
    else if (/^\/admin\/groups\/\d+\/(rate-multipliers|rpm-overrides)$/.test(p)) data = []
    else if (/^\/admin\/groups\/\d+\/model-allowlist-candidates$/.test(p)) data = { items: [], models: [], total: 0 }
    else if (/^\/admin\/groups\/\d+$/.test(p)) data = selectedGroup(p.split('/').at(-1))
    else if (p === '/admin/accounts') data = { ...page([account].filter(row => {
      const filter = url.searchParams.get('group')
      return !filter || (filter === 'ungrouped' ? row.group_ids.length === 0 : row.group_ids.includes(Number(filter)))
    })), running_available: true, group_running_count: 0 }
    else if (p === '/admin/accounts/today-stats/batch') data = { stats: { 21: { requests: 1, tokens: 110, cost: 0.005, user_cost: 0.008 } } }
    else if (p === '/admin/accounts/usage/batch') data = { usage: {}, errors: {} }
    else if (p === '/admin/accounts/upstream-billing-rates') data = { items: [], total: 0, page: 1, page_size: 20 }
    else if (p === '/admin/accounts/21') data = account
    else if (/^\/admin\/accounts\/21\/(usage|stats|cache-hit-rate)$/.test(p)) data = { stats: {}, today: {}, cache_hit_rate: 0.8 }
    else if (/^\/admin\/accounts\/21\/(models|scheduled-tests|whitelist-test-runs)$/.test(p)) data = []
    else if (p === '/admin/proxies/all') data = []
    else if (p === '/admin/proxies') data = page([])
    else if (p === '/keys' && method === 'GET') data = page(filterGroup(state.role === 'admin' ? [adminKey, { ...geminiKey, id: 124, user_id: 1 }] : [key, geminiKey]))
    else if ((p === '/keys/23' || p === '/admin/api-keys/23') && method === 'PUT') {
      const input = await readBody(req); if ('group_id' in input) { key.group_id = input.group_id || null; key.group = input.group_id ? selectedGroup(input.group_id) : null }
      requestRecord.group_id = input.group_id
      data = p.startsWith('/admin') ? { api_key: key } : key
    }
    else if (p === '/admin/users') data = page(state.userTableRows.filter(row => {
      const name = url.searchParams.get('group_name')?.toLowerCase()
      const keyGroup = Number(url.searchParams.get('api_key_group_id')) || 0
      return (!name || groups.some(g => row.allowed_groups.includes(g.id) && g.name.toLowerCase().includes(name)))
        && (!keyGroup || [key, geminiKey].some(k => k.user_id === row.id && k.group_id === keyGroup))
    }))
    else if (p === '/admin/users/2') data = user
    else if (p === '/admin/users/2/api-keys') data = page([key])
    else if (/^\/admin\/users\/2\/(group-rates|allowed-groups)$/.test(p)) data = user.group_rates
    else if (p === '/admin/user-attributes') data = []
    else if (/^\/admin\/users\/2\/(platform-quotas|auth-identities)$/.test(p)) data = []
    else if (p === '/subscriptions' || p === '/subscriptions/active') data = [state.role === 'admin' ? adminSubscription : subscription]
    else if (p === '/subscriptions/progress') data = [{ ...progress, subscription_id: state.role === 'admin' ? 171 : 71 }]
    else if (/^\/(?:admin\/)?subscriptions\/71\/progress$/.test(p)) data = progress
    else if (p === '/subscriptions/summary') data = { active_count: 1, subscriptions: [{ id: state.role === 'admin' ? 171 : 71, group_name: groups[1].name, status: 'active', days_remaining: 1000, expires_at: future }] }
    else if (p === '/admin/subscriptions' || p === '/admin/users/2/subscriptions') data = page(filterGroup([subscription]))
    else if (p === '/admin/redeem-codes') data = page([{ id: 121, code: 'SYNTHETIC-ONLY', type: 'subscription', status: 'unused', value: 30, group_id: 12, group: groups[1], created_at: time }])
    else if (p === '/redeem/history') data = page([])
    else if (p === '/redeem' && method === 'POST') data = { type: 'subscription', value: 30, group_name: groups[1].name, new_balance: 100 }
    else if (p === '/admin/payment/plans' || p === '/payment/plans') data = [plan]
    else if (p === '/payment/checkout-info') data = { plans: [plan], methods: { alipay: { currency: 'CNY', display_name: 'Alipay', daily_limit: 100, daily_used: 0, daily_remaining: 100, single_min: 1, single_max: 100, fee_rate: 0, available: true } }, global_min: 1, global_max: 100, balance_disabled: false, balance_recharge_multiplier: 1, subscription_usd_to_cny_rate: 0, recharge_fee_rate: 0, help_text: '', help_image_url: '', stripe_publishable_key: '' }
    else if (p === '/payment/config') data = { enabled: true, payment_methods: [], min_amount: 1, max_amount: 100 }
    else if (p === '/payment/limits') data = { methods: [] }
    else if (p === '/admin/payment/providers' || p === '/admin/payment/channels') data = []
    else if (p === '/channels/available') data = [channel]
    else if (p === '/model-plaza') data = { description: '', groups: groups.filter(g => !g.is_exclusive || state.role === 'admin' || state.role === 'user' && user.allowed_groups.includes(g.id)).map(g => ({ ...g, models })) }
    else if (p === '/admin/channels') data = page([channel])
    else if (p === '/admin/channels/81') data = channel
    else if (p === '/admin/channels/model-pricing') data = { models: [], pricing: {} }
    else if (p === '/admin/channel-monitor-templates') data = page([])
    else if (p === '/admin/channel-monitors') data = page([{ id: 131, name: 'Fixture monitor', group_name: groups[0].name, provider: 'openai', primary_model: 'fixture-model', primary_status: 'healthy', api_key_id: 23, enabled: true }])
    else if (p === '/channel-monitors' || p === '/channel-monitors/status') data = { items: [{ id: 131, name: 'Fixture monitor', group_name: groups[0].name, provider: 'openai', primary_model: 'fixture-model', primary_status: 'operational', primary_latency_ms: 50, primary_ping_latency_ms: 20, availability_7d: 100, extra_models: [], timeline: [] }] }
    else if (p.endsWith('/channel-monitor-v2/config')) data = monitorConfig
    else if (p.endsWith('/channel-monitor-v2/dimensions')) data = { platforms: [{ value: 'openai', label: 'OpenAI', request_count: 10 }], groups: groups.map(g => ({ ...g, request_count: 10 })), models: [{ value: 'fixture-model', label: 'fixture-model', platform: 'openai', request_count: 10 }] }
    else if (p.endsWith('/channel-monitor-v2/snapshot')) data = { config: monitorConfig, coverage, metrics, health, trend: [{ bucket_start: time, metrics, health }] }
    else if (p.endsWith('/channel-monitor-v2/matrix')) data = { coverage, group_by: 'platform_group', items: [{ platform: 'openai', group_id: 11, group_name: groups[0].name, metrics, health, buckets: [{ bucket_start: time, metrics, health }] }] }
    else if (/\/channel-monitor-v2\/(models|errors|users)$/.test(p)) data = { coverage, items: [] }
    else if (p === '/admin/prompt-audit/config') data = promptConfig
    else if (p === '/admin/prompt-audit/runtime') data = { process_status: 'running', effective_mode: 'async_audit', expected_config_version: 1, active_config_version: 1, queue_capacity: 10, processed_total: 0, failed_total: 0, enqueued_total: 0, dropped_total: 0, queue: { staging: 0, queued: 0, processing: 0, retry: 0, done: 0, failed: 0, active: 0 }, endpoints: {}, guard_metrics: { total: 0, allowed: 0, flagged: 0, blocked: 0, unavailable: 0, invalid: 0, timeouts: 0, failovers: 0, bulkhead_full: 0, record_failed: 0 }, worker_total: 1, worker_active: 0, database_status: 'ok', redis_status: 'ok' }
    else if (p === '/admin/prompt-audit/events') data = page([promptEvent])
    else if (p === '/admin/prompt-audit/events/111') data = promptEvent
    else if (p === '/admin/risk-control/config') data = { enabled: true, mode: 'observe', engine: 'openai', all_groups: false, group_ids: [11], timeout_ms: 1000, base_url: 'https://fixture.example.invalid', model: 'fixture-model', proxy_id: null, api_key_configured: false, api_key_masked: '', api_key_count: 0, api_key_masks: [], api_key_statuses: [], sample_rate: 1, record_non_hits: true, thresholds: {}, worker_count: 1, queue_size: 10, block_status: 400, block_message: 'Synthetic block', email_on_hit: false, auto_ban_enabled: false, ban_threshold: 3, violation_window_hours: 24, retry_count: 0, hit_retention_days: 30, non_hit_retention_days: 1, pre_hash_check_enabled: false, blocked_keywords: [], keyword_blocking_mode: 'keyword_and_api', model_filter: { type: 'all', models: [] }, cyber_policy_exclude_from_ban_count: true }
    else if (p === '/admin/risk-control/status') data = { enabled: true, available: true, redis_available: true }
    else if (p === '/admin/risk-control/logs') data = page(filterGroup([{ ...errorRow, input_excerpt: 'Synthetic input', endpoint: '/v1/chat/completions', provider: 'openai', flagged: true, highest_category: 'synthetic', highest_score: 0.5, category_scores: {}, threshold_snapshot: {}, action: 'warn', violation_count: 1, input_hash: 'synthetic-input-hash' }]))
    else if (p === '/usage' || p === '/admin/usage') data = page(filterGroup([usage]))
    else if (p === '/usage/errors') data = page(filterGroup([errorRow]))
    else if (p === '/usage/errors/101') data = errorRow
    else if (p === '/usage/stats' || p === '/admin/usage/stats') data = { ...stats, stats, models: [], groups: groupStats, by_model: [], by_group: groupStats }
    else if (p === '/usage/dashboard/stats') data = stats
    else if (p === '/usage/dashboard/snapshot-v2' || p === '/admin/dashboard/snapshot-v2') data = { stats, trend: [], models: [], groups: groupStats, generated_at: time, cache_rate_groups: groupStats,
      pricing_anomalies: { as_of: time, timezone: 'UTC+8', today: { date: '2026-12-05', items: [{ group_id: 11, group_name: groups[0].name, pricing_model: 'fixture-model', count: 1, last_seen: time }] }, yesterday: { date: '2026-12-04', items: [] } } }
    else if (p === '/usage/dashboard/trend' || p === '/admin/dashboard/trend') data = { trend: [], items: [] }
    else if (p === '/usage/dashboard/models' || p === '/admin/dashboard/models') data = { models: [] }
    else if (p === '/admin/dashboard/groups') data = { groups: groupStats }
    else if (p === '/admin/dashboard/stats') data = stats
    else if (p === '/admin/dashboard/users-ranking') data = { ranking: [], total_users: 1, total_requests: 10, total_tokens: 110, total_actual_cost: 0.008 }
    else if (p === '/admin/dashboard/users-usage' && state.userUsage) data = { stats: { 2: { today_actual_cost: 1, total_actual_cost: 2, by_platform: [{ platform: 'openai', today_actual_cost: 1, total_actual_cost: 2 }] } } }
    else if (/^\/(?:admin\/dashboard|usage\/dashboard)\/(?:api-keys-usage|users-usage)$/.test(p)) data = { stats: {} }
    else if (p === '/admin/usage/running') data = { ...page([{ execution_id: 'fixture', user_id: 2, user_name: user.username, api_key_id: 23, api_key_name: key.name, group_id: 11, group_name: groups[0].name, account_id: 21, account_name: account.name, platform: 'openai', requested_model: 'fixture-model', upstream_model: 'fixture-model', started_at: time, kind: 'request' }]), available: true, scope: 'instance', collected_at: time, summary: { running_count: 1, user_count: 1, oldest_started_at: time } }
    else if (p === '/admin/usage/search-users') data = [user]
    else if (p === '/admin/usage/search-api-keys') data = [key]
    else if (p === '/admin/usage/cleanup-tasks') data = page([])
    else if (p === '/usage/cache-hit-rate' || p === '/admin/usage/cache-hit-rate') data = { allowed: true, start_date: '2026-12-05', end_date: '2026-12-05', items: [{ id: 21, name: account.name, account_exists: true, requests: 10, input_tokens: 100, cache_read_tokens: 80, cache_hit_rate: 0.8 }], cache_hit_rate: 0.8, input_tokens: 100, cache_read_tokens: 80, hit_rate: 0.8 }
    else if (p === '/admin/ops/error-records') data = { ...page([{ ...errorRow, representative_id: 101, is_request_error: false, is_upstream_error: true, count: 1, first_at: time, last_at: time, user_count: 1, api_key_count: 1, single_user: { id: 2, email: user.email }, single_api_key: { id: 23, name: key.name, deleted: false } }]), total_records: 1, window_start: time, window_end: time }
    else if (/^\/admin\/ops\/(?:errors|request-errors|upstream-errors)$/.test(p)) data = page([errorRow])
    else if (/^\/admin\/ops\/(?:errors|request-errors|upstream-errors)\/101$/.test(p)) data = { ...errorRow, upstream_errors: [], attempts: [] }
    else if (p === '/admin/ops/alert-rules') data = []
    else if (p === '/admin/ops/alert-events') data = []
    else if (p === '/admin/ops/realtime-traffic') data = { enabled: true, summary: { window: url.searchParams.get('window') || '1m', start_time: time, end_time: time, platform: url.searchParams.get('platform') || '', group_id: Number(url.searchParams.get('group_id')) || null, qps: { current: 1, peak: 1, avg: 1 }, tps: { current: 10, peak: 10, avg: 10 } }, timestamp: time }
    else if (p === '/admin/ops/runtime/logging') data = { level: 'info', persist_access_logs: false, enable_sampling: false, sampling_initial: 1, sampling_thereafter: 1, caller: false, stacktrace_level: 'none', retention_days: 1, request_retention_days: 1 }
    else if (p === '/admin/ops/concurrency') data = { enabled: true, running_available: true, platform: {}, group: { 11: { group_name: groups[0].name, platform: 'openai', current_in_use: 1, max_capacity: 2 } }, account: { 21: { account_name: account.name, platform: 'openai', group_name: groups[0].name, current_in_use: 1, running_count: 1, max_capacity: 2 } }, timestamp: time }
    else if (p === '/admin/ops/user-concurrency') data = { enabled: true, user: {}, timestamp: time }
    else if (p === '/admin/ops/account-availability') data = { enabled: true, platform: {}, group: { 11: { group_name: groups[0].name, platform: 'openai', total_accounts: 1, available_count: 1 } }, account: { 21: { account_name: account.name, group_name: groups[0].name, platform: 'openai', is_available: true, group_id: 11 } } }
    else if (p === '/admin/ops/dashboard/snapshot-v2') data = { overview: opsOverview, throughput_trend: { bucket: '1m', points: [], top_groups: [{ group_id: 11, group_name: groups[0].name, request_count: 10, token_consumed: 100 }] }, error_trend: { points: [] }, generated_at: time }
    else if (p === '/admin/ops/dashboard/overview') data = opsOverview
    else if (p === '/admin/ops/dashboard/throughput-trend') data = { bucket: '1m', points: [], top_groups: [{ group_id: 11, group_name: groups[0].name, request_count: 10, token_consumed: 100 }] }
    else if (p === '/admin/ops/dashboard/latency-histogram') data = { start_time: time, end_time: time, platform: '', total_requests: 0, buckets: [] }
    else if (p === '/admin/ops/dashboard/error-trend') data = { bucket: '1m', points: [] }
    else if (p === '/admin/ops/dashboard/error-distribution') data = { total: 0, items: [] }
    else if (p === '/admin/ops/advanced-settings') data = { display_alert_events: false, display_openai_token_stats: false, auto_refresh_enabled: false, auto_refresh_interval_seconds: 300, data_retention: {}, aggregation: {}, openai_account_quota_auto_pause: {} }
    else if (p === '/admin/ops/system-logs') data = page([])
    else if (p === '/admin/ops/system-logs/health') data = { queue_depth: 0, queue_capacity: 10, dropped_count: 0, write_failed_count: 0, written_count: 1, avg_write_delay_ms: 0 }
    else if (p === '/admin/ops/settings/metric-thresholds') data = {}
    else if (p === '/admin/settings/admin-api-keys') data = { items: [], permissions: [{ id: 'groups.read', label: 'Groups', category: 'groups', scope: 'group' }] }
    else if (p === '/admin/settings/admin-api-key') data = { exists: false }
    else if (p === '/admin/announcements') data = page([])
    else if (/^\/admin\/(?:plugins|tls-fingerprint-profiles)$/.test(p) || p === '/announcements') data = []
    else if (p === '/admin/video-tasks') data = page([video])
    else if (p === '/user/video-tasks') data = { items: [], has_more: false, next_after: null, server_time: time }
    else if (p === '/user/video-models') data = { groups: groups.slice(0, 2).map(group => ({ ...group, models: [videoModel] })) }
    else if (p === '/admin/video-models') data = { groups: groups.slice(0, 2), selected: { ...selectedGroup(url.searchParams.get('group_id') || 11), models: [videoModel], enabled: true, price_warning_margin_percent: 0, cost_unavailable: false, model_costs: {}, issues: [], price_cards: [], presentation: {} } }
    else if (p === '/admin/video-models/repair-accounts') data = { accounts: [videoSource], has_more: false }
    else if (p === '/admin/accounts/21/video-models') data = { account_id: 21, name: account.name, group_ids: account.group_ids, groups, videos_configured: true, has_settings_object: true, has_valid_route: true, models: [], base_model: 'fixture-video' }
    else if (p === '/batch-image/tasks') data = page([])
    else if (p === '/mcp/bindings') data = []
    else if (p === '/user/totp/status') data = { enabled: false }
    else { state.unknown.push({ method, path: p }); reply(res, null, 501); return }
    reply(res, data)
  }
  return state
}
