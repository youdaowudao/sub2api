export function sessionIdentity(token: string | null, accountId: number) {
  if (!token) return null
  try {
    const encoded = token.split('.')[1].replace(/-/g, '+').replace(/_/g, '/')
    const claims = JSON.parse(atob(encoded)) as { sid?: unknown; user_id?: unknown }
    if (claims.user_id !== accountId) return null
    return typeof claims.sid === 'string' && claims.sid ? 'sid:' + claims.sid : token
  } catch {
    return null
  }
}
