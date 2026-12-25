# Storage connections contract

One server account per connection. Who may do what is decided by Portwell's
shares, grants and personal folders, never by the provider.

`GET /api/v1/storage/types` → `["local","smb","nfs","ftp","sftp","onedrive","s3","azure","gdrive","dropbox","webdav"]`

## `config` per type

Secrets (marked *) are sealed at rest and returned as `"********"`; sending
the mask back keeps the stored value. `root` (start folder) exists for every
type except `local`.

| type | fields |
| --- | --- |
| `sftp` | `host`, `port` (22), `username`, `password`*, `privateKey`* (OpenSSH/PEM text), `keyPassphrase`*, `hostKey` (`SHA256:…`, required to save) |
| `onedrive` | `driveKind` (`user` \| `site`), `driveUser` (UPN, for `user`), `siteUrl` (for `site`), `library` (optional, for `site`; empty = default document library), `useSso` (bool: use the app registration of Sign-in & SSO), otherwise `tenantId`, `clientId`, `clientSecret`* |
| `s3` | `provider` (`AWS`, `Cloudflare`, `Wasabi`, `Backblaze`, `DigitalOcean`, `Scaleway`, `Minio`, `Other`), `endpoint` (required unless AWS), `region`, `bucket`, `accessKey`, `secretKey`* |
| `azure` | `account`, `secretKey`*, `container` |
| `gdrive` | `serviceAccount`* (JSON key text), `sharedDrive` (id) or `impersonate` (user e-mail) or `folderId` (folder shared with the service account); at least one |
| `dropbox` | `appKey`, `appSecret`*, `token`* (from the endpoint below), `teamSpace` (bool) |
| `webdav` | `url`, `vendor` (`nextcloud`, `owncloud`, `other`), `username`, `password`* |

## Test

`POST /api/v1/storage/test` and `POST /api/v1/storage/backends/{id}/test`
return the existing `TestResult` plus, for `sftp` without a trusted key,
`{ok:false, hostKeyUnknown:true, hostKey:"SHA256:…"}`. Show the fingerprint,
let the admin trust it (put it in `config.hostKey`) and test again.

## Dropbox sign-in

1. Open `https://www.dropbox.com/oauth2/authorize?client_id=<appKey>&response_type=code&token_access_type=offline`
   in a new tab; Dropbox shows a code.
2. `POST /api/v1/storage/dropbox/token` `{appKey, appSecret, code, id?}` →
   `{token}` (sealed). Put it in `config.token`, then test and save. `id` is
   the backend being edited, so a masked `appSecret` can be resolved.
   Errors: 400 with a message.

## Uploads that are still on their way

Cloud types (`onedrive`, `s3`, `azure`, `gdrive`, `dropbox`, `webdav`) accept
a file on the server first and send it to the provider in the background.
Every backend object in the API has `pendingUploads`, `pendingBytes` and
`failingUploads` (numbers, 0 for other types; failing ones are retried and
are included in pending).

`PUT` with another destination (account, bucket, drive…) and `DELETE` answer
409 `uploads_pending` while `pendingUploads > 0`; `?force=1` drops the waiting
files.

`TestResult.writeError` says why a provider refused the test file.
