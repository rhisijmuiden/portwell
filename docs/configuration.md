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

## Behind Zoraxy

Create a proxy rule for your hostname pointing to `http://<portwell-host>:8080`,
enable TLS in Zoraxy, and set `http.publicURL` to the external URL. FTP,
FTPS and SFTP (phase 2) are TCP protocols and are exposed directly or through
Zoraxy's stream proxy.
