# Mail

Portwell sends invitations, password links, sharing links and backup
reports through an SMTP server you configure under **System > Mail server**.
Without a mail server everything still works: Portwell then shows the links
for you to copy.

## SMTP server

| Setting | Notes |
| --- | --- |
| Encryption | **STARTTLS** (port 587), **TLS / SMTPS** (port 465) or none (only for a relay on a trusted network). TLS 1.2 is the minimum. |
| Authentication | Automatic (picks the strongest the server offers), PLAIN, LOGIN, CRAM-MD5, SCRAM-SHA-256, **OAuth2 (XOAUTH2)** or none. |
| Sender | Name, address, optional reply-to, HELO name. |
| Default language | English or Dutch, for automatic mails. Invitations and sharing mails let you choose per mail. |

Quick setup buttons fill in Microsoft 365, Gmail, SMTPS and internal relay
settings. **Send test mail** tests the settings on screen before you save.

### Microsoft 365 with OAuth2 (no password)

Microsoft is retiring basic authentication for SMTP. With OAuth2 Portwell
requests its own tokens:

1. In Entra ID, register an application and create a client secret.
2. *API permissions > Add > APIs my organization uses > Office 365 Exchange
   Online > Application permissions > SMTP.SendAsApp*, then grant admin consent.
3. In Exchange Online PowerShell, allow the app to send as the mailbox:

   ```powershell
   New-ServicePrincipal -AppId <client-id> -ObjectId <enterprise-app-object-id>
   Add-MailboxPermission -Identity files@example.com -User <enterprise-app-object-id> -AccessRights FullAccess
   ```

4. In Portwell choose **Microsoft 365 (OAuth2)**, enter the tenant ID, client
   ID and secret, and the mailbox as user name.

### Gmail / Google Workspace

Use an app password with LOGIN/PLAIN, or OAuth2 with the refresh-token flow
(scope `https://mail.google.com/`).

## DKIM

When Portwell sends directly (not through Microsoft 365 or Gmail, which sign
for you), turn on DKIM: **Generate key** creates a 2048-bit RSA key and shows
the DNS TXT record. Publish it, then turn on **Sign outgoing mail**. Also
make sure your SPF record allows the sending server.

## Templates and house style

Under **Templates & house style** you set the organisation name, primary and
accent colour, logo (upload, or an https URL), footer and support address.
The live preview shows every template in English and Dutch:

| Template | Sent when |
| --- | --- |
| Invitation | An admin invites a local user (one-time link to set a password, valid 1 to 14 days) |
| Invitation (Microsoft 365) | An admin sends access details to a Microsoft 365 user |
| New password link | An admin sends a password reset link |
| Sharing link | A user mails a sharing link from the file manager or My links |
| Backup report | After a backup run (on failure, or always) |
| Test mail | **Send test mail** |

Passwords are never sent by mail: invitations contain a one-time link, and
a sharing link's password is left out on purpose.

Mails are multipart (HTML with a plain-text alternative), use inline styles
and tables so they render in Outlook, Gmail and Apple Mail, and carry
`Auto-Submitted: auto-generated`. The logo is served from
`/api/v1/public/brand/logo`, so set `http.publicURL` when Portwell is behind
a proxy.

**Sent mail** lists the last 90 days of mail with errors.
