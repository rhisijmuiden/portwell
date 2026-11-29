// Typed client for the Portwell REST API (/api/v1).

export class ApiError extends Error {
  constructor(public status: number, public code: string, message: string) {
    super(message)
  }
}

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

export type Channel = 'production' | 'test'
export type InstallMode = 'windows-service' | 'systemd' | 'docker' | 'manual'

export interface BuildInfo {
  version: string
  commit: string
  buildDate: string
  goVersion: string
  os: string
  arch: string
  buildChannel: Channel
}

export interface SystemInfo {
  build: BuildInfo
  channel: Channel
  installMode: InstallMode
  canSelfUpdate: boolean
  database: string
  startedAt: string
  uptimeSeconds: number
  repository: string
  license: string
}

export interface Release {
  version: string
  tag: string
  name: string
  notes: string
  url: string
  prerelease: boolean
  publishedAt: string
}

export interface UpdateCheck {
  currentVersion: string
  channel: Channel
  latest: Release | null
  updateAvailable: boolean
  downgrade: boolean
  canSelfUpdate: boolean
  installMode: InstallMode
  dockerImage?: string
  checkedAt: string
}

export type UpdateState = 'idle' | 'downloading' | 'verifying' | 'installing' | 'restarting' | 'failed'

export interface UpdateStatus {
  state: UpdateState
  target?: string
  error?: string
  updatedAt: string
}

export const api = {
  health: () => request<{ status: string; version: string }>('GET', '/health'),
  session: () => request<{ authenticated: boolean }>('GET', '/auth/session'),
  login: (token: string) => request<{ authenticated: boolean }>('POST', '/auth/login', { token }),
  logout: () => request<{ authenticated: boolean }>('POST', '/auth/logout', {}),
  info: () => request<SystemInfo>('GET', '/system/info'),
  checkUpdate: (refresh = false) => request<UpdateCheck>('GET', `/system/update${refresh ? '?refresh=1' : ''}`),
  applyUpdate: () => request<{ target: Release; status: UpdateStatus }>('POST', '/system/update', {}),
  updateStatus: () => request<UpdateStatus>('GET', '/system/update/status'),
  setChannel: (channel: Channel) => request<{ channel: Channel }>('PUT', '/system/update/channel', { channel }),
}
