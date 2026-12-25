import { describe, expect, it } from 'vitest'
import type { BackendConfig, BackendType } from './api'
import { backendDefaults, backendSummary, finalConfig, googleDriveId, initialVariant, missingFields, regionFromEndpoint, serviceAccountEmail, typeGroups } from './storage'

describe('storage types', () => {
  it('every type is in the picker once and has a summary', () => {
    const types = typeGroups.flatMap((g) => g.types)
    expect([...types].sort()).toEqual(Object.keys(backendDefaults).sort())
    for (const type of types) expect(typeof backendSummary({ type, config: backendDefaults[type] })).toBe('string')
  })

  it('summarises the location, never a secret', () => {
    const cases: [BackendType, BackendConfig, string][] = [
      ['sftp', { host: 'web01', port: 2222, username: 'portwell', password: 'geheim', root: '/srv' }, 'sftp://portwell@web01:2222/srv'],
      ['onedrive', { driveKind: 'user', driveUser: 'sanne@contoso.com', root: '/' }, 'sanne@contoso.com'],
      ['onedrive', { driveKind: 'site', siteUrl: 'https://contoso.sharepoint.com/sites/Sales/', library: 'Offers', root: 'EU' }, 'contoso.sharepoint.com/sites/Sales/Offers/EU'],
      ['s3', { provider: 'AWS', bucket: 'contoso', root: '/backup', secretKey: 'geheim' }, 's3://contoso/backup'],
      ['s3', { provider: 'Minio', endpoint: 'https://minio.contoso.com:9000/', bucket: 'data' }, 'minio.contoso.com:9000/data'],
      ['webdav', { url: 'https://cloud.contoso.com/dav/', username: 'portwell', root: '/' }, 'portwell@cloud.contoso.com/dav'],
    ]
    for (const [type, config, want] of cases) expect(backendSummary({ type, config })).toBe(want)
  })
})

describe('finalConfig and missingFields', () => {
  it('drops the alternative that was not chosen and trims pasted values', () => {
    expect(finalConfig('sftp', { host: ' web01 ', password: ' p ', privateKey: 'k', keyPassphrase: 'x' }, 'password')).toEqual({ host: 'web01', password: ' p ', privateKey: '', keyPassphrase: '' })
    expect(finalConfig('gdrive', { serviceAccount: '{}', sharedDrive: 'a', folderId: 'b' }, 'folderId')).toEqual({ serviceAccount: '{}', sharedDrive: '', impersonate: '', folderId: 'b' })
    expect(finalConfig('onedrive', { driveKind: 'user', driveUser: 'a', siteUrl: 'b', useSso: true, clientSecret: 's' }, '')).toMatchObject({ driveUser: 'a', siteUrl: '', clientSecret: '' })
  })

  it('knows what each type needs', () => {
    expect(missingFields('s3', { provider: 'AWS' }, '')).toEqual(['region', 'bucket', 'accessKey', 'secretKey'])
    expect(missingFields('s3', { provider: 'Minio', bucket: 'b', accessKey: 'a', secretKey: 's' }, '')).toEqual(['endpoint'])
    expect(missingFields('onedrive', { useSso: true, driveKind: 'site' }, '')).toEqual(['siteUrl'])
    expect(missingFields('gdrive', { serviceAccount: '{}' }, 'impersonate')).toEqual(['serviceAccount', 'impersonate'])
    expect(missingFields('gdrive', { serviceAccount: '********', sharedDrive: 'a' }, 'sharedDrive')).toEqual([])
    expect(initialVariant('sftp', { privateKey: '********' })).toBe('key')
  })
})

describe('helpers for pasted values', () => {
  it('reads the region from an endpoint', () => {
    expect(regionFromEndpoint('https://s3.eu-central-003.backblazeb2.com')).toBe('eu-central-003')
    expect(regionFromEndpoint('ams3.digitaloceanspaces.com/')).toBe('ams3')
    expect(regionFromEndpoint('https://minio.contoso.com:9000')).toBeUndefined()
  })
  it('takes the id from a Google Drive address and the e-mail from a key', () => {
    expect(googleDriveId('https://drive.google.com/drive/u/0/folders/0AbC-d_9?usp=sharing')).toBe('0AbC-d_9')
    expect(googleDriveId(' 0AbC ')).toBe('0AbC')
    expect(serviceAccountEmail('{"client_email":"p@x.iam.gserviceaccount.com","private_key":"k"}')).toBe('p@x.iam.gserviceaccount.com')
    expect(serviceAccountEmail('null')).toBeNull()
  })
})
