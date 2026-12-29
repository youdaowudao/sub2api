export default {
  "title": "Admin access keys",
  "authorizationHint": "Grant operations within resource scopes. Unselected operations are denied.",
  "secretWarning": "The full key is shown only once. Copy and save it before closing.",
  "copySecret": "Copy key",
  "dismissSecret": "Saved, close",
  "create": "Create administrator key",
  "refresh": "Refresh",
  "loading": "Loading keys and permissions…",
  "noDescription": "No description",
  "never": "Never",
  "neverUsed": "Never used",
  "summaryLabel": "Authorization summary",
  "editPermissions": "Edit permissions",
  "disable": "Pause key",
  "enable": "Resume key",
  "rotate": "Rotate",
  "revoke": "Permanently revoke",
  "deleteRecord": "Delete record",
  "editTitle": "Edit key",
  "createTitle": "Create key",
  "name": "Name",
  "description": "Description",
  "expiration": "Expiration (local time; leave empty for no expiration)",
  "allowedIps": "Allowed IPs / CIDRs (one per line; empty allows any IP)",
  "enabled": "Enable key",
  "allGroups": "All groups, including future groups",
  "groups": "Groups (multiple selection)",
  "includeUngrouped": "Include ungrouped accounts",
  "accountTypes": "Account types (account operations only; none means no account access)",
  "platforms": "Platforms (multiple selection; empty allows all)",
  "video_official_models":"Official comparison model IDs",
  "video_sale_models":"Sales operation model IDs",
  "videoScopeHint":"Select specific groups and enter one exact ID per line. Empty grants no access. Discounts can reveal approximate group prices.",
  "delistWarning":"Delisting deletes sales configuration for the model in selected groups.",
  "noteModels": "Models allowed for note edits",
  "noteModelsHint": "Enter one exact model ID per line. Leave blank to allow no edits.",
  "groupScope": "Manage current and future operations within selected groups, including accounts, routes, models, images, video and prices. Select specific groups first.",
  "videoScope": "Manage video specifications, pricing, discounts, descriptions, statistics and sales across all groups. View all video tasks including linked user details and diagnostics, and check upstream charges.",
  "videoImpact": "Shared account changes affect other groups. Statistics sources and margin alerts apply to all video operations.",
  "replaceRule": "Saving replaces account access, individual permissions and model lists in this rule. Other grants remain unchanged.",
  "partial": "Custom permissions",
  "groupRequired": "Select specific groups to grant full group operations.",
  "unavailable": "The current server does not support this permission.",
  "stale": "Permissions changed. Refresh and edit again. No changes were saved.",
  "uncertain": "Save status unknown. Refresh the key list and verify before retrying.",

  "accountOperations": "Allowed account operations",
  "groupOperations": "Allowed group operations (restricted by the groups and platforms above)",
  "modelAllowlistHint": "The group model allowlist restricts which models the group can use.",
  "removeRule": "Remove rule",
  "addRule": "Add resource rule",
  "globalPermissions": "Global permissions (all disabled by default)",
  "processing": "Processing…",
  "save": "Save key",
  "cancel": "Cancel",
  "other": "Other",
  "allGroupsSummary": "All groups, including future groups",
  "noGroups": "No groups",
  "ungroupedSummary": ", including ungrouped accounts",
  "noAccountTypes": "No account types selected (no account access)",
  "anyPlatform": "Any platform",
  "operationFailed": "Operation failed. Please retry.",
  "nameRequired": "Enter a key name",
  "expirationInvalid": "Enter a valid expiration",
  "saved": "Key saved",
  "statusUpdated": "Key status updated",
  "rotated": "Key rotated",
  "revoked": "Key permanently revoked",
  "removed": "Key removed from the list. Historical operation records are retained.",
  "copied": "Key copied",
  "copyFailed": "Copy failed. Please copy the key manually.",
  "statusRevoked": "Revoked",
  "statusDisabled": "Paused",
  "statusExpired": "Expired",
  "statusEnabled": "Enabled",
  "summary": "Global permissions: {globals} · Resource rules: {rules}",
  "ruleLine": "Rule {index}: {summary}",
  "expires": "Expires: {value}",
  "lastUsed": "Last used: {value}",
  "ruleLegend": "Account and group resource rule {index}",
  "groupFallback": "Group #{id}",
  "ruleSummary": "{groups}; Account types: {types} (account operations only); Platforms: {platforms}; Operations: {count}",
  "rotateConfirm": "Rotating “{name}” immediately invalidates its current key. Continue?",
  "revokeConfirm": "Permanently revoking “{name}” cannot be undone. Continue?",
  "deleteConfirm": "Delete the key record “{name}”? This removes it from the list only. Historical operation records are retained.",
  "legacy": "Legacy full-access key (migration to scoped keys recommended)",
  "fullAccessLabel": "Full access (legacy administrator key compatibility)",
  "fullAccessWarning": "This key can access all administrative resources, read sensitive data, and change account and financial settings, including future administrative endpoints. Group, platform, account type, and operation rules no longer restrict this key. Endpoints requiring an administrator browser session or step-up verification keep those requirements.",
  "rulesSuspended": "Resource rules are suspended and resume when full access is disabled. Expiration, IP restrictions, rate limits, and auditing remain active.",
  "fullAccessConfirmTitle": "Confirm full access",
  "fullAccessPhrase": "ENABLE FULL ACCESS",
  "fullAccessPhraseHint": "Type “{phrase}” to confirm:",
  "accountFullAccessScopeRequired": "Select a group scope and account types for full account management access",
  "unknownPermission": "Unknown permission ({id})",
  "statusWindowElapsed": "Enablement window ended",
  "enableHours": "Enable for {hours} hours",
  "enabledUntil": "Enabled until: {value}",
  "expiredHint": "Update the expiration before resuming.",
  "windowEditHint": "Use the key card to change the temporary enablement window. Editing permissions preserves its deadline.",
  "permissions": {
    "groups_dfull": {"label": "All operations in selected groups", "category": "Groups"},
    "video_dfull": {"label": "All video operations", "category": "Video"},

    "accounts_dfull": {"label": "All account management permissions within this rule", "category": "Accounts"},
    "groups_dvideo_uofficial_dread": { "label": "Read official prices and discounts", "category": "Groups" },
    "groups_dvideo_uofficial_dwrite": { "label": "Maintain official comparisons", "category": "Groups" },
    "groups_dvideo_usale_dread": { "label": "Read video sales status", "category": "Groups" },
    "groups_dvideo_usale_dwrite": { "label": "Pause and resume video sales", "category": "Groups" },
    "groups_dvideo_usale_ddelist": { "label": "Delist video models", "category": "Groups" },
    "groups_dvideo_unotes_dwrite": { "label": "Edit notes for selected video models", "category": "Groups" },
    "groups_dpricing_dread": { "label": "Read selected group prices", "category": "Groups" },
    "groups_dpricing_dwrite": { "label": "Edit selected group prices by model", "category": "Groups" },
    "groups_dstatus_dwrite": { "label": "Enable or pause selected groups", "category": "Groups" },
    "accounts_dconfig_dread": { "label": "Read local model, video specification and cost configuration (no credentials)", "category": "Accounts" },
    "accounts_dmodel_uconfig_dwrite": { "label": "Edit normal and Compact model mappings and order", "category": "Accounts" },
    "accounts_dvideos_dwrite": { "label": "Edit video endpoints, specifications and costs", "category": "Accounts" },
    "accounts_dvideo_ucost_dpreview": {"label": "Preview public upstream video costs for authorized accounts", "category": "Accounts"},
    "video_utasks_dread": {"label": "Read authorized video tasks (no user privacy data)", "category": "Accounts"},
    "video_utasks_dcharge_ucheck": {"label": "Verify actual upstream charges for authorized video tasks", "category": "Accounts"},
    "models_dpricing_ddefaults_dread": { "label": "Read default model reference prices", "category": "Models" },
    "accounts_didentity_dread": {
      "label": "Read account email, plan, and creation time (no tokens)",
      "category": "Accounts"
    },
    "accounts_dusage_dread": {
      "label": "Read and refresh authorized account quota and snapshots",
      "category": "Accounts"
    },
    "accounts_dstats_dread": {
      "label": "Read account usage and cost statistics",
      "category": "Accounts"
    },
    "openai_dquota_dread": {
      "label": "Read OpenAI upstream quota and remaining resets",
      "category": "OpenAI"
    },
    "openai_dquota_dreset": {
      "label": "Use an OpenAI reset to restore quota",
      "category": "OpenAI"
    },
    "claude_dresets_dread": {
      "label": "Read remaining Claude resets (never uses one)",
      "category": "Claude"
    },
    "openai_dreferrals_dread": {
      "label": "Read OpenAI referral eligibility and remaining invitations",
      "category": "OpenAI"
    },
    "openai_dreferrals_dinvite": {
      "label": "Send OpenAI invitation emails",
      "category": "OpenAI"
    },
    "accounts_doptions_dwrite": {
      "label": "Write OpenAI OAuth identity and connection options",
      "category": "Accounts"
    },
    "accounts_drate_dwrite": {
      "label": "Set account billing multiplier",
      "category": "Accounts"
    },
    "groups_dlist_dread": {
      "label": "Read selected group details (name, platform, and status)",
      "category": "Groups"
    },
    "groups_dcapacity_dread": {
      "label": "Read selected group capacity (entire group, regardless of account type)",
      "category": "Groups"
    },
    "openai_dtokens_drefresh": {
      "label": "Refresh caller-provided OpenAI tokens (returns tokens; selected proxy allowed)",
      "category": "OAuth"
    },
    "accounts_dread": {
      "label": "Read accounts (redacted)",
      "category": "Accounts"
    },
    "accounts_dcreate": {
      "label": "Create accounts",
      "category": "Accounts"
    },
    "accounts_dupdate": {
      "label": "Edit account names and notes",
      "category": "Accounts"
    },
    "accounts_dcredentials": {
      "label": "Write credentials (no read access)",
      "category": "Accounts"
    },
    "accounts_dmodels_dwrite": {
      "label": "Edit account model allowlist IDs and mappings",
      "category": "Accounts"
    },
    "accounts_dnetwork": {
      "label": "Change endpoints, proxies, and connection options",
      "category": "Accounts"
    },
    "accounts_dstatus": {
      "label": "Enable, disable and schedule accounts (including paused creation)",
      "category": "Accounts"
    },
    "accounts_dschedule": {
      "label": "Change concurrency, priority, and expiration",
      "category": "Accounts"
    },
    "accounts_drefresh": {
      "label": "Refresh OAuth credentials",
      "category": "Accounts"
    },
    "accounts_drecover": {
      "label": "Clear account errors and rate-limit state",
      "category": "Accounts"
    },
    "accounts_ddelete": {
      "label": "Delete accounts (affects shared groups)",
      "category": "Accounts"
    },
    "accounts_dgroups": {
      "label": "Change authorized group associations",
      "category": "Accounts"
    },
    "groups_dmodels_dread": {
      "label": "Read selected group model allowlists and candidate IDs",
      "category": "Group models"
    },
    "groups_dmodels_dwrite": {
      "label": "Edit selected group model allowlists (affects the entire group)",
      "category": "Group models"
    },
    "proxies_dread": {
      "label": "Read proxy IP candidates (paginated, without credentials)",
      "category": "Proxies"
    },
    "models_ddefaults_dread": {
      "label": "Read default model allowlist IDs and mappings",
      "category": "Models"
    },
    "dashboard_dread": {
      "label": "Read site-wide business reports",
      "category": "Reports"
    },
    "users_dread": {
      "label": "Read all user profiles (including contact details)",
      "category": "Users"
    },
    "users_dbalance_dread": {
      "label": "Read all user balances and transaction history",
      "category": "Finance"
    },
    "users_dbalance_dwrite": {
      "label": "Add or subtract any user balance",
      "category": "Finance"
    },
    "users_dquotas_dread": {
      "label": "Read all user platform quotas",
      "category": "Users"
    },
    "users_dquotas_dwrite": {
      "label": "Change and reset all user platform quotas",
      "category": "Users"
    },
    "groups_dread": {
      "label": "Read all group configurations",
      "category": "Groups"
    },
    "usage_dread": {
      "label": "Read site-wide usage details and user usage",
      "category": "Reports"
    },
    "payment_dread": {
      "label": "Read all payment orders and reports",
      "category": "Finance"
    },
    "payment_dcancel": {
      "label": "Cancel payment orders",
      "category": "Finance"
    },
    "payment_dfulfill": {
      "label": "Retry payment order fulfillment",
      "category": "Finance"
    },
    "payment_drefund": {
      "label": "Issue refunds and confirm refund results",
      "category": "Finance"
    },
    "payment_dplans_dread": {
      "label": "Read all payment plans",
      "category": "Finance"
    },
    "payment_dplans_dwrite": {
      "label": "Create, edit, and delete payment plans",
      "category": "Finance"
    },
    "subscriptions_dread": {
      "label": "Read all subscription records",
      "category": "Subscriptions"
    },
    "subscriptions_dassign": {
      "label": "Assign subscriptions to any user",
      "category": "Subscriptions"
    },
    "subscriptions_dextend": {
      "label": "Extend subscription expiration",
      "category": "Subscriptions"
    },
    "subscriptions_drevoke": {
      "label": "Revoke subscriptions",
      "category": "Subscriptions"
    },
    "subscriptions_drestore": {
      "label": "Restore subscriptions",
      "category": "Subscriptions"
    },
    "subscriptions_dreset": {
      "label": "Reset subscription quota",
      "category": "Subscriptions"
    },
    "announcements_dread": {
      "label": "Read all announcements and read receipts",
      "category": "Content"
    },
    "announcements_dwrite": {
      "label": "Create, publish, and edit announcements",
      "category": "Content"
    },
    "announcements_ddelete": {
      "label": "Delete announcements",
      "category": "Content"
    },
    "promo_dread": {
      "label": "Read promotion codes and usage records",
      "category": "Finance"
    },
    "promo_dwrite": {
      "label": "Create and edit promotion code benefits",
      "category": "Finance"
    },
    "promo_ddelete": {
      "label": "Delete promotion codes",
      "category": "Finance"
    },
    "ops_dread": {
      "label": "Read site-wide operational metrics",
      "category": "Monitoring"
    },
    "ops_derrors_dread": {
      "label": "Read site-wide request error details (sensitive)",
      "category": "Monitoring"
    },
    "ops_derrors_dresolve": {
      "label": "Mark request error resolution status",
      "category": "Monitoring"
    },
    "ops_dalerts_dread": {
      "label": "Read site-wide alert rules and events",
      "category": "Monitoring"
    },
    "ops_dalerts_dwrite": {
      "label": "Change alert rules, status, and silences",
      "category": "Monitoring"
    },
    "system_dread": {
      "label": "Read current and available system versions",
      "category": "System"
    }
  },
  "listSeparator": ", "
}
