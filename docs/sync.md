# Sync jobs

Portwell can keep two folders on different systems the same: a NAS and a
Windows file server, or an FTP server somewhere on the internet and a folder
of yours. Open **Files > Sync jobs** and choose **New sync job**; a wizard asks
for the two folders, the direction, the rules and the schedule. The last step
can show a preview of everything the first run would do, before anything is
copied or deleted.

## What can be synced

| Side | Who | Notes |
| --- | --- | --- |
| Storage | Administrators | Any connection under **Storage**: SMB shares (UniFi UNAS, Synology, Windows), NFS, local disks, FTP, SFTP and [cloud storage](cloud-storage.md) such as OneDrive and S3. |
| My folders | Users | Only folders they have rights on. |
| Other server | Both | An FTP, FTPS or SFTP (SSH) server that only exists in this job. The password is stored encrypted and never shown again. For SFTP you confirm the fingerprint of the server once. |

## Directions

- **Two-way**: new and changed files go both ways. Per side you choose whether
  deletions are carried over. Switch it off for one side and that side keeps
  everything, like a kind of backup. A file that was deleted on the other side
  is not put back there.
- **Backup**: new and changed files go from A to B. Nothing is ever deleted on B.
- **Mirror**: B becomes an exact copy of A. Files that only exist on B are deleted.

When a file changed on both sides since the last run, the job keeps both
versions by default: the older one gets another name. You can also let the
newest or one of the sides win, or be asked every time.

## Safety net

- **Recoverable**: deleted files go to the recycle bin and replaced files become
  an earlier version (see [file protection](file-protection.md)). On a
  server entered in the job they move to `.portwell/trash` in the synced folder
  for 30 days.
- **Brake**: a run that would delete or replace more than 25% of the files on a
  side (you can change this) does nothing and waits for approval. The same
  happens when a side is suddenly empty, for example because a disk is not
  mounted. This also limits the damage of ransomware on one of the systems.
- Files are copied under a temporary name and only take the place of the old
  file once they are complete. An interrupted run continues the next time.
- Files that are still being written wait for the next run.
- Symbolic links are never followed.

A sync job is not a full replacement for a [backup](backups.md): a mistake that
nobody notices travels along to the other side.

## When something goes wrong

A failing job is never switched off. Portwell tries again a few times first
(3 times, 5 minutes apart, unless you change it). Only when that does not help
does it send a mail. After that the job keeps to its normal schedule, and the
next mail comes only after it has worked in between.

## Reports

The dashboard shows every job with its last 20 runs. Open a job for the full
report: every run, the files it fetched, replaced, deleted or skipped and why,
with search and a CSV export. The details are kept for 90 days. Every run and
every change to a job is also in the activity log.

**Status mail** sends an overview every day or every week. Everybody chooses
this for themselves.

## Sync jobs of users

By default only administrators can create sync jobs. Under **Sync jobs >
Access** you allow everyone, or the groups and users you choose. You also set
the shortest time between runs and the number of jobs per user.

- A job can never do more than its owner. The rights on the folder are checked
  again at every run, and every few minutes during it. Without the right to delete, nothing is deleted there.
- When the account is disabled or deleted, or loses the right to have sync
  jobs, all jobs of that person go **on hold** right away, including a run that
  is busy. Nothing is thrown away. Administrators get a mail and see the jobs on
  the dashboard. **Take over** turns a job into a job of the server, which
  keeps running whatever happens to that account. When the account is enabled
  again, the jobs that were not taken over continue by themselves.
- Jobs created by administrators belong to the server and do not depend on an
  account.
- Users may enter an FTP or SFTP server of their own, unless you switch that off. These
  servers can only have an address on the internet: your internal network
  cannot be reached this way. Add addresses under **Internal addresses that are
  allowed** if a job needs one. This rule stays in force after a job is taken over.
  The addresses and networks of the machine Portwell runs on are refused as
  well. Portwell cannot recognise two kinds of address: other parts of your
  network with public (IPv6) addresses, and, in Docker or behind NAT, your own
  public address. If those hold something sensitive, block them in the
  firewall for this machine, or switch servers of users off.
- To keep one user from filling up the server, a job of a user handles at most
  500,000 items per side, and 100,000 in one folder on a server of their own.
  A report lists at most 20,000 lines and is kept for 30 to 365 days; lines about
  skipped items for 7 days. The
  bandwidth limits of the user apply too.
- Jobs of the server go first. A user's run that is in the way stops and
  continues afterwards.

## Good to know

- Names that only differ in capitals are the same file for a sync job, because
  Windows and most NAS systems see it that way. The second one is skipped and
  reported.
- Plain FTP servers often store times without seconds or cannot set them.
  Portwell remembers what it saw after every run, so this does not cause
  needless copying.
- Cloud storage uploads in the background. A run waits until the provider has
  everything before it counts a file as synced.
- For the lowest load, sync during the night and use the speed limit under
  **Rules**.
