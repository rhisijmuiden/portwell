# Configuration

Portwell reads `portwell.yaml` and then applies `PORTWELL_*` environment
variables, which win. Default file locations:

| Platform | Config file | Data folder |
| --- | --- | --- |
| Windows | `C:\ProgramData\Portwell\portwell.yaml` | `C:\ProgramData\Portwell\data` |
| Linux | `/etc/portwell/portwell.yaml` | `/var/lib/portwell` |
| Docker | `/data/portwell.yaml` | `/data` |

Override the file with `--config FILE` or `PORTWELL_CONFIG`.

| YAML key | Environment variable | Default | Meaning |
| --- | --- | --- | --- |
| `http.listen` | `PORTWELL_HTTP_LISTEN` | `:8080` | Address for web UI and API |
| `http.publicURL` | `PORTWELL_HTTP_PUBLIC_URL` | | External URL behind the reverse proxy |
| `http.trustedProxies` | `PORTWELL_HTTP_TRUSTED_PROXIES` (comma list) | | Proxies whose `X-Forwarded-*` headers are trusted |
| `dataDir` | `PORTWELL_DATA_DIR` | see above | Database, keys, token |
| `database.driver` | `PORTWELL_DATABASE_DRIVER` | `sqlite` | `sqlite` or `postgres` |
| `database.dsn` | `PORTWELL_DATABASE_DSN` | `<dataDir>/portwell.db` | SQLite path or PostgreSQL URL |
| `update.channel` | `PORTWELL_UPDATE_CHANNEL` | `production` | Initial channel (the UI setting wins once changed) |
| `update.disabled` | `PORTWELL_UPDATE_DISABLED` | `false` | Turn off self-update |
| `update.repository` | `PORTWELL_UPDATE_REPOSITORY` | `rhisijmuiden/portwell` | GitHub repo with releases |
| `log.level` | `PORTWELL_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

## Ports

| Port | Protocol | Where to set it |
| --- | --- | --- |
| 8080 | Web UI, REST API and WebDAV (`/dav`) | `http.listen` |
| 21 (Docker: 2121) | FTP and explicit FTPS (FTPES) | Protocols page |
| 990 (Docker: 9990) | Implicit FTPS, off by default | Protocols page |
| 2222 | SFTP and SCP | Protocols page |
| 50000-50100 | FTP passive data connections | Protocols page |

Protocol settings live in the database and are changed on the **Protocols**
page; changes apply without a restart. The Windows installer opens these
ports in Windows Firewall when you tick the firewall task. On Linux the
systemd unit has `CAP_NET_BIND_SERVICE`, so port 21 works without root.

## Behind Zoraxy

**Web UI and WebDAV.** Create an HTTP proxy rule for your hostname that points
to `http://<portwell-host>:8080` and turn on TLS in Zoraxy. Set
`http.publicURL` to the external URL (for example
`https://files.example.com`) and `http.trustedProxies` to Zoraxy's address,
so Portwell sees the real client IP for brute-force protection and the
activity log. WebDAV runs on the same port under `/dav`, so it uses Zoraxy's
certificate. Windows Explorer only sends passwords over HTTPS, so map drives
through Zoraxy, not directly to port 8080.

**FTP, FTPS and SFTP.** These are TCP protocols. Either open the ports on the
Portwell host directly, or add a *Stream Proxy* in Zoraxy for each port
(21, 2222, and 990 if used). FTP passive mode needs the whole passive range
(50000-50100 by default) forwarded to the same port numbers, and the
**Passive IP address** on the Protocols page set to the public IPv4 address
clients connect to.

**PROXY protocol.** If Zoraxy's stream proxy sends PROXY protocol headers,
turn on *PROXY protocol* for FTP and/or SFTP on the Protocols page. Portwell
then logs and rate-limits the real client address. Leave it off when clients
connect directly: with it on, connections without the header are refused.

## Storage notes

- **Local disk:** the service account needs read/write access. On Linux the
  systemd unit protects system folders; use a folder under `/srv` or
  `/var/lib/portwell`, or add it to `ReadWritePaths`.
- **SMB:** SMB 2/3 with NTLM. Use a service account with rights on the share.
- **NFS:** NFSv3 with AUTH_SYS. Portwell connects from an unprivileged port,
  so the export needs the `insecure` option (Synology: *Allow connections
  from non-privileged ports*). Set the UID/GID that owns the files.
- **FTP:** explicit or implicit TLS, or plain FTP; connections are pooled.

## WebDAV on Windows

Map a drive with *This PC → Map network drive* and the address shown under
**My account** (for example `\\files.example.com@SSL\dav`). Windows limits
WebDAV downloads to 50 MB by default; raise
`HKLM\SYSTEM\CurrentControlSet\Services\WebClient\Parameters\FileSizeLimitInBytes`
(maximum `4294967295`) and restart the *WebClient* service for larger files.

## Microsoft 365

See [microsoft-365.md](microsoft-365.md).
