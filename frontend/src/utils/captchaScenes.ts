import type { PublicSettings } from '@/types'

export type CaptchaScene = 'register' | 'login' | 'forgot_password'
export type CaptchaProvider = 'turnstile' | 'tencent' | 'aliyun'
export interface CaptchaScenePolicy {
  provider: CaptchaProvider
  register: boolean
  login: boolean
  forgot_password: boolean
}

export function captchaSceneFlags(settings: PublicSettings | null | undefined, scene: CaptchaScene, force = false) {
  if (settings?.captcha_scene_policy_invalid) return { turnstile: false, tencent: false, aliyun: false }
  const policy = settings?.captcha_scene_policy
  if (!policy && force) {
    const flags = {
      turnstile: settings?.turnstile_enabled === true,
      tencent: settings?.tencent_captcha_enabled === true,
      aliyun: settings?.aliyun_captcha_enabled === true,
    }
    return Object.values(flags).filter(Boolean).length === 1
      ? flags
      : { turnstile: false, tencent: false, aliyun: false }
  }
  return policy ? {
    turnstile: (force || policy[scene]) && policy.provider === 'turnstile',
    tencent: (force || policy[scene]) && policy.provider === 'tencent',
    aliyun: (force || policy[scene]) && policy.provider === 'aliyun',
  } : {
    turnstile: settings?.turnstile_enabled === true,
    tencent: settings?.tencent_captcha_enabled === true,
    aliyun: settings?.aliyun_captcha_enabled === true,
  }
}

export function captchaConfiguredFlags(
  settings: PublicSettings | null | undefined,
  flags: ReturnType<typeof captchaSceneFlags>
) {
  return {
    turnstile: flags.turnstile && Boolean(settings?.turnstile_site_key?.trim()),
    tencent: flags.tencent && Boolean(settings?.tencent_captcha_app_id?.trim()),
    aliyun: flags.aliyun && Boolean(settings?.aliyun_captcha_scene_id?.trim()) && Boolean(settings?.aliyun_captcha_prefix?.trim())
  }
}
