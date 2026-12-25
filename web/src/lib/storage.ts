import type { BackendConfig, BackendType, S3Provider } from './api'

/** What the API returns instead of a stored secret; sending it back keeps the secret. */
export const MASK = '********'

export const typeGroups: { key: 'network' | 'cloud'; types: BackendType[] }[] = [
  { key: 'network', types: ['local', 'smb', 'nfs', 'sftp', 'ftp'] },
  { key: 'cloud', types: ['onedrive', 'gdrive', 'dropbox', 's3', 'azure', 'webdav'] },
]

/** Types that receive files on the server first and upload them in the background. */
export const isCloud = (type: BackendType) => typeGroups[1].types.includes(type)

export const backendDefaults: Record<BackendType, BackendConfig> = {
  local: { path: '' },
  smb: { host: '', port: 445, share: '', domain: '', username: '', password: '', root: '/' },
  nfs: { host: '', port: 0, export: '', uid: 0, gid: 0, root: '/' },
  ftp: { host: '', port: 21, username: '', password: '', tls: 'explicit', skipTlsVerify: false, maxConnections: 4, root: '/' },
  sftp: { host: '', port: 22, username: '', password: '', privateKey: '', keyPassphrase: '', hostKey: '', root: '/' },
  // useSso stays open until we know whether Sign-in & SSO has an app registration.
  onedrive: { driveKind: 'user', driveUser: '', siteUrl: '', library: '', tenantId: '', clientId: '', clientSecret: '', root: '/' },
  s3: { provider: 'AWS', endpoint: '', region: '', bucket: '', accessKey: '', secretKey: '', root: '/' },
  azure: { account: '', secretKey: '', container: '', root: '/' },
  gdrive: { serviceAccount: '', sharedDrive: '', impersonate: '', folderId: '', root: '/' },
  dropbox: { appKey: '', appSecret: '', token: '', teamSpace: false, root: '/' },
  webdav: { url: '', vendor: 'nextcloud', username: '', password: '', root: '/' },
}

export interface S3ProviderInfo {
  label: string
  endpoint?: string
  region?: string
  regionRequired?: boolean
  defaultRegion?: string
  /** Page where the access key is made. */
  keysUrl?: string
}

export const s3Providers: Record<S3Provider, S3ProviderInfo> = {
  AWS: { label: 'Amazon S3', region: 'eu-central-1', regionRequired: true, keysUrl: 'https://console.aws.amazon.com/iam/home#/users' },
  Cloudflare: { label: 'Cloudflare R2', endpoint: 'https://<account-id>.r2.cloudflarestorage.com', region: 'auto', defaultRegion: 'auto', keysUrl: 'https://dash.cloudflare.com/?to=/:account/r2/api-tokens' },
  Wasabi: { label: 'Wasabi', endpoint: 'https://s3.eu-central-1.wasabisys.com', region: 'eu-central-1', keysUrl: 'https://console.wasabisys.com/' },
  Backblaze: { label: 'Backblaze B2', endpoint: 'https://s3.eu-central-003.backblazeb2.com', region: 'eu-central-003', keysUrl: 'https://secure.backblaze.com/app_keys.htm' },
  DigitalOcean: { label: 'DigitalOcean Spaces', endpoint: 'https://ams3.digitaloceanspaces.com', region: 'ams3', keysUrl: 'https://cloud.digitalocean.com/account/api/spaces' },
  Scaleway: { label: 'Scaleway', endpoint: 'https://s3.nl-ams.scw.cloud', region: 'nl-ams', keysUrl: 'https://console.scaleway.com/iam/api-keys' },
  Minio: { label: 'MinIO', endpoint: 'https://minio.contoso.com:9000', region: 'us-east-1' },
  Other: { label: '', endpoint: 'https://s3.example.com', region: 'us-east-1' },
}

/** The region that is part of a provider's endpoint, if there is one. */
export function regionFromEndpoint(endpoint: string): string | undefined {
  const host = endpoint.trim().replace(/^https?:\/\//i, '').split(/[/:]/)[0].toLowerCase()
  return (host.match(/^s3\.([a-z0-9-]+)\.(?:wasabisys\.com|backblazeb2\.com|scw\.cloud)$/) ?? host.match(/^(?:[a-z0-9.-]+\.)?([a-z0-9-]+)\.digitaloceanspaces\.com$/))?.[1]
}

/** Accepts a bare Google Drive id or the address of the folder in the browser. */
export function googleDriveId(input: string): string {
  const s = input.trim()
  return s.match(/^https?:\/\/drive\.google\.com\/.*\/folders\/([\w-]+)/)?.[1] ?? s
}

/** The service account's e-mail address in a pasted JSON key, or null when it is not such a key. */
export function serviceAccountEmail(json: string): string | null {
  try {
    const k = JSON.parse(json) as { client_email?: unknown; private_key?: unknown } | null
    return typeof k?.client_email === 'string' && typeof k.private_key === 'string' ? k.client_email : null
  } catch {
    return null
  }
}

/** Which of the alternative field sets of a form is used (sftp and gdrive). */
export type Variant = 'password' | 'key' | 'sharedDrive' | 'impersonate' | 'folderId' | ''

export function initialVariant(type: BackendType, c: BackendConfig): Variant {
  if (type === 'sftp') return c.privateKey ? 'key' : 'password'
  if (type === 'gdrive') return c.impersonate ? 'impersonate' : c.folderId ? 'folderId' : 'sharedDrive'
  return ''
}

const secrets = new Set(['password', 'privateKey', 'keyPassphrase', 'clientSecret', 'secretKey', 'serviceAccount', 'appSecret', 'token'])

/** The config to send: trimmed, and without values of alternatives that were not chosen. */
export function finalConfig(type: BackendType, config: BackendConfig, variant: Variant): BackendConfig {
  if (type === 'local' || type === 'smb' || type === 'nfs' || type === 'ftp') return config
  const c = Object.fromEntries(Object.entries(config).map(([k, v]) => [k, typeof v === 'string' && !secrets.has(k) ? v.trim() : v])) as BackendConfig
  switch (type) {
    case 'sftp':
      return variant === 'key' ? { ...c, password: '' } : { ...c, privateKey: '', keyPassphrase: '' }
    case 'onedrive': {
      const place = c.driveKind === 'site' ? { driveUser: '' } : { siteUrl: '', library: '' }
      return { ...c, ...place, ...(c.useSso ? { tenantId: '', clientId: '', clientSecret: '' } : {}) }
    }
    case 's3':
      return c.provider === 'AWS' ? { ...c, endpoint: '' } : c
    case 'gdrive':
      return { ...c, sharedDrive: '', impersonate: '', folderId: '', [variant]: c[variant as 'sharedDrive'] }
    default:
      return c
  }
}

type ConfigKey = keyof BackendConfig

/** Fields that are still empty (or no usable key) but needed, apart from the sftp fingerprint. Takes a finalConfig. */
export function missingFields(type: BackendType, c: BackendConfig, variant: Variant): ConfigKey[] {
  const need: Record<BackendType, ConfigKey[]> = {
    local: ['path'],
    smb: ['host', 'share'],
    nfs: ['host', 'export'],
    ftp: ['host'],
    sftp: ['host', 'username', variant === 'key' ? 'privateKey' : 'password'],
    onedrive: [...(c.useSso ? [] : (['tenantId', 'clientId', 'clientSecret'] as ConfigKey[])), c.driveKind === 'site' ? 'siteUrl' : 'driveUser'],
    s3: [...(c.provider === 'AWS' ? [] : (['endpoint'] as ConfigKey[])), ...(s3Providers[c.provider ?? 'Other'].regionRequired ? (['region'] as ConfigKey[]) : []), 'bucket', 'accessKey', 'secretKey'],
    azure: ['account', 'secretKey', 'container'],
    gdrive: ['serviceAccount', variant as ConfigKey],
    dropbox: ['appKey', 'appSecret', 'token'],
    webdav: ['url', 'username', 'password'],
  }
  return need[type].filter((k) => !c[k] || (k === 'serviceAccount' && c[k] !== MASK && !serviceAccountEmail(c[k] ?? '')))
}

export function backendSummary(b: { type: BackendType; config: BackendConfig }): string {
  const c = b.config
  const root = c.root && c.root !== '/' ? (c.root.startsWith('/') ? c.root : '/' + c.root) : ''
  const bare = (url?: string) => (url ?? '').replace(/^https?:\/\//i, '').replace(/\/+$/, '')
  switch (b.type) {
    case 'local':
      return c.path ?? ''
    case 'smb':
      return `\\\\${c.host}\\${c.share}${c.root && c.root !== '/' ? c.root.replaceAll('/', '\\') : ''}`
    case 'nfs':
      return `${c.host}:${c.export}${c.root && c.root !== '/' ? c.root : ''}`
    case 'ftp':
      return `ftp${c.tls && c.tls !== 'none' ? 's' : ''}://${c.username ? c.username + '@' : ''}${c.host}${c.port ? ':' + c.port : ''}${c.root ?? ''}`
    case 'sftp':
      return `sftp://${c.username ? c.username + '@' : ''}${c.host}${c.port && c.port !== 22 ? ':' + c.port : ''}${root}`
    case 'onedrive':
      return c.driveKind === 'site' ? `${bare(c.siteUrl)}${c.library ? '/' + c.library : ''}${root}` : `${c.driveUser ?? ''}${root}`
    case 's3':
      return `${c.provider === 'AWS' || !c.endpoint ? 's3:/' : bare(c.endpoint)}/${c.bucket ?? ''}${root}`
    case 'azure':
      return `${c.account}.blob.core.windows.net/${c.container}${root}`
    case 'gdrive':
      return `${c.impersonate || c.sharedDrive || c.folderId || 'Google Drive'}${root}`
    case 'dropbox':
      return `dropbox:${root || '/'}`
    case 'webdav':
      return `${c.username ? c.username + '@' : ''}${bare(c.url)}${root}`
    default:
      return ''
  }
}
