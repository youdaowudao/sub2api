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

type RegistrationVerificationError = 'REGISTRATION_VERIFICATION_REQUIRED' | 'REGISTRATION_VERIFICATION_UNAVAILABLE'

// Auth responses may use the interceptor's reason or the original HTTP response.
export function registrationVerificationError(error: unknown): RegistrationVerificationError | undefined {
  const e = error as { reason?: string; code?: string; response?: { data?: { reason?: string; code?: string } } } | null
  const values = [e?.reason, e?.code, e?.response?.data?.reason, e?.response?.data?.code]
  if (values.includes('REGISTRATION_VERIFICATION_REQUIRED')) return 'REGISTRATION_VERIFICATION_REQUIRED'
  if (values.includes('REGISTRATION_VERIFICATION_UNAVAILABLE')) return 'REGISTRATION_VERIFICATION_UNAVAILABLE'
}

export function registrationVerificationRedirectError(params: URLSearchParams): RegistrationVerificationError | undefined {
  return registrationVerificationError({ reason: params.get('error'), code: params.get('error_description') })
    || registrationVerificationError({ reason: params.get('error_message') })
}
