import type { PublicSettings } from '@/types'

export type CaptchaScene = 'register' | 'login' | 'forgot_password'
export type CaptchaProvider = 'turnstile' | 'tencent' | 'aliyun'
export interface CaptchaScenePolicy {
  provider: CaptchaProvider
  register: boolean
  login: boolean
  forgot_password: boolean
}

export function captchaSceneFlags(settings: PublicSettings | null | undefined, scene: CaptchaScene) {
  if (settings?.captcha_scene_policy_invalid) return { turnstile: false, tencent: false, aliyun: false }
  const policy = settings?.captcha_scene_policy
  return policy ? {
    turnstile: policy[scene] && policy.provider === 'turnstile',
    tencent: policy[scene] && policy.provider === 'tencent',
    aliyun: policy[scene] && policy.provider === 'aliyun',
  } : {
    turnstile: settings?.turnstile_enabled === true,
    tencent: settings?.tencent_captcha_enabled === true,
    aliyun: settings?.aliyun_captcha_enabled === true,
  }
}
