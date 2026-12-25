# Contract: Microsoft 365 sign-in for WebDAV, FTP and SFTP

Windows Explorer (WebDAV) and FTP clients only know a user name and password;
they cannot show the Microsoft sign-in page. Sending the Microsoft password on
to Entra ID (ROPC) does not work with MFA. So:

1. **Linked password** (WebDAV, FTP/FTPS, SFTP/SCP): an app password that only
   works while Microsoft still accepts the user's sign-in. The client can store
   it for good; Portwell re-checks with Entra ID in the background.
2. **Browser sign-in code** (SFTP/SCP): the client shows a link, the user signs
   in there and types the one-time code into the client. The code goes from the
   browser to the client, never the other way round, so approving somebody
   else's connection by accident (device-code phishing) is not possible.

## Settings (`entra`), all in GET/PUT /api/v1/settings/entra

| field | type | default | meaning |
|---|---|---|---|
| `fileAccess` | bool | false | turns 1 and 2 on. Adds `offline_access` to the web sign-in so a refresh token is received |
| `fileAccessStrict` | bool | false | ordinary app passwords and SSH keys of Entra accounts also need a valid Microsoft sign-in. Ignored when `fileAccess` is off |
| `fileAccessCheckMinutes` | int | 60 | 5 to 1440; how often Entra ID is asked again |

`fileAccess` is off by default because `offline_access` may need admin consent.

## Storage: migration `0009_m365_file_access.sql`

- `entra_links(user_id PK -> users ON DELETE CASCADE, refresh_token TEXT (sealed),
  status TEXT 'ok'|'reauth', reason TEXT, checked_at, linked_at, updated_at)`
- `app_passwords.linked BOOLEAN NOT NULL DEFAULT FALSE`

## Rules

- Each successful web sign-in with Microsoft (after the tenant, domain and MFA
  checks) stores the new refresh token with status `ok`.
- At a file sign-in: last good check younger than the interval -> allowed.
  Older -> redeem the refresh token (10 s limit, one call per user at a time),
  store the rotated token, allowed.
- Microsoft refuses (`invalid_grant`, `interaction_required`, `login_required`,
  `consent_required`) -> status `reauth`, refused, open file connections of the
  user are closed.
- Microsoft unreachable, or the app's own secret is wrong -> allowed until 24
  hours after the last good check, then refused. Status stays `ok`.
- No link row, `fileAccess` off, Entra off or a local account -> linked
  passwords are refused.
- A correct password that is refused for this reason is not a brute-force
  failure. WebDAV answers 403 (not 401, so Windows keeps the stored password),
  FTP and SFTP say to sign in again on the website.
- A background check covers users with open file connections.

## API (signed-in user)

- `GET /api/v1/me/m365` ->
  `{ "available": bool, "status": "none"|"ok"|"reauth", "checkedAt": string|null, "strict": bool }`
  Also 200 (`available: false`) for local accounts and the admin token.
  `available`: `fileAccess` and Entra are on and the account is an Entra account.
- `POST /api/v1/me/app-passwords` accepts `"linked": true` (no `expiresAt`
  needed). 409 `m365_signin_required` when status is not `ok`, 409
  `m365_unavailable` when not available. App password objects carry `"linked"`.
- `POST /api/v1/me/sftp-code` -> 201 `{ "code": "ABCD-EFGH", "expiresAt": string }`
  Same 409 errors. One use, 5 minutes, a new code replaces the old one.
- To sign in again: navigate to `/api/v1/auth/entra/login?return=<path>`.
- `GET /api/v1/me/connection` gains `"m365": { "available": bool }`.

The page `/connect` (admin and user router) is what the SFTP prompt links to.
