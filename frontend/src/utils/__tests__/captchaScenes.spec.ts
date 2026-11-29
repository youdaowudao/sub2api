import { describe, expect, it } from 'vitest'
import { captchaSceneFlags } from '../captchaScenes'
import type { PublicSettings } from '@/types'
describe('captcha scene independence',()=>{
  it('does not impose signup captcha on sign-in or reset',()=>{
    const settings={turnstile_enabled:false,captcha_scene_policy:{provider:'turnstile',register:true,login:false,forgot_password:false}} as PublicSettings
    expect(captchaSceneFlags(settings,'register').turnstile).toBe(true)
    expect(captchaSceneFlags(settings,'login').turnstile).toBe(false)
    expect(captchaSceneFlags(settings,'forgot_password').turnstile).toBe(false)
  })
  it('preserves legacy provider flags in the absence of a new policy',()=>{
    const settings={tencent_captcha_enabled:true} as PublicSettings
    expect(captchaSceneFlags(settings,'register').tencent).toBe(true)
    expect(captchaSceneFlags(settings,'login').tencent).toBe(true)
  })
})
