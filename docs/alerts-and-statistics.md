# Activity export, alerts and statistics

## Activity log export

**System > Activity log** can be filtered by text (path, user, address or
detail), action, protocol, user name, date range and failures only. The
**Export CSV** and **Export JSON** buttons download everything that matches
the current filters, not just the rows on screen. The CSV starts with a UTF-8
byte order mark so Excel shows accents correctly, and cells that start with
`=`, `+`, `-` or `@` are prefixed with `'` so a spreadsheet never runs them as
formulas. Every export is itself recorded in the log.

API: `GET /api/v1/activity/export?format=csv|json&q=&action=upload,delete&protocol=&username=&from=2026-11-01&to=2026-11-30&failed=1`

## Alerts

**System > Alerts** mails people when activity matches a rule. Start from a
template (folder changes, failed sign-ins, downloads) or set every filter:

| Setting | Meaning |
|---|---|
| Folders | One per line, as users see them. Subfolders are included. `*` matches one name (`/Teams/*/Finance`). `/` means everywhere. Empty also matches events without a folder, such as sign-ins. |
| Actions | Upload, download, delete, rename, create folder, copy, sign-in. None selected matches everything, including admin changes. |
| Users / protocols | Limit the rule to some user names or protocols. |
| Only failed events | For example failed sign-ins or refused uploads. |
| Bundle events for | Events are collected and sent as one mail per period (right away, 5 min, 15 min, 1 hour, 1 day), so a bulk upload gives one mail. |
| Minimum events | Only mail when at least this many events happen in the period, e.g. 5 failed sign-ins in 15 minutes. |

A mail lists the first 25 events and links to the activity log. Mails go
through the SMTP server under **System > Mail server** and use the house
style; the template is called *Alert*. **Send test mail** in the editor sends
an example to the recipients.

## Statistics

**Overview > Statistics** shows, for 24 hours, 7 or 30 days:

- live sessions and users, and the current throughput;
- uploaded and downloaded data per hour or day, per protocol, and the most
  active users;
- failed sign-ins and file changes;
- free space on every storage location (local disks and SMB; NFS and FTP do
  not report it) and the database size.

Traffic is counted for every protocol (FTP, FTPS, SFTP, SCP, WebDAV and the
web file manager) and stored per hour for 400 days.
