export default {
  "activity":"Check-in activity",
  "activityOn":"Enabled",
  "activityOff":"Disabled",
  "repairConfig":"Repair the check-in configuration first. The activity remains disabled after repair.",
  "reloadConfig":"Reload configuration",
  "captchaSettingsLink":"Open human verification settings",
  "checkinSettingsLink":"Open check-in management",
  "title": "Check-in management",
  "description": "Review rewards, users, records and settings",
  "overview": "Overview",
  "users": "Users",
  "records": "Records",
  "ips": "IP summary",
  "settings": "Settings",
  "loadFailed": "Loading failed. Try again.",
  "empty": "No data",
  "retry": "Retry",
  "save": "Save",
  "saved": "Settings saved",
  "saveFailed": "Save failed",
  "invalidConfig": "Invalid check-in configuration. Save corrected settings.",
  "captchaUnavailable": "No usable human verification configuration; new users cannot check in.",
  "captchaProvider": "Current verification provider",
  "none": "None",
  "today": "Today",
  "yesterday": "Yesterday",
  "last_7_days": "Last 7 days",
  "last_30_days": "Last 30 days",
  "all_time": "All time",
  "amount": "Rewards issued",
  "usersCount": "Users checked in",
  "email_verifications": "Email-verified check-ins",
  "trend": "Daily check-in trend",
  "days": "Last {count} days",
  "search": "Email / username / ID",
  "all": "All",
  "date_from": "Start date",
  "date_to": "End date",
  "min_users": "Minimum accounts",
  "viewRecords": "View records",
  "manageUser": "Manage user",
  "user_id": "User ID",
  "email": "Email",
  "username": "Username",
  "status": "Status",
  "r": "Check-in recharge total",
  "tier": "User tier",
  "total_days": "Check-ins",
  "total_amount": "Total rewards",
  "first_checkin": "First check-in",
  "last_checkin": "Last check-in",
  "last_ip": "Last check-in IP",
  "shared_ip_users": "Other accounts on shared IP",
  "pending_email": "Email verification due",
  "actions": "Actions",
  "date": "Check-in date",
  "created_at": "Check-in time",
  "ip": "IP",
  "verification": "Verification",
  "first_date": "First date",
  "last_date": "Last date",
  "emails": "Account emails (up to 5)",
  "yes": "Yes",
  "no": "No",
  "filter": "Filter",
  "rewardPolicy": {
    "title": "Tiered rewards",
    "presetHelp": "Keep the current veteran threshold and fill in the recommended ¥0.01–0.40 reward range, recent recharge tiers and concentration. Save to apply.",
    "applyPreset": "Apply recommended preset",
    "enabled": "Set average rewards by paid recharges in the last 30 days",
    "enabledHelp": "All veteran users receive the base reward, even without recent recharges. Recent paid recharges only determine the reward tier. Count credited paid principal less successful refunds; gifts, redeem codes and administrator credits do not count. When off, the original uniform random rewards apply and configured tiers are kept.",
    "activityOff": "Check-in is disabled. These are theoretical expectations if enabled.",
    "draft": "Unsaved expectations",
    "uniformHelp": "Tiered rewards are off. Rewards are uniformly drawn from the veteran range; the tier settings below are inactive.",
    "uniformUnavailable": "The minimum or maximum reward is invalid, so the uniform reward expectation cannot be calculated.",
    "tierInactive": "Tiered rewards are off",
    "threshold": "Paid recharge range in the last 30 days (¥)",
    "mean": "Target average per check-in (¥)",
    "expected30": "Expected reward for 30 check-ins (¥)",
    "meanRange": "Available target average per check-in: ¥{min}–{max}.",
    "rowExpected30": "Tier {row} expected reward for 30 check-ins",
    "expected30EditHelp": "The daily and 30-day targets can both be edited. Use multiples of ¥0.30 for the 30-day target. Invalid settings still show the entered targets.",
    "invalidExpected30": "Enter a multiple of ¥0.30 from ¥0 to ¥3000. This input was not applied and the previous value was restored.",
    "expected30Unavailable": "Enter a daily target between ¥0 and ¥100 with at most two decimal places to calculate the 30-day expectation.",
    "baseThreshold": "The first tier starts at 0 and is available to all veteran users",
    "baseUpperLabel": "Below this amount (shared with the next tier)",
    "baseAll": "and above (all veteran users)",
    "boundaryPending": "Enter the next tier boundary",
    "invalidBoundary": "Tier {row} has an invalid recharge boundary. Enter ¥0–1,000,000 with at most two decimal places.",
    "rowThreshold": "Tier {row} recent recharge starting amount",
    "rowMean": "Tier {row} average reward",
    "until": "Below ¥{amount}",
    "andAbove": "and above",
    "removeTier": "Remove",
    "removeRow": "Remove tier {row}",
    "addTier": "Add tier",
    "concentration": "Reward concentration",
    "concentrationHelp": "Larger values keep rewards closer to the target average, with a chance of larger rewards. A target at the minimum or maximum gives a fixed reward. The long-term average is unchanged.",
    "previewHelp": "The 30-check-in expectation assumes the user stays in this tier for all 30 check-ins. Daily rewards vary and recent recharge tiers can change. It is not a guarantee or cap for the next 30 days. Applies to veteran users only.",
    "invalidRange": "Check the veteran minimum and maximum rewards.",
    "invalidInput": "Check the target average, concentration and tier count.",
    "invalidTier": "Tier {row} has an invalid amount or threshold. Use a valid amount with at most two decimals.",
    "impossibleMean": "Tier {row}'s target average must be within the veteran minimum and maximum rewards. Adjust the target or reward range.",
    "thresholdOrder": "Tier {row}'s starting amount must exceed the previous tier's. Adjust the shared boundaries.",
    "meanOrder": "Tier {row}'s average reward must not be lower than the previous tier.",
    "notSaved": "These changes have not been saved.",
    "savedToggle": "Switch saved; other drafts are still unsaved."
  },
  "groups": {
    "basic": "General",
    "veteran": "Veteran users",
    "reward": "New user rewards",
    "protection": "New user protection",
    "email": "Email verification"
  },
  "tiers": {
    "veteran": "Veteran",
    "new_funded": "New · funded",
    "new_unfunded": "New · unfunded"
  },
  "verifications": {
    "none": "None",
    "captcha": "Human verification",
    "email": "Email verification"
  },
  "fields": {
    "enabled": {
      "label": "Enable check-in",
      "help": "When disabled, check-in disappears and the original dashboard layout returns."
    },
    "veteran_threshold": {
      "label": "Veteran threshold (¥)",
      "help": "Uses the check-in recharge total. At 0, R ≥ 0 qualifies."
    },
    "veteran_min": {
      "label": "Veteran minimum reward (¥)",
      "help": "Minimum random reward; 0 allows zero."
    },
    "veteran_max": {
      "label": "Veteran maximum reward (¥)",
      "help": "Maximum random reward, at least the minimum."
    },
    "newcomer_min": {
      "label": "New user minimum (¥)",
      "help": "Minimum random reward before reaching the cap."
    },
    "newcomer_max": {
      "label": "New user maximum (¥)",
      "help": "Maximum random reward before reaching the cap; at least the minimum."
    },
    "newcomer_cap": {
      "label": "New user reward cap (¥)",
      "help": "Use the fixed reward after this total; 0 applies it from the first check-in."
    },
    "newcomer_after_cap": {
      "label": "Fixed reward after cap (¥)",
      "help": "Fixed amount per check-in; 0 issues no balance."
    },
    "newcomer_captcha": {
      "label": "Human verification for new users",
      "help": "When off, new users do not need human verification."
    },
    "min_account_age_days": {
      "label": "Minimum account age (days)",
      "help": "Wait this many days; 0 disables the restriction."
    },
    "ip_daily_limit": {
      "label": "Daily new users per IP",
      "help": "Maximum new accounts per IP per day; 0 disables the limit."
    },
    "email_verify_enabled": {
      "label": "Enable email verification",
      "help": "When off, no user needs email verification for check-in."
    },
    "email_verify_first": {
      "label": "Check-ins before first email verification",
      "help": "Unfunded new users must verify on the next check-in after this many."
    },
    "email_verify_every": {
      "label": "Email re-verification interval",
      "help": "Check-ins allowed between email verifications; 0 means verify once."
    },
    "email_verify_skip_reserved": {
      "label": "Exempt third-party sign-in users without a real email from check-in email verification",
      "help": "When disabled, bind a real email when email verification is required. Other check-in checks still apply."
    }
  }
}
