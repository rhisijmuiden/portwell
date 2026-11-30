# File protection

Portwell protects files the same way on every protocol: the web UI, WebDAV,
FTP, FTPS, SFTP and SCP. Everything is configured under **Files → File
protection** and **Files → Quotas**.

## Recycle bin

Deleted files and folders are moved to a hidden `/.portwell/trash` folder on
the same storage backend, so deleting and restoring are instant, also on SMB,
NFS and FTP backends. Users see their own deleted items under **Recycle bin**;
admins see everything under **File protection → All deleted items**.

- Items are kept for a configurable number of days (default 30).
- Temporary files such as Office lock files (`~$…`), `.tmp`, `.filepart` and
  `Thumbs.db`, and empty files, skip the bin.
- A restored item goes back to its old place. If that name is taken, it gets
  ` (restored)` added to its name.

The `/.portwell` folder is hidden from every user and protocol. Backups skip
the quarantine folder inside it.

## File versions

When a file is replaced (an upload over an existing file, a save from Office
on a mapped drive, a rename onto an existing name), the old content is kept
as a version. Open **Version history** from a file's menu in the web UI to
download or restore one. Restoring keeps the current content as a version
too, so nothing is lost. Defaults: 10 versions per file, kept 30 days.

## Quotas

Quotas can be set on users, groups and shares under **Files → Quotas**.

- A **user quota** limits personal storage: home folders (share paths with
  `{username}`) and personal folders together.
- A **group quota** is the default for its members. With several groups the
  largest applies. A user's own quota always wins; "Unlimited" on a user
  removes any group quota.
- A **share quota** limits the total size of a shared folder.

Writes that would go over a quota are refused (HTTP 507 in the web UI and the
matching error on FTP and SFTP). Usage is updated on every write and recounted
in the background (default every 60 minutes, or with **Recount now**). When a
user or share passes the warning level (default 90%), a mail is sent once using
the **Storage almost full** mail template.

## Virus scanning (ClamAV)

Portwell can scan every upload with a ClamAV daemon (clamd) before anyone can
download it. Turn on **Scan uploads** and enter the clamd address:

| Install | Address |
| --- | --- |
| Docker | Uncomment the `clamav` service in `docker-compose.yml`, use `tcp://clamav:3310` |
| Linux | `apt install clamav-daemon`, use `unix:///run/clamav/clamd.ctl` |
| Windows | Run ClamAV's `clamd`, use `tcp://127.0.0.1:3310` |

**Test connection** checks that clamd answers and detects the EICAR test file.
An infected file is moved to quarantine (or deleted, if you prefer), the
uploader gets an error, admins get a **Virus blocked** mail and the event is
written to the activity log. Admins can release or delete quarantined files.
If clamd cannot be reached, uploads are either allowed or refused, as you
choose. Files above the size limit (default 100 MB) are not scanned.

## Upload requests

From a folder's menu, **Request files** creates a link where someone without
an account can upload files into that folder. They cannot see or download
anything in it. You can add a title and message, require the uploader's name,
limit the number of files, set an expiry date and a password. Files are never
overwritten. You get one mail per batch of uploads (the **Files received**
template). Admins can turn upload requests off under **Settings → Sharing
links**.
