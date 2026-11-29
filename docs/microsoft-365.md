# Microsoft 365 / Entra ID sign-in

People sign in to the web UI with their work account (OpenID Connect with
PKCE). Their e-mail address is their Portwell user name. FTP, SFTP and
WebDAV clients can't do a Microsoft sign-in, so those users create **app
passwords** or add **SSH keys** under *My account*.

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
| Group sync | `GroupMember.Read.All`, `User.Read.All` | Application, needs admin consent |

To receive the `groups` claim in the token (faster group mapping at
sign-in), add a *groups claim* under *Token configuration*. Portwell falls
back to Microsoft Graph when a user is in too many groups.

## MFA

With **Require multi-factor authentication** on, Portwell checks the
`amr` claim and refuses sign-ins without MFA, even when Conditional Access
would allow them. Enforce MFA with Conditional Access as well.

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
