# Install on Windows

Portwell runs as a Windows service on Windows Server 2019 or newer and on
Windows 10/11.

## Install

1. Download `portwell_<version>_windows_amd64_setup.exe` from
   [Releases](https://github.com/rhisijmuiden/portwell/releases/latest).
2. Run it as an administrator. The installer:
   - installs Portwell to `C:\Program Files\Portwell`,
   - creates `C:\ProgramData\Portwell\portwell.yaml` and the data folder
     `C:\ProgramData\Portwell\data` (readable only by Administrators and SYSTEM),
   - registers and starts the **Portwell File Server** service,
   - optionally opens the firewall for the web UI (8080) and file transfer
     (21, 990, 2222, 50000-50100),
   - shows your **admin token** on the last page.
3. Open `http://localhost:8080` and sign in with the token. Lost it? Run
   `"C:\Program Files\Portwell\portwell.exe" reset-token` in an elevated prompt.

## Service

```powershell
Get-Service Portwell*                    # status
Restart-Service "Portwell File Server"
& "C:\Program Files\Portwell\portwell.exe" service status
```

The service log is written to `C:\ProgramData\Portwell\data\logs\portwell.log`
(one previous file is kept as `portwell.log.1`). Sign-ins and file activity
are also in **Activity log** in the web UI.

## NTFS permissions

Portwell runs as SYSTEM and decides who may do what with shares and groups.
What it writes to a **local folder** on NTFS keeps the permissions of the
disk intact:

- New files and folders inherit the permissions of the folder they are in.
- A file or folder that is moved, or restored from the recycle bin, gets the
  inherited permissions of its new folder. Permissions set on the item itself
  stay, and items with inheritance turned off are left alone.
- A replaced file keeps its owner and the permissions set on it.

Files are owned by the service account unless Portwell knows the user's
Windows account. That matters for folders that give **CREATOR OWNER** rights
(the default on a data drive): only the owner may change or delete a file
there. Set **Users → edit → Windows account** (`DOMAIN\name`, `name@domain`
or a local user) and everything the user creates belongs to that account. For
Microsoft 365 users this is automatic when their e-mail address is also their
Active Directory sign-in name (UPN).

On an **SMB share**, files belong to the account of the storage connection.
They inherit the permissions of their folder, so give people access through
the folder and not through CREATOR OWNER. Moving, restoring and replacing
work as described above. When the account may not change permissions (it has
Modify instead of Full control, or Portwell runs on Linux), a moved item is
replaced by a copy that inherits from its new folder. That takes longer for
large files, and permissions set on the item itself are not kept.

Portwell does not check NTFS permissions when a user opens a file; give access
with shares and groups.

Files uploaded with an older version are not changed. To let everything in a
folder inherit from it again, run this in an elevated prompt. It also removes
permissions that were set on individual files and folders below it:

```powershell
icacls "D:\Data\Music\*" /reset /T /C
```

## Updates

Open **Info** in the web UI, click **Check for updates** and **Install**.
Portwell downloads the release, verifies its SHA-256 checksum, replaces its
own executable and lets the service manager restart it. You can switch
between the production and test channel in the same dialog. Running the
newer setup.exe over an existing install works too and keeps your data.

## Uninstall

Use *Apps & features*. The data folder `C:\ProgramData\Portwell` is kept;
delete it yourself to remove everything.

## Next steps

- Put [Zoraxy](reverse-proxy-zoraxy.md) in front for HTTPS.
- Set up [mail](mail.md) and [backups](backups.md).
- Connect [Microsoft 365](microsoft-365.md).
