# Backups and restore

Under **System > Backups** you create backup jobs that store Portwell on
another server, and restore from there, even onto a fresh installation.

## What is backed up

- **Portwell system:** a consistent snapshot of the database (users, groups,
  shares, storage, settings, links), the encryption key that protects stored
  secrets, TLS certificates, SSH host keys and the config file.
- **Files on storage:** any storage backend (local, SMB, NFS, FTP), or all of
  them. File name patterns such as `*.tmp` can be excluded.

## Targets

| Type | Notes |
| --- | --- |
| **SFTP** | Recommended. Password or private key; the server fingerprint is pinned on first use. |
| **SCP** | Classic SCP to a Linux server or NAS (needs a POSIX shell for listing and deleting). |
| **FTPS** | Explicit (port 21) or implicit (port 990) TLS. |
| **FTP** | Plain FTP, for trusted networks only. |
| **Folder** | A local disk, USB disk or mounted NAS share. |

**Test connection** connects, writes a test file and reports how many
backups are already there. For SFTP and SCP it shows the server's SHA-256
fingerprint: check it and click **Trust this fingerprint**. If it changes
later, backups stop with a warning until you trust the new key.

## Full and incremental

The first run is a full backup. Later runs are incremental: they store only
files that are new or changed (size or modification time) since the previous
backup, plus a complete file list. After *N* incrementals (setting
*Incrementals between full backups*) the next run is full again. The system
part is always stored completely; it is small.

**Retention** keeps the newest *K* full backups, each with the incrementals
that build on it; older chains are deleted after a successful run.

## Format and encryption

Each backup is a folder on the target, named after its time and type, e.g.
`20261130T020000Z-full`:

```
info.json                 plain metadata (written last, so incomplete runs are recognised)
manifest.json.zst[.age]   every file, with the backup that holds its data
data-00000[.age] ...      tar stream, zstd compressed, split into parts of 256 MB
```

With a passphrase, the manifest and data are encrypted with
[age](https://age-encryption.org) (scrypt + ChaCha20-Poly1305) before they
leave the server. Keep the passphrase safe: without it the backup cannot be
restored. The format is open: with the passphrase you can restore by hand
with `age -d`, `zstd -d` and `tar`.

## Schedule and reports

Jobs run manually, every 1 to 24 hours, daily or on chosen weekdays at a set
time (server time). With mail configured, a report goes to the addresses you
enter, on failure or after every run. Only one backup or restore runs at a
time.

## Restore

1. **Restore** tab: pick a job, or **Other location** and enter the target
   (for example after reinstalling Portwell on a new server), plus the
   passphrase for encrypted backups.
2. **Show backups** lists the backups on the target, newest first.
3. **Restore** a backup and choose:
   - **Files:** per storage backend, the destination backend, a separate
     folder (safe, default) or the original location, an optional sub-path,
     and whether existing files are overwritten. Incremental backups
     automatically read the full backup and incrementals they build on.
   - **Portwell system:** the database, keys and settings are staged and
     activated when Portwell restarts (automatically, if you leave that on).
     The replaced files are kept in `pre-restore-<time>` in the data folder.
     The restored config file is placed next to the current one as
     `portwell.yaml.restored`, because paths and ports can differ on a new
     machine.

**History** shows every backup and restore run with its log.

## Disaster recovery checklist

1. Install Portwell on the new server and sign in with the admin token.
2. **Backups > Restore > Other location**: enter the target and passphrase.
3. Restore the newest backup with **Portwell system** selected, and the
   storage backends if their files were backed up too.
4. After the restart, sign in with your normal account. Compare
   `portwell.yaml.restored` with the current config if needed.
