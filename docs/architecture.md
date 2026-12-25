# Architecture

Portwell is a single Go binary with the React web UI embedded. The same
binary runs on Windows (as a service), Linux (systemd) and in Docker.

```
            Zoraxy / reverse proxy (TLS)
                        │
        ┌───────────────┴────────────────┐
        │        portwell (Go)           │
        │  HTTP :8080  web UI, /api/v1,  │   FTP/FTPES :21, FTPS :990
        │              WebDAV /dav       │   SFTP/SCP :2222
        │  ├─ server     (REST, sessions)│
        │  ├─ protocols  (FTP/SFTP/DAV)  │
        │  ├─ vfs        (user view)     │──▶ local disk, SMB, NFS, FTP
        │  ├─ auth/entra (sign-in, MFA)  │──▶ Microsoft Entra ID / Graph
        │  ├─ presence   (who is where)  │
        │  ├─ updater    (GitHub)        │
        │  └─ store      (SQLite/PG)     │
        └────────────────────────────────┘
```

## Components

| Package | Role |
| --- | --- |
| `cmd/portwell` | CLI: `run`, `service install/uninstall/start/stop/restart/status`, `reset-token`, `healthcheck`, `version` |
| `internal/config` | Loads `portwell.yaml`, applies `PORTWELL_*` environment variables, validates |
| `internal/store` | `database/sql` on SQLite (pure Go, no CGO) or PostgreSQL (pgx); embedded SQL migrations |
| `internal/server` | REST API under `/api/v1`, session cookie auth, security headers, SPA serving |
| `internal/protocols` | FTP/FTPS ([ftpserverlib](https://github.com/fclairamb/ftpserverlib)), SFTP and SCP (x/crypto/ssh, pkg/sftp), WebDAV (x/net/webdav); PROXY protocol support; settings applied live |
| `internal/vfs` | Storage backends (local, SMB, NFS, FTP, SFTP, and cloud providers through [rclone](https://rclone.org), see [cloud-storage.md](cloud-storage.md)) as `afero.Fs`, and each user's virtual root: one folder per share, permissions enforced on every call |
| `internal/auth` | Argon2id passwords, app passwords, SSH keys, brute-force limiter |
| `internal/entra` | Microsoft 365 / Entra ID sign-in (OIDC + PKCE, MFA check) and Graph group sync |
| `internal/presence` | Live connections and the folder each one is in (feeds the UI and phase 3's live presence) |
| `internal/audit` | Batched activity log, 180 days retention |
| `internal/secret` | AES-GCM sealing of stored secrets with `<dataDir>/secret.key` |
| `internal/syncer` | Sync jobs: scans both sides, plans against the state of the last run (three-way), checks the guards, copies through a temporary file; queue, retries, holds and mails |
| `internal/updater` | Picks the newest release per channel, downloads it, verifies `checksums.txt`, swaps the binary (with rollback) |
| `internal/svc` | Wraps [kardianos/service](https://github.com/kardianos/service) for Windows SCM and systemd; restarts after an update |
| `internal/webui` | `embed.FS` with the built UI |
| `web/` | React 19, TypeScript, Tailwind CSS 4, TanStack Query, React Router, i18next |

## Authentication

- **Web UI:** Microsoft 365 (OIDC, see [microsoft-365.md](microsoft-365.md)),
  local user name and password, or the bootstrap admin token. Sessions are
  random 256-bit ids in an `HttpOnly`, `SameSite=Strict` cookie, stored
  hashed in the database.
- **FTP, SFTP, WebDAV:** app passwords (any user) or SSH keys (SFTP/SCP).
  Local users may also use their account password when the admin allows it.
  Failed attempts are limited per IP and user (8 per user, 24 per IP, then
  15 minutes blocked).
- **Permissions:** eight separate rights, enforced the same way for every
  protocol:

  | right | allows |
  |---|---|
  | `list` | see folder contents |
  | `download` | read files (download, preview, zip, copy from) |
  | `upload` | create new files (or fill an empty one) |
  | `append` | add to an existing file, resume an upload |
  | `overwrite` | replace or shorten a file that has content |
  | `rename` | rename or move inside a share (a move to another share also needs `download` and `delete` here and `upload` there) |
  | `delete` | delete files and folders |
  | `mkdir` | create folders |

  The names of the first version still work: `read` = list + download,
  `write` = upload + mkdir, and `write` + `delete` together also give
  rename, overwrite and append. A group grant without its own permissions
  uses the group's default permissions. Precedence, most specific first:
  1. **Personal folders** (Users → edit user → Personal folders): a path on
     a storage backend assigned directly to one user, with exactly the
     permissions set there. No share or group needed; the folder is created
     on the storage when the admin saves.
  2. **User grant on a share** replaces what the user gets through groups,
     so an admin can widen or narrow one person's access (an empty set
     takes the share away). Edit them per share or per user
     (`/api/v1/users/{id}/grants`).
  3. **Group grants** on a share are combined (union).

## Users' view of storage

Each user sees one top-level folder per share they can access. A share is a
folder on a storage backend; `{username}` in its path gives each user their
own home folder. Missing share folders are created on first use. The same
view is served over FTP, SFTP, SCP, WebDAV and the web API, so permissions
and the activity log are identical for every protocol.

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
