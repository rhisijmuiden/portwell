// API client for file protection: recycle bin, file versions, storage
// quotas, virus scanning and upload requests.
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

export interface ProtectionSettings {
  trash: { enabled: boolean; days: number }
  versions: { enabled: boolean; keep: number; days: number }
  quota: { warnPercent: number; scanMinutes: number; notifyUser: boolean }
  antivirus: { enabled: boolean; address: string; maxSizeMb: number; action: 'quarantine' | 'delete'; onError: 'allow' | 'block'; notifyAdmins: boolean }
}

export interface ProtectionStats {
  trashItems: number
  trashBytes: number
  versionCount: number
  versionBytes: number
  quarantineItems: number
  quarantineBytes: number
}

export interface BinItem {
  id: string
  kind: 'trash' | 'quarantine'
  backendId: string
  backendName?: string
  path: string
  name: string
  viewPath?: string
  isDir: boolean
  size: number
  userId: string
  username: string
  detail?: string
  deletedAt: string
  expiresAt: string
  canDelete: boolean
}

export interface FileVersion { id: string; size: number; modTime: string; userId: string; username: string; createdAt: string }

export interface VersionList {
  path: string
  versions: FileVersion[]
  current: { size?: number; modTime?: string }
  canRestore: boolean
  enabled: boolean
  keep: number
  days: number
}

export interface UsageRow {
  id: string
  name: string
  detail?: string
  limitBytes: number
  ownLimit?: number
  source?: string
  usedBytes: number
  counted: boolean
  scannedAt?: string
}

export interface QuotaOverview { users: UsageRow[]; groups: UsageRow[]; shares: UsageRow[] }
export interface MyQuota { limitBytes: number; usedBytes: number; counted: boolean; warnPercent: number }
export type QuotaScope = 'user' | 'group' | 'share'

export interface AntivirusTest { ok: boolean; version?: string; eicarDetected?: boolean; scanError?: string; error?: string }

export const protectionApi = {
  settings: () => request<ProtectionSettings>('GET', '/settings/protection'),
  saveSettings: (s: ProtectionSettings) => request<ProtectionSettings>('PUT', '/settings/protection', s),
  testAntivirus: (address: string) => request<AntivirusTest>('POST', '/settings/protection/antivirus/test', { address }),
  stats: () => request<ProtectionStats>('GET', '/protection/stats'),
  allBin: (kind: 'trash' | 'quarantine') => request<BinItem[]>('GET', `/protection/bin?kind=${kind}`),
  adminRestore: (ids: string[]) => request<{ ok: boolean; restored: string[] }>('POST', '/protection/bin/restore', { ids }),
  adminPurge: (ids: string[]) => request<{ ok: boolean }>('POST', '/protection/bin/delete', { ids }),

  myBin: () => request<{ items: BinItem[]; days: number; enabled: boolean }>('GET', '/files/trash'),
  restore: (ids: string[]) => request<{ ok: boolean; restored: string[] }>('POST', '/files/trash/restore', { ids }),
  purge: (ids: string[]) => request<{ ok: boolean }>('POST', '/files/trash/delete', { ids }),

  versions: (path: string) => request<VersionList>('GET', `/files/versions?path=${enc(path)}`),
  restoreVersion: (id: string, path: string) => request<{ ok: boolean }>('POST', `/files/versions/${enc(id)}/restore`, { path }),
  versionUrl: (id: string, path: string) => `/api/v1/files/versions/${enc(id)}/download?path=${enc(path)}`,

  myQuota: () => request<MyQuota>('GET', '/me/quota'),
  quotas: () => request<{ overview: QuotaOverview; warnPercent: number }>('GET', '/quotas'),
  setQuota: (scope: QuotaScope, subjectId: string, limitBytes: number | null) => request<{ ok: boolean }>('PUT', '/quotas', { scope, subjectId, limitBytes }),
  recount: () => request<{ ok: boolean }>('POST', '/quotas/recount', {}),
}

/** Upload request link URL helper (the name and e-mail travel with each file). */
export const requestUploadUrl = (token: string, p: string, from: string, email: string) =>
  `/api/v1/public/links/${enc(token)}/upload?path=${enc(p)}&from=${enc(from)}&email=${enc(email)}`

const GB = 1024 ** 3
/** Bytes to a "GB" number for inputs (one decimal). */
export const toGB = (b: number) => Math.round((b / GB) * 10) / 10
export const fromGB = (gb: number) => Math.round(gb * GB)
