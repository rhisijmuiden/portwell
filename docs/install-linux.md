# Install on Linux

Packages are built for amd64 and arm64.

| Distribution | Command |
| --- | --- |
| Debian, Ubuntu | `sudo apt install ./portwell_<version>_linux_amd64.deb` |
| RHEL, Rocky, Alma, Fedora | `sudo dnf install ./portwell_<version>_linux_amd64.rpm` |
| Any other (systemd) | `curl -fsSL https://raw.githubusercontent.com/rhisijmuiden/portwell/main/packaging/linux/install.sh \| sudo sh` |

The script takes `PORTWELL_CHANNEL=test` for the test channel or
`PORTWELL_VERSION=1.2.3` for a specific version.

## Layout

| Path | Contents |
| --- | --- |
| `/opt/portwell/bin/portwell` | The program (owned by the `portwell` user so it can update itself) |
| `/etc/portwell/portwell.yaml` | Configuration ([reference](configuration.md)) |
| `/var/lib/portwell` | Database, keys, certificates, `initial-admin-token.txt` |

Portwell runs as the unprivileged `portwell` user with
`CAP_NET_BIND_SERVICE`, so it can listen on ports 21 and 990.

```sh
sudo systemctl status portwell
sudo journalctl -u portwell -f
sudo cat /var/lib/portwell/initial-admin-token.txt
sudo -u portwell /opt/portwell/bin/portwell reset-token --config /etc/portwell/portwell.yaml
```

## Firewall

```sh
# firewalld
sudo firewall-cmd --permanent --add-port={8080,21,2222}/tcp --add-port=50000-50100/tcp && sudo firewall-cmd --reload
# ufw
sudo ufw allow 8080,21,2222/tcp && sudo ufw allow 50000:50100/tcp
```

## Local folders for storage and backups

The service is sandboxed (`ProtectSystem=full`). To serve files from, or back
up to, a folder outside `/var/lib/portwell`, allow it:

```sh
sudo systemctl edit portwell
# add:
[Service]
ReadWritePaths=/srv/files /mnt/backup
sudo systemctl restart portwell
```

## PostgreSQL

SQLite is the default. For PostgreSQL set `database.driver: postgres` and a
DSN. Backups of a PostgreSQL database use `pg_dump`, and a restore uses
`psql`, so install the PostgreSQL client tools (`postgresql-client`).

## Updates

From the web UI (**Info > Check for updates**), or by installing a newer
package. Both keep your data.
