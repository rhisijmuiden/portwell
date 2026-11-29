# Architecture

Portwell is a single Go binary with the React web UI embedded. The same
binary runs on Windows (as a service), Linux (systemd) and in Docker.

```
            Zoraxy / reverse proxy (TLS)
                        │
        ┌───────────────┴────────────────┐
        │        portwell (Go)           │
        │  HTTP :8080  web UI + /api/v1  │   phase 2: FTP/FTPS :21/:990,
        │  ├─ server   (REST, sessions)  │            SFTP/SCP :22, WebDAV
        │  ├─ updater  (GitHub releases) │
        │  ├─ store    (SQLite/Postgres) │   phase 2: storage backends
        │  └─ svc      (service/systemd) │            (local, SMB, NFS, FTP)
        └────────────────────────────────┘
```

## Components

| Package | Role |
| --- | --- |
| `cmd/portwell` | CLI: `run`, `service install/uninstall/start/stop/restart/status`, `reset-token`, `healthcheck`, `version` |
| `internal/config` | Loads `portwell.yaml`, applies `PORTWELL_*` environment variables, validates |
| `internal/store` | `database/sql` on SQLite (pure Go, no CGO) or PostgreSQL (pgx); embedded SQL migrations |
| `internal/server` | REST API under `/api/v1`, session cookie auth, security headers, SPA serving |
| `internal/updater` | Picks the newest release per channel, downloads it, verifies `checksums.txt`, swaps the binary (with rollback) |
| `internal/svc` | Wraps [kardianos/service](https://github.com/kardianos/service) for Windows SCM and systemd; restarts after an update |
| `internal/webui` | `embed.FS` with the built UI |
| `web/` | React 19, TypeScript, Tailwind CSS 4, TanStack Query, React Router, i18next |

## Authentication

Phase 1 protects the admin UI with a bootstrap **admin token** generated on
first start. Sessions are random 256-bit ids in an `HttpOnly`,
`SameSite=Strict` cookie, stored hashed in the database so they survive
restarts. Phase 2 adds Microsoft 365 / Entra ID sign-in (OIDC) and local
accounts on top of the same session layer; app passwords and SSH keys cover
FTP, SFTP and WebDAV.

## Update flow

1. `GET /api/v1/system/update` lists GitHub releases (cached 5 min) and picks
   the newest one for the selected channel (`production` skips pre-releases).
2. `POST /api/v1/system/update` downloads
   `portwell_<version>_<os>_<arch>.(tar.gz|zip)` and `checksums.txt`,
   verifies the SHA-256, extracts the binary and replaces the running
   executable via `minio/selfupdate` (keeps the old one for rollback).
3. The process exits with code 3; Windows service recovery or systemd
   `Restart=always` starts the new version. In the foreground it re-executes
   itself. The UI polls `/api/v1/health` until the new version answers and
   reloads.
4. Docker installs cannot replace themselves; the UI shows the pull command.

Linux packages install the binary in `/opt/portwell/bin`, owned by the
`portwell` service user, so the unprivileged service can update itself.

## Branches and releases

- `main` = production, `test` = test. Feature work happens on branches and
  merges into `test` first, then `main`.
- Every push to `test` tags `vX.Y.Z-test.N` and publishes a pre-release
  (workflow *Channels*). Run *Channels → Run workflow* with a version to tag
  `main` as a production release.
- The *Release* workflow builds archives and deb/rpm (GoReleaser), the
  Windows installer (Inno Setup) and multi-arch Docker images (GHCR).
