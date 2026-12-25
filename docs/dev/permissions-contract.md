# Contract: fine-grained permissions (v2)

Shared agreement between backend (internal/) and web UI (web/) for the
"finer permissions + editable per-user rights" change.

## Permission names

Eight rights, stored and sent as lower-case strings, in this order:

| name      | allows |
|-----------|--------|
| list      | see folder contents (directory listings) |
| download  | open files for reading, copy as source, zip, preview |
| upload    | create **new** files |
| append    | add to the end of an existing file / resume an upload (no truncate) |
| overwrite | replace the content of an existing non-empty file (truncate, or rename/copy onto it) |
| rename    | rename or move items within the same share (cross-share move also needs delete on the source) |
| delete    | delete files and folders (recycle bin applies) |
| mkdir     | create folders |

Presets (UI only, plain unions of the names above):
- `readOnly`  = list, download
- `uploadOnly` = list, upload, mkdir
- `readWrite` = list, download, upload, append, overwrite, rename, mkdir
- `full` = all eight

## Legacy names (still accepted on input, never emitted)

`ParsePerm` keeps accepting the old names so existing databases and API
clients keep working:
- `read`  -> list, download
- `write` -> upload, mkdir
- `delete` (old) is the same word as the new `delete`; when the old set
  contained **write and delete together**, it additionally means
  rename, overwrite, append (this is exactly the old behaviour).
  Rule: if the input contains `write` and `delete`, add rename, overwrite,
  append. If it contains only `delete` (without write), it means
  delete + rename (old: "rename away").
  Detection of "old style": the input contains `read` or `write`.

Output (`Perm.Strings()` / JSON) always uses the eight new names.

## API changes

Every `permissions` / `defaultPermissions` / `effective` array in existing
endpoints now carries the new names. No shape changes.

New endpoints (admin only):

- `GET  /api/v1/users/{id}/grants`
  -> `[{ "shareId": "...", "shareName": "...", "permissions": ["list", ...] }]`
  The share grants set directly for this user (subject_type = user).
- `PUT  /api/v1/users/{id}/grants`  body `[{ "shareId": "...", "permissions": [...] }]`
  Replaces all direct share grants of this user. Unknown share -> 400.
  Empty permissions array is allowed and means "explicitly no access on
  this share" (overrides groups). Returns the new list like GET.

Unchanged: `GET/PUT /users/{id}/folders` (permissions now new names;
validation: personal folder needs at least `list`), `/users/{id}/access`.

`GET /api/v1/files` and `/files/stat` keep returning `permissions` for the
current folder, with the new names; the web file manager decides which
buttons to show from them:
- Upload button/drop: `upload`
- New folder: `mkdir`
- Rename / move: `rename`
- Delete: `delete`
- Download / zip / preview: `download`
