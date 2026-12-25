# Microsoft 365 / Entra ID sign-in

People sign in to the web UI with their work account (OpenID Connect with
PKCE). Their e-mail address is their Portwell user name. FTP, SFTP and
WebDAV clients can't show the Microsoft sign-in page; see
[Webdisk, FTP and SFTP](#webdisk-ftp-and-sftp) for how those users connect.

## App registration

1. Open the [Entra admin center](https://entra.microsoft.com) →
   *Applications → App registrations → New registration*.
2. Supported account types: *Accounts in this organizational directory only*.
3. Redirect URI: platform **Web**, value as shown on Portwell's
   *Sign-in & SSO* page, for example
   `https://files.example.com/api/v1/auth/entra/callback`. Open that page
   through the public (Zoraxy) address so the URI is right.
4. Copy the *Application (client) ID* and *Directory (tenant) ID*.
5. *Certificates & secrets → New client secret*; copy the value.
6. Fill these into *Sign-in & SSO*, press **Test connection**, then turn the
   switch on and save.

### Permissions

| Feature | Microsoft Graph permission | Type |
| --- | --- | --- |
| Sign-in | `openid`, `profile`, `email`, `User.Read` | Delegated (default) |
| Webdisk, FTP and SFTP | `offline_access` | Delegated; in some tenants an administrator must consent |
| Group sync | `GroupMember.Read.All`, `User.Read.All` | Application, needs admin consent |

To receive the `groups` claim in the token (faster group mapping at
sign-in), add a *groups claim* under *Token configuration*. Portwell falls
back to Microsoft Graph when a user is in too many groups.

## MFA

With **Require multi-factor authentication** on, Portwell checks the
`amr` claim and refuses sign-ins without MFA, even when Conditional Access
would allow them. Enforce MFA with Conditional Access as well.

## Webdisk, FTP and SFTP

Windows Explorer and FTP clients only send a user name and a password. A
Microsoft password can't be passed on, because that doesn't work with MFA.
Turn on file access with Microsoft 365 under *Sign-in & SSO* to give people
two other ways in:

- **Linked password** (WebDAV, FTP/FTPS, SFTP/SCP). Made on the website after
  signing in with Microsoft. The client can store it. It works as long as
  Microsoft accepts the user's sign-in, and starts working again after the
  user signs in on the website when Microsoft asks for that.
- **Sign-in code** (SFTP/SCP). The client shows a link to `/connect`. The user
  signs in there and types the code into the client. A code works once, for
  five minutes. Clients that open extra connections ask for a code each time;
  a linked password suits those better.

The link in the SFTP prompt needs the public address: set `http.publicURL`
in the configuration. Without it Portwell only knows the address after an
administrator has used the website since the last restart.

After turning it on, everyone signs in on the website once more, so that
Portwell receives the refresh token (stored encrypted) that it checks with.

### How Portwell checks

- Portwell asks Entra ID again on the interval you set (5 to 1440 minutes,
  60 by default), also for connections that are open. When Entra ID refuses,
  those connections are closed and the password is refused until the user
  signs in on the website.
- When Microsoft can't be reached, or the client secret has expired, file
  access keeps working until 24 hours after the last good check.
- **Strict** makes ordinary app passwords and SSH keys of Microsoft 365
  accounts depend on the same check. Without it they keep working until they
  are removed or the Portwell account is disabled. Automated jobs that use a
  Microsoft 365 account stop when nobody signs in; use a local account there.
  Connections that are open when you turn it on stay until they disconnect.
- A mapped drive (WebDAV) can keep working for about two minutes after a
  refusal, because Portwell remembers a checked password that long.
- Changing the tenant, client ID or allowed domains, or turning on *Require
  multi-factor authentication*, makes everyone sign in again.

### Blocking someone

Disable the account in Entra ID or choose **Revoke sessions** on the user's
page. File access with a linked password ends at the next check. To end it at
once, disable the user in Portwell.

A changed password alone does not end it: Microsoft keeps the refresh tokens
of web apps valid after a password change or most resets
([Microsoft's overview](https://learn.microsoft.com/en-us/entra/identity-platform/refresh-tokens)).

## Accounts and groups

- **Create accounts on first sign-in** on: anyone in the tenant (limited to
  the allowed e-mail domains, if set) gets an account and joins the default
  group. Off: only users an administrator added beforehand can sign in.
- Link a Portwell group to an Entra group by its object ID (or search for it
  on the group page). Members follow the Entra group at every sign-in and at
  every sync run.
- **Group sync** runs on the interval you set, imports members of linked
  groups and disables Portwell users who were removed or blocked in Entra.
- A Portwell group marked *Administrators* makes its members admins, so you
  can manage admin rights from Entra.

## Admin token

The token from `initial-admin-token.txt` signs you in before any admin
account exists. Once an administrator account exists you can turn token
sign-in off on *Sign-in & SSO*. `portwell reset-token` on the server creates
a new token and turns token sign-in back on.
