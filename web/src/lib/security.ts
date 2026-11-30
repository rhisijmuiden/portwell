// API for login security: IP rules, brute-force protection, two-factor
// sign-in and bandwidth limits.
import { ApiError } from './api'

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(`/api/v1${path}`, {
    method,
    credentials: 'same-origin',
    headers: body !== undefined ? { 'Content-Type': 'application/json' } : undefined,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new ApiError(res.status, data.error ?? 'http_error', data.message ?? res.statusText)
  return data as T
}

const enc = encodeURIComponent

export type SecProtocol = 'web' | 'ftp' | 'sftp' | 'webdav'
export const secProtocols: SecProtocol[] = ['web', 'ftp', 'sftp', 'webdav']

export interface Bandwidth { upKBps: number; downKBps: number }

export interface IPRule {
  cidr: string
  action: 'allow' | 'deny'
  protocols: SecProtocol[]
  note: string
}

export interface SecuritySettings {
  rules: IPRule[]
  allowlistOnly: SecProtocol[]
  bruteForce: {
    enabled: boolean
    maxAttempts: number
    windowMinutes: number
    blockMinutes: number
    protocols: SecProtocol[]
    exempt: string[]
  }
  twoFactor: { policy: 'optional' | 'admins' | 'all' }
  bandwidth: Partial<Record<SecProtocol, Bandwidth>>
}

export interface Block {
  ip: string
  user?: string
  protocol: string
  failures: number
  until: string
}

export interface SecurityView {
  settings: SecuritySettings
  blocks: Block[]
  yourIp: string
}

export interface TOTPKey { secret: string; uri: string; qr: string }

export interface MFAStatus { available: boolean; enabled: boolean; required: boolean; recoveryCodesLeft: number }

export interface UserBandwidth { limit: Bandwidth; effective: Bandwidth; source: 'none' | 'user' | 'group' }

export const secApi = {
  security: () => request<SecurityView>('GET', '/security'),
  saveSecurity: (s: SecuritySettings) => request<SecurityView>('PUT', '/security', s),
  unblock: (b: { ip?: string; user?: string; all?: boolean }) => request<SecurityView>('POST', '/security/unblock', b),

  mfaLogin: (ticket: string, code: string) =>
    request<{ authenticated: boolean; recoveryCodesLeft: number; usedRecoveryCode: boolean }>('POST', '/auth/login/mfa', { ticket, code }),
  mfaLoginSetup: (ticket: string) => request<TOTPKey>('POST', '/auth/login/mfa/setup', { ticket }),
  mfaLoginEnroll: (ticket: string, code: string) => request<{ authenticated: boolean; recoveryCodes: string[] }>('POST', '/auth/login/mfa/enroll', { ticket, code }),

  myMFA: () => request<MFAStatus>('GET', '/me/mfa'),
  myMFASetup: () => request<TOTPKey>('POST', '/me/mfa/setup', {}),
  myMFAEnable: (code: string) => request<{ recoveryCodes: string[] }>('POST', '/me/mfa/enable', { code }),
  myMFADisable: (code: string) => request<{ ok: boolean }>('POST', '/me/mfa/disable', { code }),
  myRecoveryCodes: (code: string) => request<{ recoveryCodes: string[] }>('POST', '/me/mfa/recovery-codes', { code }),
  resetUserMFA: (id: string) => request<{ ok: boolean }>('DELETE', `/users/${enc(id)}/mfa`),

  userBandwidth: (id: string) => request<UserBandwidth>('GET', `/users/${enc(id)}/bandwidth`),
  setUserBandwidth: (id: string, b: Bandwidth) => request<UserBandwidth>('PUT', `/users/${enc(id)}/bandwidth`, b),
  groupBandwidth: (id: string) => request<{ limit: Bandwidth }>('GET', `/groups/${enc(id)}/bandwidth`),
  setGroupBandwidth: (id: string, b: Bandwidth) => request<{ limit: Bandwidth }>('PUT', `/groups/${enc(id)}/bandwidth`, b),
}
