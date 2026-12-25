package server

import (
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var (
	safeHost  = regexp.MustCompile(`^[A-Za-z0-9.\-]+$`)
	safePath  = regexp.MustCompile(`^[A-Za-z0-9/_.\-]*$`)
	safeUser  = regexp.MustCompile(`^[A-Za-z0-9@._\-+\\]+$`)
	safeLabel = regexp.MustCompile(`^[A-Za-z0-9 _.\-]{1,32}$`)
)

// handleDriveScript returns a Windows .cmd file that maps Portwell's
// WebDAV share as a drive letter in Explorer. It prepares the WebClient
// service once (with a UAC prompt) and then maps the drive as the
// signed-in Windows user, so the drive shows up in Explorer.
func (s *Server) handleDriveScript(w http.ResponseWriter, r *http.Request) {
	u := s.me(w, r)
	if u == nil {
		return
	}
	if s.protocols == nil {
		writeError(w, http.StatusConflict, "webdav_disabled", "WebDAV is not available.")
		return
	}
	set := s.protocols.Settings()
	if !set.WebDAV.Enabled {
		writeError(w, http.StatusConflict, "webdav_disabled", "WebDAV is turned off, so a drive cannot be mapped.")
		return
	}
	q := r.URL.Query()
	letter := strings.ToUpper(strings.TrimSuffix(q.Get("letter"), ":"))
	if len(letter) != 1 || letter[0] < 'D' || letter[0] > 'Z' {
		badRequest(w, "Choose a drive letter from D to Z.")
		return
	}
	label := q.Get("label")
	if label == "" {
		label = "Portwell"
	}
	dav, err := url.Parse(s.baseURL(r) + set.WebDAV.Prefix)
	if err != nil || !safeHost.MatchString(dav.Hostname()) || !safePath.MatchString(dav.Path) || !safeUser.MatchString(u.Username) || !safeLabel.MatchString(label) {
		badRequest(w, "The server address, user name or label contains characters a script cannot use.")
		return
	}
	script := driveScript(dav, letter, u.Username, label, s.microsoftStatus(r, u).Available)
	name := fmt.Sprintf("Portwell-%s-drive.cmd", letter)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Write([]byte(script))
}

func driveScript(dav *url.URL, letter, username, label string, microsoft bool) string {
	hint := []string{
		`echo  Sign in with your Portwell user name and an app password`,
		`echo  (create one under My account ^> App passwords).`,
	}
	if microsoft {
		hint = []string{
			`echo  Paste the Microsoft 365 linked password that the website shows`,
			`echo  under Map drive. It keeps working, you only enter it once.`,
		}
	}
	https := dav.Scheme == "https"
	host := dav.Hostname()
	ssl := ""
	if https {
		ssl = "@SSL"
	}
	port := ""
	if dav.Port() != "" {
		port = "@" + dav.Port()
	}
	// Explorer's key for the drive label: ##host@SSL@port#DavWWWRoot#dav
	mount := "##" + host + ssl + port + "#DavWWWRoot" + strings.ReplaceAll(dav.Path, "/", "#")
	basic := "rem HTTPS is used, Windows' default Basic authentication level is fine."
	if !https {
		basic = `reg add "HKLM\SYSTEM\CurrentControlSet\Services\WebClient\Parameters" /v BasicAuthLevel /t REG_DWORD /d 2 /f >nul`
	}
	lines := []string{
		`@echo off`,
		`rem Portwell - map your files as drive ` + letter + `: in Windows Explorer.`,
		`rem Generated for ` + username + ` on ` + dav.String(),
		`setlocal`,
		`if /i "%~1"=="--prepare" goto prepare`,
		``,
		`echo.`,
		`echo  Portwell drive ` + letter + `:  -  ` + dav.String(),
		`echo  ------------------------------------------------------------`,
		`echo.`,
		`rem Step 1: the Windows WebClient service (needs administrator rights once).`,
		`sc query WebClient | find "RUNNING" >nul`,
		`if errorlevel 1 (`,
		`  echo  Preparing the Windows WebClient service. Windows asks for permission...`,
		`  powershell -NoProfile -Command "Start-Process -FilePath '%~f0' -ArgumentList '--prepare' -Verb RunAs -Wait"`,
		`)`,
		`sc query WebClient | find "RUNNING" >nul`,
		`if errorlevel 1 (`,
		`  echo  The WebClient service is not running. Run this file again and allow the permission prompt.`,
		`  pause`,
		`  exit /b 1`,
		`)`,
		``,
		`rem Step 2: map the drive as you (not as administrator), so Explorer shows it.`,
		`if exist ` + letter + `:\ net use ` + letter + `: /delete /y >nul 2>&1`,
		hint[0],
		hint[1],
		`echo.`,
		`net use ` + letter + `: "` + dav.String() + `" /user:"` + username + `" * /persistent:yes`,
		`if errorlevel 1 (`,
		`  echo.`,
		`  echo  Mapping failed. Check the password and try again.`,
		`  pause`,
		`  exit /b 1`,
		`)`,
		`reg add "HKCU\Software\Microsoft\Windows\CurrentVersion\Explorer\MountPoints2\` + mount + `" /v _LabelFromReg /t REG_SZ /d "` + label + `" /f >nul 2>&1`,
		`echo.`,
		`echo  Done. Drive ` + letter + `: is ready and comes back after a restart.`,
		`echo  To remove it later: net use ` + letter + `: /delete`,
		`start "" explorer.exe ` + letter + `:\`,
		`timeout /t 5 >nul`,
		`exit /b 0`,
		``,
		`:prepare`,
		`rem Runs elevated: start WebClient automatically, allow files up to 4 GB.`,
		`sc config WebClient start= auto >nul`,
		`reg add "HKLM\SYSTEM\CurrentControlSet\Services\WebClient\Parameters" /v FileSizeLimitInBytes /t REG_DWORD /d 4294967295 /f >nul`,
		basic,
		`net stop WebClient >nul 2>&1`,
		`net start WebClient >nul`,
		`exit /b 0`,
	}
	return strings.Join(lines, "\r\n") + "\r\n"
}
