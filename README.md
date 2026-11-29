<p align="center">
  <img src="brand/logo/portwell-logo.svg" alt="Portwell" width="300">
</p>

<p align="center">
  <b>Open-source, cross-platform file server</b><br>
  FTP · FTPS · SFTP · SCP · WebDAV · modern web UI · Microsoft 365 sign-in · SMB/NFS/FTP storage
</p>

<p align="center">
  <a href="https://github.com/rhisijmuiden/portwell/actions/workflows/ci.yml"><img src="https://github.com/rhisijmuiden/portwell/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-Apache--2.0-0F7F84" alt="License: Apache 2.0"></a>
</p>

Portwell is free and open source, with every feature included: no paid
tiers, no user limits, no license keys. It runs as a Windows service, a Linux
service or a Docker container, and sits comfortably behind a reverse proxy
such as [Zoraxy](https://zoraxy.aroz.org/).

> **Status:** phase 3 of 4. FTP, FTPS, SFTP, SCP and WebDAV, users and
> groups, Microsoft 365 sign-in, SMB/NFS/FTP storage and the web file manager
> (drag & drop, previews, sharing links, live presence, drive mapping) work.
> Mail and backups arrive in phase 4. See the [roadmap](#roadmap).

## Install

| Platform | How |
| --- | --- |
| **Windows Server 2019+ / Windows 10+** | Download `portwell_<version>_windows_amd64_setup.exe` from [Releases](https://github.com/rhisijmuiden/portwell/releases) and run it. Portwell is installed as the **Portwell File Server** service. The installer shows your admin token at the end. |
| **Debian / Ubuntu** | `sudo apt install ./portwell_<version>_linux_amd64.deb` |
| **RHEL / Rocky / Fedora** | `sudo dnf install ./portwell_<version>_linux_amd64.rpm` |
| **Other Linux** | `curl -fsSL https://raw.githubusercontent.com/rhisijmuiden/portwell/main/packaging/linux/install.sh \| sudo sh` |
| **Docker** | Use [`docker-compose.yml`](docker-compose.yml), which publishes the web, FTP, SFTP and passive ports. |

Then open `http://<server>:8080` and sign in with the admin token. It is
printed in the log on first start and saved to `initial-admin-token.txt` in
the data folder (`C:\ProgramData\Portwell\data`, `/var/lib/portwell` or
`/data` in Docker). Lost it? Run `portwell reset-token`.

### First steps

1. **Storage:** connect a local folder, SMB share, NFS export or FTP server.
2. **Shares:** publish folders from it and grant users or groups access.
3. **Sign-in & SSO:** connect Microsoft 365 ([guide](docs/microsoft-365.md)),
   or add local users and send them an invitation link.
4. Users find their connection details, app passwords and SSH keys under
   **My account**. Running behind Zoraxy? See
   [configuration.md](docs/configuration.md#behind-zoraxy).

## Updates and channels

Open **Info** (top right) to see the version, check for updates and install
them with one click: Portwell downloads the release, verifies its SHA-256
checksum, replaces itself and restarts. Docker installs show the
`docker pull` command instead.

| Channel | Branch | Releases | Docker tag |
| --- | --- | --- | --- |
| **Production** | `main` | `vX.Y.Z` | `:latest` |
| **Test** | `test` | `vX.Y.Z-test.N` (pre-release, published on every push to `test`) | `:test` |

Switch channels in the Info dialog. Moving from test back to production
offers the newest stable release.

## Development

Requirements: Go 1.26+, Node.js 22+.

```sh
make build      # web UI + binary in bin/portwell
make run        # run with data in ./.data
make dev        # Go backend on :8080 + Vite dev server on :5173
make test       # Go and web tests
```

Project layout:

```
brand/            House style: logo, colour tokens, BRAND.md
cmd/portwell/     CLI entry point (run, service, reset-token, healthcheck, version)
internal/config   YAML config + PORTWELL_* environment overrides
internal/server   REST API (/api/v1) and embedded web UI
internal/store    SQLite (default) or PostgreSQL, migrations
internal/svc      Windows service / systemd integration
internal/updater  GitHub release check, verified self-update
web/              React + TypeScript + Tailwind admin UI (English + Dutch)
packaging/        Windows installer (Inno Setup), Linux deb/rpm + install.sh
```

See [docs/architecture.md](docs/architecture.md),
[docs/configuration.md](docs/configuration.md) and
[docs/web-file-manager.md](docs/web-file-manager.md).

## Roadmap

1. **Foundation** ✅ house style, server and web UI skeleton, installers, built-in updates
2. **File server** ✅ FTP, FTPS, SFTP, SCP, WebDAV; users and groups; Microsoft 365 / Entra ID sign-in with app passwords and SSH keys; SMB, NFS and FTP storage backends
3. **Web interfaces** ✅ admin panel, drag & drop file manager with previews, sharing links and live presence, Windows drive mapping
4. **Mail, backups & release**: SMTP server with invite templates, full and incremental backups to FTP/FTPS/SCP with restore

## License

[Apache License 2.0](LICENSE)
