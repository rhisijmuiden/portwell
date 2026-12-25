# Login security

Admin menu **Access → Security** has four tabs. Changes apply immediately, no restart needed.

## IP access

- **IP rules** allow or deny an address (`203.0.113.7`) or network (`10.0.0.0/8`, IPv6 works too) for every protocol or for selected ones: web interface, FTP/FTPS, SFTP/SCP, WebDAV. A deny rule always wins.
- **Only allowed addresses**: for the protocols you switch on here, only addresses that match an allow rule can connect.
- Portwell refuses to save rules that would block the address you are using for the web interface.
- Behind Zoraxy, add the proxy to `http.trustedProxies` so Portwell sees the real client address. For FTP/SFTP, turn on PROXY protocol in the protocol settings.
- Locked out anyway? Run `portwell reset-ip-rules` on the server and restart Portwell.

## Brute-force protection

After *N* failed sign-ins for one user name from one address within the window, that combination is blocked for the block time. After 3×N failures, the address is blocked for every user name. You choose which protocols are protected and which addresses are never blocked. The **Blocked now** list shows active blocks and lets you lift them. Each block is written to the activity log.

## Two-factor sign-in (TOTP)

Local accounts can turn on two-factor sign-in under **My account**. They get 10 one-time recovery codes. The policy can be *optional*, *required for administrators* or *required for everyone*. When it is required, users set it up at their next sign-in, and invited users set it up right after choosing a password.

- Microsoft 365 accounts use Microsoft's MFA and are not affected.
- They can use that sign-in for WebDAV, FTP and SFTP too, see [Microsoft 365](microsoft-365.md#webdisk-ftp-and-sftp).
- With two-factor sign-in on, FTP, SFTP and WebDAV no longer accept the account password, only app passwords and SSH keys.
- If a user loses their phone, an administrator resets it in the user dialog. The admin token (`portwell reset-token`) is the break-glass sign-in.

## Bandwidth

- **Per protocol** (Security → Bandwidth): the total upload and download speed for all connections of that protocol.
- **Per user** (user dialog): shared across all of that user's sessions.
- **Per group** (group dialog): applies to members without their own limit. When a user is in several limited groups, the most generous limit applies.

A transfer is held to the lowest of the user limit and the protocol limit. Values are in KB/s, and 0 means no limit.
