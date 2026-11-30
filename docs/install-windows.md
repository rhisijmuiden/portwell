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
