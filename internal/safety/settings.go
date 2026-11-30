// Package safety protects the files on Portwell: a recycle bin for
// deleted files, earlier versions of replaced files, storage quotas with
// a warning mail, and virus scanning of uploads with ClamAV. It plugs into
// every user's file view, so FTP, FTPS, SFTP, SCP, WebDAV, the web file
// manager and sharing links all get the same protection.
package safety

import (
	"errors"
	"strings"
)

// Settings is the administrator's configuration.
type Settings struct {
	Trash     TrashSettings     `json:"trash"`
	Versions  VersionSettings   `json:"versions"`
	Quota     QuotaSettings     `json:"quota"`
	Antivirus AntivirusSettings `json:"antivirus"`
}

// TrashSettings configures the recycle bin.
type TrashSettings struct {
	Enabled bool `json:"enabled"`
	Days    int  `json:"days"` // deleted files are removed for good after this
}

// VersionSettings configures file versions.
type VersionSettings struct {
	Enabled bool `json:"enabled"`
	Keep    int  `json:"keep"` // versions per file
	Days    int  `json:"days"` // versions older than this are removed
}

// QuotaSettings configures quota checks and warnings.
type QuotaSettings struct {
	WarnPercent int  `json:"warnPercent"` // mail when usage reaches this
	ScanMinutes int  `json:"scanMinutes"` // recount usage at least this often
	NotifyUser  bool `json:"notifyUser"`  // mail the user about their own quota
}

// Antivirus actions.
const (
	ActionQuarantine = "quarantine"
	ActionDelete     = "delete"
	OnErrorAllow     = "allow"
	OnErrorBlock     = "block"
)

// AntivirusSettings configures scanning uploads with clamd.
type AntivirusSettings struct {
	Enabled      bool   `json:"enabled"`
	Address      string `json:"address"`   // tcp://host:3310 or unix:///run/clamav/clamd.ctl
	MaxSizeMB    int    `json:"maxSizeMb"` // larger files are not scanned
	Action       string `json:"action"`    // quarantine | delete
	OnError      string `json:"onError"`   // allow | block when clamd is unavailable
	NotifyAdmins bool   `json:"notifyAdmins"`
}

// Defaults returns the settings of a new installation: recycle bin and
// versions on, scanning off until an administrator points it at clamd.
func Defaults() Settings {
	return Settings{
		Trash:     TrashSettings{Enabled: true, Days: 30},
		Versions:  VersionSettings{Enabled: true, Keep: 10, Days: 30},
		Quota:     QuotaSettings{WarnPercent: 90, ScanMinutes: 60, NotifyUser: true},
		Antivirus: AntivirusSettings{Address: "tcp://127.0.0.1:3310", MaxSizeMB: 100, Action: ActionQuarantine, OnError: OnErrorAllow, NotifyAdmins: true},
	}
}

// Validate checks and normalises the settings.
func (s *Settings) Validate() error {
	if s.Trash.Days < 1 || s.Trash.Days > 3650 {
		return errors.New("Keep deleted files between 1 and 3650 days.")
	}
	if s.Versions.Keep < 1 || s.Versions.Keep > 1000 {
		return errors.New("Keep between 1 and 1000 versions per file.")
	}
	if s.Versions.Days < 1 || s.Versions.Days > 3650 {
		return errors.New("Keep versions between 1 and 3650 days.")
	}
	if s.Quota.WarnPercent < 50 || s.Quota.WarnPercent > 100 {
		return errors.New("The quota warning must be between 50 and 100 percent.")
	}
	if s.Quota.ScanMinutes < 5 || s.Quota.ScanMinutes > 1440 {
		return errors.New("Recount storage use every 5 to 1440 minutes.")
	}
	a := &s.Antivirus
	a.Address = strings.TrimSpace(a.Address)
	if a.Enabled && a.Address == "" {
		return errors.New("Enter the address of the ClamAV daemon (clamd).")
	}
	if a.MaxSizeMB < 1 || a.MaxSizeMB > 4096 {
		return errors.New("The largest file to scan must be between 1 and 4096 MB.")
	}
	if a.Action != ActionQuarantine && a.Action != ActionDelete {
		return errors.New("Choose quarantine or delete for infected files.")
	}
	if a.OnError != OnErrorAllow && a.OnError != OnErrorBlock {
		return errors.New("Choose allow or block for files that cannot be scanned.")
	}
	return nil
}

// skipName reports temporary files that never go to the recycle bin or
// get versions (Office lock files, partial downloads, OS clutter).
func skipName(name string) bool {
	n := strings.ToLower(name)
	switch n {
	case "thumbs.db", ".ds_store", "desktop.ini":
		return true
	}
	for _, p := range []string{"~$", ".~lock.", "._"} {
		if strings.HasPrefix(n, p) {
			return true
		}
	}
	for _, s := range []string{".tmp", ".filepart", ".part", ".crdownload", ".partial", "~"} {
		if strings.HasSuffix(n, s) {
			return true
		}
	}
	return false
}
