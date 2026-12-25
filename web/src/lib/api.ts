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


// ---------------------------------------------------------------- phase 2

/** Fine-grained rights, see docs/dev/permissions-contract.md. */
export type Perm = 'list' | 'download' | 'upload' | 'append' | 'overwrite' | 'rename' | 'delete' | 'mkdir'
export type Protocol = 'ftp' | 'ftps' | 'sftp' | 'scp' | 'webdav' | 'web'

export interface User {
  id: string
  username: string
  email: string
  displayName: string
  source: 'local' | 'entra'
  entraOid?: string
  isAdmin: boolean
  disabled: boolean
  /** Owns the files this user creates on NTFS storage (Windows servers). */
  windowsAccount?: string
  createdAt: string
  updatedAt: string
  lastLoginAt?: string
}

export interface GroupRef { id: string; name: string }

export interface UserView extends User {
  hasPassword: boolean
  effectiveAdmin: boolean
  groups: GroupRef[]
  online: number
  /** Two-factor sign-in is on for this (local) account. */
  mfa?: boolean
}

export interface Session {
  authenticated: boolean
  admin: boolean
  method?: string
  user?: User
  /** May use sync jobs. */
  sync?: boolean
}

/** Result of a password step: a session, or a second step (two-factor). */
export interface LoginStep {
  authenticated: boolean
  mfa?: 'verify' | 'enroll'
  ticket?: string
}

export interface AuthMethods { token: boolean; password: boolean; entra: boolean }

export interface Member { userId: string; username: string; displayName: string; source: 'manual' | 'entra' }

export interface Group {
  id: string
  name: string
  description: string
  entraGroupId?: string
  isAdmin: boolean
  defaultPerms: string
  defaultPermissions: Perm[]
  memberCount: number
  createdAt: string
  members?: Member[]
}

export interface GroupInput { name: string; description: string; entraGroupId: string; isAdmin: boolean; defaultPerms: Perm[] }

export interface UserInput {
  username: string
  email: string
  displayName: string
  source: 'local' | 'entra'
  isAdmin: boolean
  disabled: boolean
  password?: string
  groupIds: string[]
  /** Left unchanged when absent. */
  windowsAccount?: string
}

export interface AppPassword {
  id: string
  userId: string
  name: string
  protocols: string[]
  createdAt: string
  lastUsedAt?: string
  expiresAt?: string
  /** Only works while Microsoft 365 accepts the user's sign-in. */
  linked?: boolean
}

/** The user's Microsoft 365 sign-in for WebDAV, FTP and SFTP. */
export interface M365Status { available: boolean; status: 'none' | 'ok' | 'reauth'; checkedAt: string | null; strict: boolean }

export interface SSHKey {
  id: string
  userId: string
  name: string
  publicKey: string
  fingerprint: string
  createdAt: string
  lastUsedAt?: string
}

export interface ShareAccess {
  id: string
  name: string
  description: string
  permissions: Perm[]
  /** folder: personal folder; user: set for this user on a share; group: via groups */
  source: 'folder' | 'user' | 'group'
  groups?: string[]
}

/** A folder on a storage backend assigned directly to one user. */
export interface UserFolder {
  id: string
  name: string
  backendId: string
  backendName: string
  backendType: BackendType | ''
  path: string
  permissions: Perm[]
}

/** A share permission set directly for one user (overrides groups). */
export interface UserGrant { shareId: string; shareName: string; permissions: Perm[] }

export interface UserFolderInput { id?: string; name: string; backendId: string; path: string; permissions: Perm[] }

export type BackendType = 'local' | 'smb' | 'nfs' | 'ftp' | 'sftp' | 'onedrive' | 's3' | 'azure' | 'gdrive' | 'dropbox' | 'webdav'

export type S3Provider = 'AWS' | 'Cloudflare' | 'Wasabi' | 'Backblaze' | 'DigitalOcean' | 'Scaleway' | 'Minio' | 'Other'

export interface BackendConfig {
  path?: string
  host?: string
  port?: number
  share?: string
  domain?: string
  username?: string
  password?: string
  export?: string
  uid?: number
  gid?: number
  tls?: string
  skipTlsVerify?: boolean
  maxConnections?: number
  root?: string
  // sftp
  privateKey?: string
  keyPassphrase?: string
  hostKey?: string
  // onedrive
  driveKind?: 'user' | 'site'
  driveUser?: string
  siteUrl?: string
  library?: string
  useSso?: boolean
  tenantId?: string
  clientId?: string
  clientSecret?: string
  // s3
  provider?: S3Provider
  endpoint?: string
  region?: string
  bucket?: string
  accessKey?: string
  /** s3 and azure */
  secretKey?: string
  // azure
  account?: string
  container?: string
  // gdrive
  serviceAccount?: string
  sharedDrive?: string
  impersonate?: string
  folderId?: string
  // dropbox
  appKey?: string
  appSecret?: string
  token?: string
  teamSpace?: boolean
  // webdav
  url?: string
  vendor?: 'nextcloud' | 'owncloud' | 'other'
}

export interface Backend {
  id: string
  name: string
  type: BackendType
  enabled: boolean
  config: BackendConfig
  status: string
  shareCount: number
  /** Files that are on the server but not yet at the cloud provider. */
  pendingUploads?: number
  pendingBytes?: number
  /** Part of pendingUploads: the last attempt failed, Portwell retries. */
  failingUploads?: number
  createdAt: string
  updatedAt: string
}

export interface BackendInput { name: string; type: BackendType; enabled: boolean; config: BackendConfig }

export interface TestResult {
  ok: boolean
  entries: number
  writable: boolean
  writeError?: string
  freeBytes?: number
  totalBytes?: number
  latencyMs: number
  error?: string
  /** sftp: the server's key is not trusted yet; hostKey is its fingerprint. */
  hostKeyUnknown?: boolean
  hostKey?: string
}

export interface Grant {
  subjectType: 'user' | 'group'
  subjectId: string
  subjectName: string
  permissions: Perm[] | null
  effective: Perm[]
}

export interface Share {
  id: string
  name: string
  backendId: string
  path: string
  description: string
  enabled: boolean
  createdAt: string
  updatedAt: string
  backendName: string
  backendType: BackendType
  personal: boolean
  grants: Grant[]
  online: number
}

export interface GrantInput { subjectType: 'user' | 'group'; subjectId: string; permissions: Perm[] | null }

export interface ShareInput { name: string; backendId: string; path: string; description: string; enabled: boolean; grants?: GrantInput[] }

export interface ProtocolSettings {
  publicHost: string
  allowAccountPassword: boolean
  ftp: {
    enabled: boolean
    listen: string
    tls: 'off' | 'optional' | 'required' | string
    implicitEnabled: boolean
    implicitListen: string
    passivePortStart: number
    passivePortEnd: number
    passiveIp: string
    proxyProtocol: boolean
    idleTimeout: number
    banner: string
  }
  sftp: { enabled: boolean; listen: string; scp: boolean; proxyProtocol: boolean; idleTimeout: number }
  webdav: { enabled: boolean; prefix: string }
  tls: { certFile: string; keyFile: string }
}

export interface ProtocolStatus { name: string; enabled: boolean; running: boolean; addr?: string; error?: string; since?: string }

export interface ProtocolsView {
  settings: ProtocolSettings
  status: ProtocolStatus[]
  certificate: Record<string, unknown> | null
  docker: boolean
}

export interface ConnectionInfo {
  username: string
  host: string
  ftp: { enabled: boolean; port: string; tls: string; implicitEnabled: boolean; implicitPort: string }
  sftp: { enabled: boolean; port: string; scp: boolean }
  webdav: { enabled: boolean; url: string; windowsPath: string }
  accountPasswordAllowed: boolean
  m365?: { available: boolean }
}

export interface SyncStatus {
  running: boolean
  lastRun?: string
  lastOk: boolean
  error?: string
  groups: number
  users: number
  created: number
  disabled: number
  durationMs: number
}

export interface EntraSettings {
  enabled: boolean
  tenantId: string
  clientId: string
  clientSecret: string
  requireMfa: boolean
  autoProvision: boolean
  allowedDomains: string[]
  groupSync: boolean
  syncIntervalMinutes: number
  defaultGroupId: string
  /** Microsoft 365 sign-in for WebDAV, FTP and SFTP. */
  fileAccess: boolean
  /** Ordinary app passwords and SSH keys need a valid Microsoft sign-in too. */
  fileAccessStrict: boolean
  fileAccessCheckMinutes: number
}

export interface EntraView extends EntraSettings {
  redirectUri: string
  sync: SyncStatus
  hasSecret: boolean
  permissions: Record<string, string>
}

export interface EntraGroup { id: string; displayName: string; description: string; mail?: string }

export interface Connection {
  id: string
  userId: string
  username: string
  displayName: string
  protocol: Protocol
  remoteAddr: string
  client?: string
  startedAt: string
  lastActive: string
  path: string
  bytesIn: number
  bytesOut: number
}

export interface AuditEntry {
  id: string
  at: string
  userId: string
  username: string
  protocol: string
  action: string
  path: string
  target?: string
  remoteAddr: string
  bytes: number
  ok: boolean
  detail?: string
}

export interface Overview {
  users: number
  groups: number
  shares: number
  backends: number
  connections: number
  connectionsByProtocol: Record<string, number>
  protocols: ProtocolStatus[]
}

export interface Me { user: User | null; admin: boolean; method: string; groups?: GroupRef[]; hasPassword?: boolean }


// ---------------------------------------------------------------- phase 3

export interface FileEntry { name: string; path: string; isDir: boolean; size: number; modTime: string; type?: string }

export interface PresenceConn { id: string; userId: string; username: string; displayName: string; protocol: Protocol; path: string; lastActive: string }

export interface Listing { path: string; permissions: Perm[]; entries: FileEntry[]; presence: PresenceConn[] }

export interface SearchResult { path: string; query: string; entries: FileEntry[]; truncated: boolean }

export interface ShareLink {
  id: string
  userId: string
  username: string
  path: string
  name: string
  isDir: boolean
  allowUpload: boolean
  hasPassword: boolean
  expiresAt?: string
  maxDownloads: number
  downloads: number
  createdAt: string
  lastUsedAt?: string
  expired: boolean
  token?: string
  url?: string
  kind: 'share' | 'request'
  title: string
  message: string
  notify: boolean
  requireName: boolean
  uploads: number
  maxUploads: number
}

export interface LinkInput {
  path: string
  password?: string | null
  expiresAt: string | null
  maxDownloads: number
  allowUpload: boolean
  kind?: 'share' | 'request'
  title?: string
  message?: string
  notify?: boolean
  requireName?: boolean
  maxUploads?: number
}

export interface LinkSettings { enabled: boolean; allowUpload: boolean; allowRequests: boolean; requirePassword: boolean; maxDays: number; defaultDays: number }

export interface PublicLink {
  name: string
  isDir: boolean
  owner: string
  hasPassword: boolean
  unlocked: boolean
  allowUpload: boolean
  expiresAt?: string
  size?: number
  modTime?: string
  kind?: 'share' | 'request'
  title?: string
  message?: string
  requireName?: boolean
  uploadsLeft?: number
}

/** URL helpers for things the browser fetches directly (downloads, previews). */
export const fileUrl = {
  download: (p: string, inline = false) => `/api/v1/files/download?path=${encodeURIComponent(p)}${inline ? '&inline=1' : ''}`,
  zip: (paths: string[]) => `/api/v1/files/zip?${paths.map((p) => `path=${encodeURIComponent(p)}`).join('&')}`,
  upload: (p: string, mode: 'fail' | 'overwrite' | 'rename' = 'fail') =>
    `/api/v1/files/upload?path=${encodeURIComponent(p)}${mode === 'overwrite' ? '&overwrite=1' : mode === 'rename' ? '&rename=1' : ''}`,
  driveScript: (letter: string, label: string) => `/api/v1/me/drive-script?letter=${encodeURIComponent(letter)}&label=${encodeURIComponent(label)}`,
  publicDownload: (token: string, p = '/', inline = false) =>
    `/api/v1/public/links/${encodeURIComponent(token)}/download?path=${encodeURIComponent(p)}${inline ? '&inline=1' : ''}`,
  publicZip: (token: string, p = '/') => `/api/v1/public/links/${encodeURIComponent(token)}/zip?path=${encodeURIComponent(p)}`,
  publicUpload: (token: string, p: string) => `/api/v1/public/links/${encodeURIComponent(token)}/upload?path=${encodeURIComponent(p)}`,
}

const enc = encodeURIComponent

export const api = {
  health: () => request<{ status: string; version: string }>('GET', '/health'),
  login: (token: string) => request<{ authenticated: boolean }>('POST', '/auth/login', { token }),
  logout: () => request<{ authenticated: boolean }>('POST', '/auth/logout', {}),
  info: () => request<SystemInfo>('GET', '/system/info'),
  checkUpdate: (refresh = false) => request<UpdateCheck>('GET', `/system/update${refresh ? '?refresh=1' : ''}`),
  applyUpdate: () => request<{ target: Release; status: UpdateStatus }>('POST', '/system/update', {}),
  updateStatus: () => request<UpdateStatus>('GET', '/system/update/status'),
  setChannel: (channel: Channel) => request<{ channel: Channel }>('PUT', '/system/update/channel', { channel }),

  session: () => request<Session>('GET', '/auth/session'),
  methods: () => request<AuthMethods>('GET', '/auth/methods'),
  passwordLogin: (username: string, password: string) => request<LoginStep>('POST', '/auth/login/password', { username, password }),
  inviteInfo: (token: string) => request<{ username: string; displayName: string }>('GET', `/auth/invite/${enc(token)}`),
  acceptInvite: (token: string, password: string) => request<LoginStep>('POST', `/auth/invite/${enc(token)}`, { password }),
  overview: () => request<Overview>('GET', '/system/overview'),

  me: () => request<Me>('GET', '/me'),
  changePassword: (current: string, next: string) => request<{ ok: boolean }>('PUT', '/me/password', { current, new: next }),
  appPasswords: () => request<AppPassword[]>('GET', '/me/app-passwords'),
  createAppPassword: (name: string, protocols: string[], expiresAt: string | null) =>
    request<{ appPassword: AppPassword; password: string; username: string }>('POST', '/me/app-passwords', { name, protocols, expiresAt }),
  createLinkedPassword: (name: string, protocols: string[]) =>
    request<{ appPassword: AppPassword; password: string; username: string }>('POST', '/me/app-passwords', { name, protocols, linked: true }),
  m365: () => request<M365Status>('GET', '/me/m365'),
  sftpCode: () => request<{ code: string; expiresAt: string }>('POST', '/me/sftp-code', {}),
  deleteAppPassword: (id: string) => request<{ ok: boolean }>('DELETE', `/me/app-passwords/${enc(id)}`),
  sshKeys: () => request<SSHKey[]>('GET', '/me/ssh-keys'),
  addSSHKey: (name: string, publicKey: string) => request<SSHKey>('POST', '/me/ssh-keys', { name, publicKey }),
  deleteSSHKey: (id: string) => request<{ ok: boolean }>('DELETE', `/me/ssh-keys/${enc(id)}`),
  myShares: () => request<ShareAccess[]>('GET', '/me/shares'),
  connectionInfo: () => request<ConnectionInfo>('GET', '/me/connection'),

  users: () => request<UserView[]>('GET', '/users'),
  createUser: (u: UserInput) => request<UserView>('POST', '/users', u),
  updateUser: (id: string, u: UserInput) => request<UserView>('PUT', `/users/${enc(id)}`, u),
  deleteUser: (id: string) => request<{ ok: boolean }>('DELETE', `/users/${enc(id)}`),
  setUserPassword: (id: string, password: string) => request<{ ok: boolean }>('PUT', `/users/${enc(id)}/password`, { password }),
  createInvite: (id: string, hours = 72) => request<{ url: string; kind: 'password' | 'entra'; expiresAt: string | null }>('POST', `/users/${enc(id)}/invite`, { hours }),
  userCredentials: (id: string) => request<{ appPasswords: AppPassword[]; sshKeys: SSHKey[] }>('GET', `/users/${enc(id)}/credentials`),
  revokeUserAppPassword: (id: string, pid: string) => request<{ ok: boolean }>('DELETE', `/users/${enc(id)}/app-passwords/${enc(pid)}`),
  revokeUserSSHKey: (id: string, kid: string) => request<{ ok: boolean }>('DELETE', `/users/${enc(id)}/ssh-keys/${enc(kid)}`),
  userAccess: (id: string) => request<ShareAccess[]>('GET', `/users/${enc(id)}/access`),
  userGrants: (id: string) => request<UserGrant[]>('GET', `/users/${enc(id)}/grants`),
  setUserGrants: (id: string, grants: { shareId: string; permissions: Perm[] }[]) => request<UserGrant[]>('PUT', `/users/${enc(id)}/grants`, grants),
  userFolders: (id: string) => request<UserFolder[]>('GET', `/users/${enc(id)}/folders`),
  setUserFolders: (id: string, folders: UserFolderInput[]) => request<UserFolder[]>('PUT', `/users/${enc(id)}/folders`, folders),

  groups: () => request<Group[]>('GET', '/groups'),
  group: (id: string) => request<Group>('GET', `/groups/${enc(id)}`),
  createGroup: (g: GroupInput) => request<Group>('POST', '/groups', g),
  updateGroup: (id: string, g: GroupInput) => request<Group>('PUT', `/groups/${enc(id)}`, g),
  deleteGroup: (id: string) => request<{ ok: boolean }>('DELETE', `/groups/${enc(id)}`),
  setGroupMembers: (id: string, userIds: string[]) => request<Member[]>('PUT', `/groups/${enc(id)}/members`, { userIds }),

  backends: () => request<Backend[]>('GET', '/storage/backends'),
  createBackend: (b: BackendInput) => request<Backend>('POST', '/storage/backends', b),
  updateBackend: (id: string, b: BackendInput) => request<Backend>('PUT', `/storage/backends/${enc(id)}`, b),
  deleteBackend: (id: string) => request<{ ok: boolean }>('DELETE', `/storage/backends/${enc(id)}`),
  testBackend: (b: BackendInput & { id?: string }) => request<TestResult>('POST', '/storage/test', b),
  testSavedBackend: (id: string) => request<TestResult>('POST', `/storage/backends/${enc(id)}/test`, {}),
  dropboxToken: (b: { appKey: string; appSecret: string; code: string; id?: string }) => request<{ token: string }>('POST', '/storage/dropbox/token', b),
  browseBackend: (id: string, path: string) => request<{ path: string; parent: string; folders: string[] }>('GET', `/storage/backends/${enc(id)}/browse?path=${enc(path)}`),

  shares: () => request<Share[]>('GET', '/shares'),
  createShare: (s: ShareInput) => request<Share>('POST', '/shares', s),
  updateShare: (id: string, s: ShareInput) => request<Share>('PUT', `/shares/${enc(id)}`, s),
  deleteShare: (id: string) => request<{ ok: boolean }>('DELETE', `/shares/${enc(id)}`),
  setGrants: (id: string, grants: GrantInput[]) => request<Share>('PUT', `/shares/${enc(id)}/grants`, grants),

  protocols: () => request<ProtocolsView>('GET', '/settings/protocols'),
  saveProtocols: (s: ProtocolSettings) => request<ProtocolsView>('PUT', '/settings/protocols', s),
  entra: () => request<EntraView>('GET', '/settings/entra'),
  saveEntra: (s: EntraSettings) => request<EntraView>('PUT', '/settings/entra', s),
  testEntra: (s: EntraSettings) => request<{ ok: boolean; error?: string }>('POST', '/settings/entra/test', s),
  syncEntra: () => request<{ ok: boolean; error?: string; status: SyncStatus }>('POST', '/settings/entra/sync', {}),
  searchEntraGroups: (q: string) => request<EntraGroup[]>('GET', `/settings/entra/groups?q=${enc(q)}`),
  authSettings: () => request<{ tokenLogin: boolean; adminAccounts: number }>('GET', '/settings/auth'),
  saveAuthSettings: (tokenLogin: boolean) => request<{ tokenLogin: boolean; adminAccounts: number }>('PUT', '/settings/auth', { tokenLogin }),

  connections: () => request<Connection[]>('GET', '/connections'),
  kick: (id: string) => request<{ ok: boolean }>('DELETE', `/connections/${enc(id)}`),
  activity: (limit = 100, before?: string, user?: string) =>
    request<AuditEntry[]>('GET', `/activity?limit=${limit}${before ? `&before=${enc(before)}` : ''}${user ? `&user=${enc(user)}` : ''}`),

  files: (path: string) => request<Listing>('GET', `/files?path=${enc(path)}`),
  stat: (path: string) => request<{ entry: FileEntry; permissions: Perm[] }>('GET', `/files/stat?path=${enc(path)}`),
  search: (path: string, q: string) => request<SearchResult>('GET', `/files/search?path=${enc(path)}&q=${enc(q)}`),
  mkdir: (path: string) => request<{ path: string }>('POST', '/files/mkdir', { path }),
  move: (from: string[], to: string) => request<{ ok: boolean }>('POST', '/files/move', { from, to }),
  copy: (from: string[], to: string) => request<{ ok: boolean }>('POST', '/files/copy', { from, to }),
  remove: (paths: string[]) => request<{ ok: boolean }>('POST', '/files/delete', { paths }),
  heartbeat: (path: string) => request<{ ok: boolean; id?: string; timeoutSeconds?: number }>('POST', '/presence/heartbeat', { path }),

  myLinks: (path?: string) => request<ShareLink[]>('GET', `/me/links${path ? `?path=${enc(path)}` : ''}`),
  createLink: (l: LinkInput) => request<ShareLink>('POST', '/me/links', l),
  updateLink: (id: string, l: LinkInput) => request<ShareLink>('PUT', `/me/links/${enc(id)}`, l),
  deleteLink: (id: string) => request<{ ok: boolean }>('DELETE', `/me/links/${enc(id)}`),
  linkPolicy: () => request<LinkSettings>('GET', '/links/settings'),
  allLinks: () => request<ShareLink[]>('GET', '/links'),
  revokeLink: (id: string) => request<{ ok: boolean }>('DELETE', `/links/${enc(id)}`),
  linkSettings: () => request<LinkSettings>('GET', '/settings/links'),
  saveLinkSettings: (s: LinkSettings) => request<LinkSettings>('PUT', '/settings/links', s),

  publicLink: (token: string) => request<PublicLink>('GET', `/public/links/${enc(token)}`),
  unlockLink: (token: string, password: string) => request<{ ok: boolean }>('POST', `/public/links/${enc(token)}/unlock`, { password }),
  publicList: (token: string, path: string) => request<{ path: string; entries: FileEntry[] }>('GET', `/public/links/${enc(token)}/list?path=${enc(path)}`),
}

// ---------------------------------------------------------------- phase 4: mail

export type MailSecurity = 'starttls' | 'tls' | 'none'
export type MailAuth = 'auto' | 'none' | 'plain' | 'login' | 'cram-md5' | 'scram-sha-256' | 'xoauth2'
export type MailTemplate = 'invite' | 'invite_entra' | 'password_reset' | 'share_link' | 'uploads_received' | 'quota_warning' | 'virus_found' | 'backup_report' | 'sync_report' | 'sync_digest' | 'sync_held' | 'alert' | 'test'

export interface Branding {
  orgName: string
  primaryColor: string
  accentColor: string
  logoUrl: string
  footerText: string
  supportEmail: string
}

export interface MailSettings {
  enabled: boolean
  host: string
  port: number
  security: MailSecurity
  auth: MailAuth
  username: string
  password?: string
  oauth2: { provider: 'microsoft' | 'google' | 'custom'; flow: 'client_credentials' | 'refresh_token'; tenantId?: string; clientId: string; clientSecret?: string; refreshToken?: string; tokenUrl?: string; scope?: string }
  fromAddress: string
  fromName: string
  replyTo: string
  heloName: string
  skipTlsVerify: boolean
  timeoutSeconds: number
  language: 'en' | 'nl'
  dkim: { enabled: boolean; domain: string; selector: string }
  branding: Branding
}

export interface MailView extends MailSettings {
  hasPassword: boolean
  hasClientSecret: boolean
  hasRefreshToken: boolean
  hasDkimKey: boolean
  dkimRecordName?: string
  dkimRecordValue?: string
  hasLogo: boolean
  templates: MailTemplate[]
}

export interface MailLogEntry {
  id: string
  recipients: string
  subject: string
  template: string
  ok: boolean
  error: string
  createdAt: string
}

export interface InviteResult {
  url: string
  kind: 'password' | 'entra'
  expiresAt: string | null
  sent?: boolean
  mailError?: string
}

// ---------------------------------------------------------------- phase 4: backups

export type TargetType = 'ftp' | 'ftps' | 'sftp' | 'scp' | 'local'

export interface TargetConfig {
  type: TargetType
  host?: string
  port?: number
  tls?: 'explicit' | 'implicit'
  skipTlsVerify?: boolean
  username?: string
  password?: string
  privateKey?: string
  keyPassphrase?: string
  hostKey?: string
  path?: string
}

export interface Schedule {
  mode: 'manual' | 'hourly' | 'daily' | 'weekly'
  every?: number
  time?: string
  weekdays?: number[]
}

export interface JobConfig {
  target: TargetConfig
  system: boolean
  storage: string[]
  exclude?: string[]
  schedule: Schedule
  fullEvery: number
  keepFull: number
  passphrase?: string
  notify: { on: 'never' | 'failure' | 'always'; emails: string[] }
}

export interface BackupRun {
  id: string
  jobId: string
  jobName: string
  kind: 'full' | 'incremental' | 'restore'
  status: 'running' | 'ok' | 'failed'
  setId: string
  files: number
  bytes: number
  error: string
  log?: string
  startedAt: string
  finishedAt?: string
}

export interface BackupJob {
  id: string
  name: string
  enabled: boolean
  lastRunAt?: string
  nextRunAt?: string
  createdAt: string
  updatedAt: string
  config: JobConfig
  lastRun?: BackupRun
}

export interface BackupProgress {
  runId: string
  jobId: string
  jobName: string
  kind: string
  phase: string
  current: string
  files: number
  bytes: number
  startedAt: string
}

export interface TargetTest {
  ok: boolean
  error?: string
  hostKey?: string
  hostKeyNew?: boolean
  hostKeyDiff?: boolean
  sets: number
}

export interface SetInfo {
  id: string
  kind: 'full' | 'incremental'
  base: string
  parent?: string
  jobId: string
  jobName: string
  createdAt: string
  version: string
  database: string
  encrypted: boolean
  files: number
  bytes: number
  stored: number
  totalFiles: number
  sources: { type: 'system' | 'storage'; id?: string; name: string }[]
}

export interface SetSummary {
  info: SetInfo
  sources: { type: 'system' | 'storage'; id?: string; name: string; files: number; bytes: number }[]
  chain: string[]
}

export interface TargetRef {
  jobId?: string
  target?: TargetConfig
  passphrase?: string
  setId?: string
}

export interface RestoreRequest extends TargetRef {
  setId: string
  system: boolean
  storage: { source: string; dest: string }[]
  prefix?: string
  subfolder?: string
  overwrite: boolean
  restart: boolean
}

export const mailApi = {
  get: () => request<MailView>('GET', '/settings/mail'),
  save: (s: MailSettings) => request<MailView>('PUT', '/settings/mail', s),
  test: (settings: MailSettings, to: string, lang: string) => request<{ ok: boolean; error?: string }>('POST', '/settings/mail/test', { settings, to, lang }),
  dkim: (domain: string, selector: string) => request<MailView>('POST', '/settings/mail/dkim', { domain, selector }),
  preview: (branding: Branding, template: MailTemplate, lang: string) =>
    request<{ subject: string; html: string; text: string }>('POST', '/settings/mail/preview', { branding, template, lang }),
  uploadLogo: async (file: File) => {
    const res = await fetch('/api/v1/settings/mail/logo', { method: 'PUT', credentials: 'same-origin', headers: { 'Content-Type': file.type }, body: file })
    const data = await res.json().catch(() => ({}))
    if (!res.ok) throw new ApiError(res.status, data.error ?? 'http_error', data.message ?? res.statusText)
    return data as { ok: boolean }
  },
  deleteLogo: () => request<{ ok: boolean }>('DELETE', '/settings/mail/logo'),
  log: () => request<MailLogEntry[]>('GET', '/mail/log'),
  status: () => request<{ enabled: boolean; language: 'en' | 'nl' }>('GET', '/mail/status'),
  invite: (id: string, body: { hours: number; send: boolean; lang?: string; message?: string; purpose?: 'invite' | 'reset' }) =>
    request<InviteResult>('POST', `/users/${encodeURIComponent(id)}/invite`, body),
  sendLink: (id: string, to: string[], message: string, lang: string) =>
    request<{ ok: boolean; sent: number }>('POST', `/me/links/${encodeURIComponent(id)}/send`, { to, message, lang }),
}

export const backupApi = {
  jobs: () => request<{ jobs: BackupJob[]; progress: BackupProgress | null; targetTypes: TargetType[] }>('GET', '/backups/jobs'),
  create: (name: string, enabled: boolean, config: JobConfig) => request<BackupJob>('POST', '/backups/jobs', { name, enabled, config }),
  update: (id: string, name: string, enabled: boolean, config: JobConfig) => request<BackupJob>('PUT', `/backups/jobs/${encodeURIComponent(id)}`, { name, enabled, config }),
  remove: (id: string) => request<{ ok: boolean }>('DELETE', `/backups/jobs/${encodeURIComponent(id)}`),
  run: (id: string, kind: 'auto' | 'full' | 'incremental') => request<{ runId: string }>('POST', `/backups/jobs/${encodeURIComponent(id)}/run`, { kind }),
  test: (ref: TargetRef) => request<TargetTest>('POST', '/backups/test', ref),
  sets: (ref: TargetRef) => request<SetInfo[]>('POST', '/backups/sets', ref),
  summary: (ref: TargetRef & { setId: string }) => request<SetSummary>('POST', '/backups/sets/summary', ref),
  deleteSet: (ref: TargetRef & { setId: string }) => request<{ removed: string[] }>('POST', '/backups/sets/delete', ref),
  restore: (r: RestoreRequest) => request<{ runId: string }>('POST', '/backups/restore', r),
  runs: (job?: string) => request<{ runs: BackupRun[]; progress: BackupProgress | null }>('GET', `/backups/runs${job ? `?job=${encodeURIComponent(job)}` : ''}`),
  getRun: (id: string) => request<BackupRun>('GET', `/backups/runs/${encodeURIComponent(id)}`),
}

// ---------------------------------------------------------------- activity filters, alerts and statistics

export interface ActivityFilter {
  q?: string
  action?: string
  protocol?: string
  username?: string
  from?: string // YYYY-MM-DD
  to?: string // YYYY-MM-DD (inclusive)
  failed?: boolean
}

export function activityQuery(f: ActivityFilter): string {
  const p = new URLSearchParams()
  if (f.q?.trim()) p.set('q', f.q.trim())
  if (f.action) p.set('action', f.action)
  if (f.protocol) p.set('protocol', f.protocol)
  if (f.username?.trim()) p.set('username', f.username.trim())
  if (f.from) p.set('from', f.from)
  if (f.to) p.set('to', f.to)
  if (f.failed) p.set('failed', '1')
  return p.toString()
}

export interface AlertConfig {
  actions: string[]
  paths: string[]
  users: string[]
  protocols: string[]
  onlyFailures: boolean
  recipients: string[]
  lang: '' | 'en' | 'nl'
  windowMinutes: number
  threshold: number
}

export interface AlertRule {
  id: string
  name: string
  enabled: boolean
  config: AlertConfig
  lastFiredAt: string | null
  firedCount: number
  createdAt: string
  updatedAt: string
}

export interface AlertInput {
  name: string
  enabled: boolean
  config: AlertConfig
}

export type StatsRange = '24h' | '7d' | '30d'

export interface TrafficPoint {
  t: string
  in: number
  out: number
  peak: number
}

export interface StorageStat {
  id: string
  name: string
  type: string
  enabled: boolean
  free: number
  total: number
  supported: boolean
  error?: string
}

export interface Stats {
  range: StatsRange
  from: string
  generatedAt: string
  live: { connections: number; byProtocol: Record<string, number>; users: number; rate?: { in: number; out: number } }
  traffic: { series: TrafficPoint[]; totalIn: number; totalOut: number; byProtocol: { protocol: string; in: number; out: number }[] }
  storage: { backends: StorageStat[]; database: { driver: string; size: number } }
  topUsers: { username: string; uploaded: number; downloaded: number; transfers: number }[]
  actions: { action: string; count: number; failed: number }[]
  summary: { uploads: number; downloads: number; changes: number; failedLogins: number }
}

export const insightsApi = {
  activity: (f: ActivityFilter, limit: number, before?: string) =>
    request<AuditEntry[]>('GET', `/activity?limit=${limit}${before ? `&before=${encodeURIComponent(before)}` : ''}&${activityQuery(f)}`),
  exportUrl: (f: ActivityFilter, format: 'csv' | 'json') => `/api/v1/activity/export?format=${format}&${activityQuery(f)}`,
  alerts: () => request<{ rules: AlertRule[]; mailEnabled: boolean }>('GET', '/alerts'),
  createAlert: (a: AlertInput) => request<AlertRule>('POST', '/alerts', a),
  updateAlert: (id: string, a: AlertInput) => request<AlertRule>('PUT', `/alerts/${encodeURIComponent(id)}`, a),
  deleteAlert: (id: string) => request<{ ok: boolean }>('DELETE', `/alerts/${encodeURIComponent(id)}`),
  testAlert: (a: AlertInput) => request<{ ok: boolean; error?: string }>('POST', '/alerts/test', a),
  stats: (range: StatsRange, refresh = false) => request<Stats>('GET', `/stats?range=${range}${refresh ? '&refresh=1' : ''}`),
}
