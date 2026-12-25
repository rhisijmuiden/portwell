// API client for sync jobs between storage, folders and remote servers.
import { ApiError, type BackendConfig } from './api'

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(`/api/v1/sync${path}`, {
    method,
    credentials: 'same-origin',
    headers: body !== undefined ? { 'Content-Type': 'application/json' } : undefined,
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw Object.assign(new ApiError(res.status, data.error ?? 'http_error', data.message ?? res.statusText), { hostKey: data.hostKey, changed: data.changed })
  return data as T
}

const enc = encodeURIComponent

/** The error for an SSH server whose key nobody trusted yet, or whose key changed. */
export const hostKeyOf = (e: unknown): { key: string; changed: boolean } | null =>
  e instanceof ApiError && e.code === 'host_key' ? { key: (e as unknown as { hostKey: string }).hostKey, changed: !!(e as unknown as { changed: boolean }).changed } : null

export type SyncMode = 'two_way' | 'backup' | 'mirror'
export type ConflictRule = 'keep_both' | 'newest' | 'a' | 'b' | 'ask'
export type SideKey = 'a' | 'b'
export type RemoteType = 'ftp' | 'sftp'

export interface SyncRemote { type: RemoteType; config: BackendConfig; guarded?: boolean }
export interface SyncEndpoint { kind: 'storage' | 'share' | 'remote'; backendId?: string; path: string; remote?: SyncRemote }
export interface SyncSchedule { mode: 'manual' | 'minutes' | 'hourly' | 'daily' | 'weekly'; time?: string; every?: number; weekdays?: number[] }

export interface SyncConfig {
  a: SyncEndpoint
  b: SyncEndpoint
  mode: SyncMode
  deleteOnA: boolean
  deleteOnB: boolean
  conflict: ConflictRule
  recoverable: boolean
  guardPercent: number
  exclude: string[]
  verify: boolean
  limitKBps: number
  retries: number
  retryMinutes: number
  schedule: SyncSchedule
  notify: { on: 'never' | 'failure' | 'always'; emails: string[] }
  logDays: number
}

type Pair = [number, number]
export interface SyncCounts { copies: Pair; updates: Pair; deletes: Pair; bytes: Pair; compares: number; conflicts: number; folders: number }
export type RunStatus = 'running' | 'ok' | 'partial' | 'failed' | 'blocked' | 'cancelled'

export interface SyncSummary {
  status?: RunStatus
  reason?: 'empty' | 'deletes' | 'replaces'
  side?: SideKey
  planned?: SyncCounts
  done?: SyncCounts
  files?: Pair
  total?: Pair
  failed?: number
  skipped?: number
  first?: boolean
}

export interface SyncRun {
  id: string
  jobId: string
  jobName: string
  ownerId: string
  kind: 'run' | 'preview'
  origin: string
  username: string
  status: RunStatus
  summary: SyncSummary | null
  changes: number
  bytes: number
  error: string
  startedAt: string
  finishedAt?: string
}

export interface SyncProgress { phase: string; scanned: Pair; done: number; total: number; bytesDone: number; bytesTotal: number; current: string }
export interface SyncActive { runId?: string; preview: boolean; waiting: boolean; startedAt?: string; progress?: SyncProgress }

export interface SyncJob {
  id: string
  ownerId: string
  ownerName: string
  held: boolean
  holdReason?: 'disabled' | 'deleted' | 'not_allowed'
  name: string
  enabled: boolean
  failures: number
  lastRunAt?: string
  nextRunAt?: string
  createdAt: string
  config: SyncConfig
  own: boolean
  labels: [string, string]
  active?: SyncActive
  recent: SyncRun[]
  conflicts: number
}

export interface SyncOptions {
  admin: boolean
  remotes: boolean
  remoteTypes: RemoteType[]
  defaultExclude: string[]
  minMinutes: number
  canCreate: boolean
  maxJobs?: number
}

export interface SyncOverview { jobs: SyncJob[]; day: { runs: number; failed: number; files: number; bytes: number }; options: SyncOptions }

export const itemActions = ['copy', 'update', 'delete', 'keep_both', 'conflict', 'skip', 'mkdir', 'rmdir', 'compare'] as const
export interface SyncItem { seq: number; at: string; action: string; side: SideKey; path: string; size: number; ok: boolean; reason: string; detail: string }
interface Version { p: string; s?: number; m?: number; d?: boolean }
export interface SyncConflict { key: string; data: { path: string; files: [Version | null, Version | null] }; resolution: string; foundAt: string }

export interface SyncSettings {
  access: 'nobody' | 'everyone' | 'selected'
  groups: string[]
  users: string[]
  remotes: boolean
  networks: string[]
  minMinutes: number
  maxJobs: number
}

export interface SyncDigest { every: 'off' | 'daily' | 'weekly'; time: string; weekday: number; all: boolean; email: string; mail: boolean }
export interface SyncJobInput { name: string; enabled: boolean; config: SyncConfig }

export const syncApi = {
  overview: () => request<SyncOverview>('GET', '/jobs'),
  job: (id: string) => request<SyncJob>('GET', `/jobs/${enc(id)}`),
  create: (j: SyncJobInput) => request<SyncJob>('POST', '/jobs', j),
  update: (id: string, j: SyncJobInput) => request<SyncJob>('PUT', `/jobs/${enc(id)}`, j),
  remove: (id: string) => request<{ ok: boolean }>('DELETE', `/jobs/${enc(id)}`),
  enable: (id: string, enabled: boolean) => request<SyncJob>('PUT', `/jobs/${enc(id)}/enabled`, { enabled }),
  run: (id: string, opts: { preview?: boolean; approve?: string } = {}) => request<SyncJob>('POST', `/jobs/${enc(id)}/run`, opts),
  preview: (id: string) => request<SyncRun>('GET', `/jobs/${enc(id)}/preview`),
  cancel: (id: string) => request<{ ok: boolean }>('POST', `/jobs/${enc(id)}/cancel`, {}),
  takeOver: (id: string) => request<SyncJob>('POST', `/jobs/${enc(id)}/takeover`, {}),
  conflicts: (id: string) => request<SyncConflict[]>('GET', `/jobs/${enc(id)}/conflicts`),
  resolve: (id: string, keys: string[], choice: SideKey | 'both') => request<{ ok: boolean }>('POST', `/jobs/${enc(id)}/conflicts`, { keys, choice }),
  runs: (o: { job?: string; changes?: boolean; limit?: number }) =>
    request<SyncRun[]>('GET', `/runs?${new URLSearchParams({ ...(o.job ? { job: o.job } : {}), ...(o.changes ? { changes: '1' } : {}), limit: String(o.limit ?? 100) })}`),
  items: (id: string, o: { action?: string; q?: string; after?: number; limit?: number }) =>
    request<SyncItem[]>('GET', `/runs/${enc(id)}/items?${new URLSearchParams({ action: o.action ?? '', q: o.q ?? '', after: String(o.after ?? 0), limit: String(o.limit ?? 100) })}`),
  exportUrl: (id: string) => `/api/v1/sync/runs/${enc(id)}/export`,
  browse: (b: { jobId?: string; side: SideKey; remote: SyncRemote; path: string }) => request<{ name: string }[]>('POST', '/remote/browse', b),
  settings: () => request<SyncSettings>('GET', '/settings'),
  saveSettings: (s: SyncSettings) => request<SyncSettings>('PUT', '/settings', s),
  digest: () => request<SyncDigest | null>('GET', '/digest'),
  saveDigest: (d: SyncDigest) => request<SyncDigest>('PUT', '/digest', { every: d.every, time: d.time, weekday: d.weekday, all: d.all }),
}

export type JobState = 'held' | 'waiting' | 'running' | 'paused' | 'blocked' | 'retrying' | 'failed' | 'conflicts' | 'partial' | 'cancelled' | 'new' | 'ok'

/** What a person should know about a job first, most urgent on top. */
export function jobState(j: SyncJob): JobState {
  if (j.held) return 'held'
  if (j.active) return j.active.waiting ? 'waiting' : 'running'
  const last = j.recent[0]
  if (last?.status === 'blocked') return 'blocked'
  if (!j.enabled) return 'paused'
  if (!last) return 'new'
  if (last.status === 'failed') return j.failures > 0 && j.failures <= j.config.retries ? 'retrying' : 'failed'
  if (j.conflicts > 0) return 'conflicts'
  if (last.status === 'running') return 'ok'
  return last.status
}

export const needsAttention = (j: SyncJob) => ['held', 'blocked', 'failed', 'conflicts', 'partial'].includes(jobState(j))

/** Changes a run made or would make on each side. */
export function perSide(c?: SyncCounts): { copies: number; updates: number; deletes: number; bytes: number }[] {
  return [0, 1].map((i) => ({ copies: c?.copies[i] ?? 0, updates: c?.updates[i] ?? 0, deletes: c?.deletes[i] ?? 0, bytes: c?.bytes[i] ?? 0 }))
}

export function defaultConfig(admin: boolean, exclude: string[], minMinutes: number): SyncConfig {
  const side = (): SyncEndpoint => ({ kind: admin ? 'storage' : 'share', backendId: admin ? '' : undefined, path: admin ? '/' : '' })
  return {
    a: side(), b: side(), mode: 'two_way', deleteOnA: true, deleteOnB: true, conflict: 'keep_both', recoverable: true, guardPercent: 25,
    exclude, verify: false, limitKBps: 0, retries: 3, retryMinutes: 5,
    schedule: { mode: 'minutes', every: Math.max(15, minMinutes), time: '02:00', weekdays: [1] }, notify: { on: 'failure', emails: [] }, logDays: 90,
  }
}

export const minuteSteps = [1, 2, 5, 10, 15, 30, 45]
