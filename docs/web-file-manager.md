# Web file manager

Every user, admin or not, gets **Files** in the left menu. It shows the
shares they may use, with the same permissions as FTP, SFTP, SCP and WebDAV.

## Working with files

- **Upload** with the button (files or a whole folder) or by dragging files
  and folders from Explorer or Finder onto the page. Folders keep their
  structure. Uploads run three at a time with progress; when a file already
  exists you choose *Replace* or *Keep both* (`report (2).pdf`).
- **Move** by dragging items onto a folder or onto a folder in the path at the
  top. Hold **Ctrl** (or Alt) while dropping to copy instead.
- **Select** with click, Ctrl+click, Shift+click or Ctrl+A. Keyboard: Enter
  opens, F2 renames, Delete deletes, Backspace goes up, Esc clears.
- **Download** a file directly, or several items / a folder as one zip.
- **Preview** images, video, audio, PDF and text or code files; use the arrow
  keys to go through a folder.
- **Search** finds files and folders by name below the current folder.

## Live presence

Avatars at the top of a folder show who else is there right now, whether
they use the web, FTP, SFTP, SCP or a mapped WebDAV drive; folders in the list
show who is somewhere inside them. In personal shares (paths with
`{username}`) people only ever see themselves, because the same share name is
a different folder for everyone.

The browser keeps one Server-Sent Events stream open
(`/api/v1/presence/stream`). Behind a reverse proxy, make sure response
buffering is off for that path; Portwell sends `X-Accel-Buffering: no`, which
Zoraxy and nginx respect.

## Sharing links

*Share link* on a file or folder creates a public link (`/s/<token>`) for
people without an account. Options: password, expiry date, download limit,
and for folders a **file drop** that lets recipients upload (never overwrite
or delete). Links work with the permissions of the person who made them: if
that user loses access or is disabled, the link stops working.

Users see their links under **My links**; admins see and revoke every link
under **Sharing links** and set the policy under **Settings** (allow links,
allow file drop, require a password, maximum and suggested lifetime).

## Map as a drive

*Map as drive* (in Files and under My account) helps users open Portwell in
Explorer, Finder or a Linux file manager over WebDAV:

- **Windows:** pick a drive letter and download a small `.cmd` script. It asks
  for administrator rights once to start the Windows WebClient service and
  raise its 50 MB file limit to 4 GB (and, on plain HTTP only, allow Basic
  authentication), then maps the drive as the normal user so it shows in
  Explorer and returns after a restart. The manual `net use` command is shown
  too.
- **macOS:** Finder, Go, Connect to Server, with the WebDAV address.
- **Linux:** `davs://` in GNOME Files or Dolphin, `davfs2`, or SFTP.

Users sign in with an app password (Microsoft 365 accounts always need one).
Use HTTPS through the reverse proxy where you can.

## API

| Method | Path | Purpose |
| --- | --- | --- |
| GET | `/api/v1/files?path=` | List a folder (with permissions and presence) |
| GET | `/api/v1/files/stat?path=` | One entry |
| GET | `/api/v1/files/search?path=&q=` | Search by name (max 200 results) |
| GET | `/api/v1/files/download?path=[&inline=1]` | Download or preview |
| GET | `/api/v1/files/zip?path=a&path=b` | Zip of files and folders |
| PUT | `/api/v1/files/upload?path=[&overwrite=1\|&rename=1]` | Upload one file (body) |
| POST | `/api/v1/files/mkdir`, `/move`, `/copy`, `/delete` | Change files |
| GET | `/api/v1/me/drive-script?letter=P` | Windows drive mapping script |
| GET/POST | `/api/v1/me/links`, PUT/DELETE `/api/v1/me/links/{id}` | Own sharing links |
| GET/DELETE | `/api/v1/links[/{id}]` | All links (admin) |
| GET/PUT | `/api/v1/settings/links` | Link policy (admin) |
| GET | `/api/v1/public/links/{token}[/list\|/download\|/zip]` | Public link access |
| POST | `/api/v1/public/links/{token}/unlock` | Password for a link |
| PUT | `/api/v1/public/links/{token}/upload?path=` | File drop upload |
