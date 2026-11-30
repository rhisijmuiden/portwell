# Install with Docker

Images: `ghcr.io/rhisijmuiden/portwell:latest` (production) and `:test`.
They run as an unprivileged user and keep everything in `/data`.

```sh
curl -fsSLO https://raw.githubusercontent.com/rhisijmuiden/portwell/main/docker-compose.yml
docker compose up -d
docker compose logs portwell | grep token
```

## Ports

| Container | Default host | Purpose |
| --- | --- | --- |
| 8080 | 8080 | Web UI, API and WebDAV (`/dav`) |
| 2121 | 21 | FTP and explicit FTPS |
| 9990 | 990 | Implicit FTPS (off by default) |
| 2222 | 2222 | SFTP and SCP |
| 50000-50100 | 50000-50100 | FTP passive ports: publish with the same numbers |

FTP passive mode tells clients an IP address. Set **Protocols > Passive IP
address** to the host's LAN or public IPv4 address.

## Environment

Every config setting has a `PORTWELL_*` variable, for example
`PORTWELL_HTTP_PUBLIC_URL=https://files.example.com` and
`PORTWELL_HTTP_TRUSTED_PROXIES=172.16.0.0/12`. See
[configuration.md](configuration.md).

## Storage and backup folders

Mount host folders you want to serve or back up to, then use the path inside
the container in **Storage** or as a **Folder** backup target:

```yaml
    volumes:
      - portwell-data:/data
      - /srv/files:/files
      - /mnt/backup:/backup
```

## Updates

A container does not replace itself. **Info** shows the new version and the
command to run:

```sh
docker compose pull && docker compose up -d
```

Use the `:test` tag for the test channel.

## Restoring the system in Docker

A system restore is staged in `/data/restore-pending` and activated when the
container starts again. With `restart: unless-stopped` Portwell restarts by
itself after the restore; otherwise run `docker compose restart portwell`.
