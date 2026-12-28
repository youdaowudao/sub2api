import { decode, encode, type ConnectRequest } from './autoConnectRequest'

const algorithm = { name: 'ECDH', namedCurve: 'P-256' }
const utf8 = new TextEncoder()

export function importConnectKey(req: ConnectRequest) {
  return crypto.subtle.importKey('raw', decode(req.public), algorithm, false, [])
}

export async function sealConnectMessage(
  req: ConnectRequest,
  peer: CryptoKey,
  payload: { items: unknown[] } | { stage: 'LOGIN_REQUIRED' }
) {
  const site = await crypto.subtle.generateKey(algorithm, false, ['deriveBits'])
  const shared = new Uint8Array(await crypto.subtle.deriveBits({ name: 'ECDH', public: peer }, site.privateKey, 256))
  const digest = await crypto.subtle.digest('SHA-256', new Uint8Array([...shared, ...utf8.encode(req.id)]))
  const key = await crypto.subtle.importKey('raw', digest, 'AES-GCM', false, ['encrypt'])
  const iv = crypto.getRandomValues(new Uint8Array(12))
  const stage = 'stage' in payload
  const additionalData = utf8.encode(`usegoodai:${req.v}:${req.port}:${req.id}${stage ? ':login-required' : ''}`)
  const body = utf8.encode(JSON.stringify({
    v: req.v, port: req.port, id: req.id,
    ...(req.v === 2 && { site_id: req.site_id, web_origin: window.location.origin,
      selected_key_id: req.selected_key_id, intent: req.intent }),
    ...payload
  }))
  const sealed = await crypto.subtle.encrypt({ name: 'AES-GCM', iv, additionalData }, key, body)
  const pub = await crypto.subtle.exportKey('raw', site.publicKey)
  const result = encode(new Uint8Array([...new Uint8Array(pub), ...iv, ...new Uint8Array(sealed)]))
  if (result.length > 32768) throw Error('TOO_LARGE')
  return `http://127.0.0.1:${req.port}/${stage ? 'login-required' : 'return'}#${result}`
}
