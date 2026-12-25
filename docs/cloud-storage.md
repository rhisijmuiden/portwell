# Cloud storage and SFTP servers

Under *Storage → Add storage* you connect OneDrive, SharePoint, Amazon S3
(and compatible services), Azure Blob Storage, Google Drive, Dropbox, WebDAV
servers such as Nextcloud, and Linux servers over SFTP. Portwell signs in
with one account per connection. Who may see or change what is decided in
Portwell: publish a folder as a share and give users and groups rights, or
assign a personal folder. Users reach it through the web UI, FTP, SFTP, SCP
and WebDAV like any other share; they do not need an account at the provider.

## What you need

| Storage | Account for Portwell |
| --- | --- |
| OneDrive / SharePoint / Teams | An Entra ID app registration with the Microsoft Graph **application** permission `Files.ReadWrite.All` (OneDrive) or `Sites.ReadWrite.All` (SharePoint) and admin consent. The app of *Sign-in & SSO* can be reused. |
| Amazon S3 and compatible | An access key that may list the bucket and read, write and delete objects in it. The bucket must exist. |
| Azure Blob Storage | Storage account name, access key and an existing container. |
| Google Drive | A service account key (JSON). Google gives service accounts no storage of their own, so use a shared drive, or a Workspace user through domain-wide delegation. Google Docs, Sheets and Slides are not shown. |
| Dropbox | An app of your own in the Dropbox App Console; you approve it once and paste the code. |
| WebDAV | The WebDAV address and an app password. |
| Linux / NAS over SSH | User name with a password or private key. You confirm the server's host key once. Links that lead outside the start folder are refused. SCP-only servers without SFTP are not supported. |

`Files.ReadWrite.All` lets the app open every OneDrive in the organisation.
Portwell only opens the one you enter, but treat the client secret with that
in mind, or use a separate app registration for storage.

## How uploads work

A file is stored in `<dataDir>/cloud-cache` first and sent to the provider in
the background, about two seconds after it was closed. FTP clients would
otherwise time out while a large file goes to the cloud. This means:

- the data disk needs room for the files that are on their way; uploads are
  refused while less than 1 GB is free;
- *Storage* shows how many files still have to go, and warns when the
  provider keeps refusing them. Portwell keeps trying, also after a restart,
  and writes a `cloud_upload` entry to the activity log;
- when the account may not write, uploads are refused right away;
- a connection cannot be deleted or pointed elsewhere while files wait. An
  administrator can drop them through the API with `?force=1`.

Files wait unencrypted, readable only by the service account. They are
removed shortly after the upload.

Changes made outside Portwell show up within a minute. S3 shows the time of
the upload instead of the original modification time, and renaming a folder
on S3 or Azure copies every file in it.

The providers come from [rclone](https://rclone.org) (MIT license), built
into Portwell as a library.
