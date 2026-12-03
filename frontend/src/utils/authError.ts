interface APIErrorLike {
  message?: string
  response?: {
    data?: {
      detail?: string
      message?: string
    }
  }
}

function extractErrorMessage(error: unknown): string {
  const err = (error || {}) as APIErrorLike
  return err.response?.data?.detail || err.response?.data?.message || err.message || ''
}

export function buildAuthErrorMessage(
  error: unknown,
  options: {
    fallback: string
  }
): string {
  const { fallback } = options
  const message = extractErrorMessage(error)
  return message || fallback
}

// Only new-account rejection uses this predicate; other auth errors keep their existing presentation.
export function isRegistrationIPBlocked(error: unknown): boolean {
  const e = error as { reason?: string; code?: string; response?: { data?: { reason?: string; code?: string } } } | null
  return [e?.reason, e?.code, e?.response?.data?.reason, e?.response?.data?.code].includes('REGISTRATION_IP_BLOCKED')
}

export function isRegistrationIPBlockedRedirect(params: URLSearchParams): boolean {
  return ['error', 'error_message', 'error_description'].some(key => params.get(key) === 'REGISTRATION_IP_BLOCKED')
}

export type RegistrationVerificationMode = '' | 'captcha' | 'email' | 'both'
type RegistrationVerificationError = 'REGISTRATION_CAPTCHA_REQUIRED' | 'REGISTRATION_EMAIL_VERIFICATION_REQUIRED' | 'REGISTRATION_VERIFICATION_REQUIRED' | 'REGISTRATION_VERIFICATION_UNAVAILABLE'

export function registrationModeFromCompletion(data: { registration_verification_mode?: unknown; registration_verification_required?: unknown }): RegistrationVerificationMode {
  const mode = data.registration_verification_mode
  if (mode === 'captcha' || mode === 'email' || mode === 'both') return mode
  return data.registration_verification_required === true ? 'both' : ''
}

export function registrationModeFromError(error: unknown): RegistrationVerificationMode {
  switch (registrationVerificationError(error)) {
    case 'REGISTRATION_CAPTCHA_REQUIRED': return 'captcha'
    case 'REGISTRATION_EMAIL_VERIFICATION_REQUIRED': return 'email'
    case 'REGISTRATION_VERIFICATION_REQUIRED': return 'both'
    default: return ''
  }
}

export function registrationModeNeedsCaptcha(mode: RegistrationVerificationMode): boolean { return mode === 'captcha' || mode === 'both' }
export function registrationModeNeedsEmail(mode: RegistrationVerificationMode): boolean { return mode === 'email' || mode === 'both' }
export function registrationModeError(mode: RegistrationVerificationMode): string {
  return mode === 'captcha' ? 'REGISTRATION_CAPTCHA_REQUIRED' : mode === 'email' ? 'REGISTRATION_EMAIL_VERIFICATION_REQUIRED' : 'REGISTRATION_VERIFICATION_REQUIRED'
}

export function mergeRegistrationModes(a: RegistrationVerificationMode, b: RegistrationVerificationMode): RegistrationVerificationMode {
  const human = registrationModeNeedsCaptcha(a) || registrationModeNeedsCaptcha(b)
  const email = registrationModeNeedsEmail(a) || registrationModeNeedsEmail(b)
  return human && email ? 'both' : human ? 'captcha' : email ? 'email' : ''
}

// Auth responses may use the interceptor's reason or the original HTTP response.
export function registrationVerificationError(error: unknown): RegistrationVerificationError | undefined {
  const e = error as { reason?: string; code?: string; response?: { data?: { reason?: string; code?: string } } } | null
  const values = [e?.reason, e?.code, e?.response?.data?.reason, e?.response?.data?.code]
  if (values.includes('REGISTRATION_CAPTCHA_REQUIRED')) return 'REGISTRATION_CAPTCHA_REQUIRED'
  if (values.includes('REGISTRATION_EMAIL_VERIFICATION_REQUIRED')) return 'REGISTRATION_EMAIL_VERIFICATION_REQUIRED'
  if (values.includes('REGISTRATION_VERIFICATION_REQUIRED')) return 'REGISTRATION_VERIFICATION_REQUIRED'
  if (values.includes('REGISTRATION_VERIFICATION_UNAVAILABLE')) return 'REGISTRATION_VERIFICATION_UNAVAILABLE'
}

export function registrationVerificationRedirectError(params: URLSearchParams): RegistrationVerificationError | undefined {
  return registrationVerificationError({ reason: params.get('error'), code: params.get('error_description') })
    || registrationVerificationError({ reason: params.get('error_message') })
}
