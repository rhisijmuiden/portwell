package mail

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"sort"
	"strings"
	"time"
)

//go:embed assets/logo.png
var defaultLogo []byte

//go:embed locales/en.json
var localeEN []byte

//go:embed locales/nl.json
var localeNL []byte

var locales = map[string]map[string]string{}

func init() {
	for lang, raw := range map[string][]byte{"en": localeEN, "nl": localeNL} {
		m := map[string]string{}
		if err := json.Unmarshal(raw, &m); err != nil {
			panic("mail locale " + lang + ": " + err.Error())
		}
		locales[lang] = m
	}
}

// Template names.
const (
	TplTest         = "test"
	TplInvite       = "invite"
	TplInviteEntra  = "invite_entra"
	TplPasswordLink = "password_reset"
	TplShareLink    = "share_link"
	TplBackupReport = "backup_report"
	TplQuotaWarning = "quota_warning"
	TplVirusFound   = "virus_found"
	TplUploads      = "uploads_received"
	TplAlert        = "alert"
	TplSyncReport   = "sync_report"
	TplSyncDigest   = "sync_digest"
	TplSyncHeld     = "sync_held"
)

// Templates lists every template, in the order the UI shows them.
var Templates = []string{TplInvite, TplInviteEntra, TplPasswordLink, TplShareLink, TplUploads, TplQuotaWarning, TplVirusFound, TplBackupReport, TplSyncReport, TplSyncDigest, TplSyncHeld, TplAlert, TplTest}

// Template data.
type (
	// TestData is for TplTest.
	TestData struct {
		Server string
		SentAt time.Time
	}
	// InviteData is for TplInvite, TplInviteEntra and TplPasswordLink.
	InviteData struct {
		Name      string
		Username  string
		URL       string
		ExpiresAt time.Time
		InvitedBy string
		Message   string
	}
	// ShareData is for TplShareLink.
	ShareData struct {
		Sender            string
		ItemName          string
		IsDir             bool
		URL               string
		ExpiresAt         *time.Time
		PasswordProtected bool
		AllowUpload       bool
		Message           string
		// Request is set for an upload request: the recipient is asked to
		// upload files and cannot see the folder.
		Request bool
		Title   string
	}
	// BackupData is for TplBackupReport.
	BackupData struct {
		JobName  string
		OK       bool
		Kind     string
		Started  time.Time
		Duration time.Duration
		Files    int64
		Bytes    int64
		Error    string
		URL      string
	}
	// SyncData is for TplSyncReport: a sync job that needs attention, or
	// works again. Event is failed, blocked, recovered, conflicts or done.
	SyncData struct {
		Event   string
		JobName string
		Started time.Time
		Tries   int
		Error   string
		Reason  string // why it is blocked: empty, deletes, replaces
		// What the run did, or for a blocked run what it wants to do.
		Copied, Updated, Deleted, Failed int64
		Conflicts                        int
		Bytes                            int64
		URL                              string
	}
	// SyncDigestData is for TplSyncDigest: a periodic overview of jobs.
	SyncDigestData struct {
		Name        string
		All         bool // every job on the server
		From, Until time.Time
		Jobs        []SyncDigestJob
		URL         string
	}
	// SyncHeldData is for TplSyncHeld: jobs that stopped because the account
	// of their owner is disabled, deleted or not_allowed.
	SyncHeldData struct {
		Owner string
		State string
		Jobs  []string
		URL   string
	}
	// QuotaData is for TplQuotaWarning. Share is empty for a user's
	// personal storage.
	QuotaData struct {
		Name    string
		Share   string
		Used    int64
		Limit   int64
		Percent int
		URL     string
	}
	// VirusData is for TplVirusFound.
	VirusData struct {
		FileName    string
		Path        string
		Signature   string
		Username    string
		Quarantined bool
		At          time.Time
		URL         string
	}
	// UploadsData is for TplUploads: files that arrived through an upload
	// request link.
	UploadsData struct {
		Name   string // owner of the link
		Title  string
		Folder string
		From   string // name the uploader gave
		Email  string
		Files  []string
		Bytes  int64
		URL    string
	}
)

// AlertEvent is one event listed in an alert mail.
type AlertEvent struct {
	At       time.Time
	User     string
	Action   string
	Path     string
	Target   string
	Protocol string
	Address  string
	OK       bool
	Detail   string
}

// AlertData is for TplAlert.
type AlertData struct {
	Rule          string
	Count         int
	From, Until   time.Time
	WindowMinutes int
	Events        []AlertEvent
	Truncated     bool
	URL           string
}

// SyncDigestJob is one job in a status mail.
type SyncDigestJob struct {
	Name, Owner              string
	Held                     bool
	Runs, Failed             int
	Status, Error            string // of the last run
	LastAt                   time.Time
	Copied, Updated, Deleted int64
	Bytes                    int64
	Files                    []string // some of the files that were copied
}

// Good reports whether a job needs no attention.
func (j SyncDigestJob) Good() bool { return !j.Held && (j.Status == "ok" || j.Status == "") }

// Rendered is a mail ready to send.
type Rendered struct {
	Subject string `json:"subject"`
	HTML    string `json:"html"`
	Text    string `json:"text"`
}

type detail struct{ Label, Value string }

// content is the language-neutral structure every template fills.
type content struct {
	Subject    string
	Preheader  string
	Heading    string
	Paragraphs []string
	Quote      string
	QuoteBy    string
	Button     string
	URL        string
	Details    []detail
	Note       string
	Tone       string // "" | "danger" | "success"
}

type translator struct {
	lang string
	m    map[string]string
}

func (t translator) T(key string, args ...string) string {
	s, ok := t.m[key]
	if !ok {
		s = locales["en"][key]
		if s == "" {
			s = key
		}
	}
	for i := 0; i+1 < len(args); i += 2 {
		s = strings.ReplaceAll(s, "{"+args[i]+"}", args[i+1])
	}
	return s
}

var monthsNL = []string{"januari", "februari", "maart", "april", "mei", "juni", "juli", "augustus", "september", "oktober", "november", "december"}

func (t translator) date(d time.Time) string {
	d = d.Local()
	if t.lang == "nl" {
		return fmt.Sprintf("%d %s %d, %s", d.Day(), monthsNL[d.Month()-1], d.Year(), d.Format("15:04"))
	}
	return d.Format("2 January 2006, 15:04")
}

func bytesHuman(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

func build(b Branding, name string, t translator, data any) (content, error) {
	org := b.OrgName
	var c content
	switch name {
	case TplTest:
		d, _ := data.(TestData)
		c = content{
			Subject: t.T("test.subject", "org", org), Heading: t.T("test.heading"),
			Paragraphs: []string{t.T("test.body", "org", org)},
			Details:    []detail{{t.T("test.server"), d.Server}, {t.T("test.sentAt"), t.date(d.SentAt)}},
			Tone:       "success",
		}
	case TplInvite, TplPasswordLink:
		d, _ := data.(InviteData)
		p := "invite"
		if name == TplPasswordLink {
			p = "reset"
		}
		who := d.Name
		if who == "" {
			who = d.Username
		}
		c = content{
			Subject: t.T(p+".subject", "org", org), Preheader: t.T(p+".preheader", "org", org),
			Heading:    t.T(p+".heading", "name", who),
			Paragraphs: []string{t.T(p+".body", "org", org, "by", d.InvitedBy)},
			Button:     t.T(p + ".button"), URL: d.URL,
			Details: []detail{{t.T("common.username"), d.Username}},
			Note:    t.T(p+".note", "date", t.date(d.ExpiresAt)),
		}
		if d.InvitedBy == "" {
			c.Paragraphs = []string{t.T(p+".bodyNoBy", "org", org)}
		}
		if d.Message != "" {
			c.Quote, c.QuoteBy = d.Message, d.InvitedBy
		}
	case TplInviteEntra:
		d, _ := data.(InviteData)
		who := d.Name
		if who == "" {
			who = d.Username
		}
		c = content{
			Subject: t.T("entra.subject", "org", org), Preheader: t.T("entra.preheader", "org", org),
			Heading:    t.T("invite.heading", "name", who),
			Paragraphs: []string{t.T("entra.body", "org", org)},
			Button:     t.T("entra.button"), URL: d.URL,
			Details: []detail{{t.T("entra.account"), d.Username}},
			Note:    t.T("entra.note"),
		}
		if d.Message != "" {
			c.Quote, c.QuoteBy = d.Message, d.InvitedBy
		}
	case TplShareLink:
		d, _ := data.(ShareData)
		kind := t.T("share.file")
		if d.IsDir {
			kind = t.T("share.folder")
		}
		c = content{
			Subject: t.T("share.subject", "sender", d.Sender, "item", d.ItemName), Preheader: t.T("share.preheader", "sender", d.Sender),
			Heading:    t.T("share.heading", "sender", d.Sender, "kind", kind),
			Paragraphs: []string{t.T("share.body", "sender", d.Sender, "org", org)},
			Button:     t.T("share.button"), URL: d.URL,
			Details: []detail{{t.T("share.item"), d.ItemName}},
		}
		if d.ExpiresAt != nil {
			c.Details = append(c.Details, detail{t.T("share.expires"), t.date(*d.ExpiresAt)})
		}
		if d.AllowUpload {
			c.Details = append(c.Details, detail{t.T("share.upload"), t.T("common.yes")})
		}
		if d.PasswordProtected {
			c.Note = t.T("share.password")
		}
		if d.Message != "" {
			c.Quote, c.QuoteBy = d.Message, d.Sender
		}
		if d.Request {
			title := d.Title
			if title == "" {
				title = d.ItemName
			}
			c.Subject = t.T("request.subject", "sender", d.Sender, "title", title)
			c.Preheader = t.T("request.preheader")
			c.Heading = t.T("request.heading", "sender", d.Sender)
			c.Paragraphs = []string{t.T("request.body", "sender", d.Sender, "org", org)}
			c.Button = t.T("request.button")
			c.Details = []detail{{t.T("request.for"), title}}
			if d.ExpiresAt != nil {
				c.Details = append(c.Details, detail{t.T("request.until"), t.date(*d.ExpiresAt)})
			}
		}
	case TplBackupReport:
		d, _ := data.(BackupData)
		st := "ok"
		c.Tone = "success"
		if !d.OK {
			st, c.Tone = "failed", "danger"
		}
		c.Subject = t.T("backup.subject."+st, "job", d.JobName, "org", org)
		c.Heading = t.T("backup.heading."+st, "job", d.JobName)
		c.Paragraphs = []string{t.T("backup.body."+st, "org", org)}
		c.Details = []detail{
			{t.T("backup.kind"), t.T("backup.kinds." + d.Kind)},
			{t.T("backup.started"), t.date(d.Started)},
			{t.T("backup.duration"), d.Duration.Round(time.Second).String()},
		}
		if d.OK {
			c.Details = append(c.Details, detail{t.T("backup.files"), fmt.Sprint(d.Files)}, detail{t.T("backup.size"), bytesHuman(d.Bytes)})
		} else {
			c.Details = append(c.Details, detail{t.T("backup.error"), d.Error})
		}
		if d.URL != "" {
			c.Button, c.URL = t.T("backup.button"), d.URL
		}
	case TplAlert:
		d, _ := data.(AlertData)
		n := fmt.Sprint(d.Count)
		c.Subject = t.T("alert.subject", "rule", d.Rule, "count", n, "org", org)
		c.Preheader = t.T("alert.preheader", "count", n)
		c.Heading = t.T("alert.heading", "rule", d.Rule)
		if d.Count == 1 {
			c.Paragraphs = []string{t.T("alert.bodyOne", "org", org, "date", t.date(d.From))}
		} else {
			c.Paragraphs = []string{t.T("alert.body", "count", n, "org", org, "from", t.date(d.From), "until", t.date(d.Until))}
		}
		failed := 0
		for _, e := range d.Events {
			if !e.OK {
				failed++
			}
			label := e.At.Local().Format("2006-01-02 15:04:05")
			if e.User != "" {
				label += " · " + e.User
			}
			action := t.T("alert.actions." + e.Action)
			if action == "alert.actions."+e.Action {
				action = e.Action
			}
			v := action
			if e.Path != "" {
				v += " " + e.Path
			}
			if e.Target != "" {
				v += " → " + e.Target
			}
			if !e.OK {
				v += " (" + t.T("alert.failed") + ")"
			}
			if e.Protocol != "" || e.Address != "" {
				v += " · " + strings.TrimSpace(strings.ToUpper(e.Protocol)+" "+e.Address)
			}
			c.Details = append(c.Details, detail{label, v})
		}
		if len(d.Events) > 0 && failed == len(d.Events) {
			c.Tone = "danger"
		}
		if d.Truncated {
			c.Note = t.T("alert.truncated", "count", fmt.Sprint(len(d.Events)))
		}
		if d.URL != "" {
			c.Button, c.URL = t.T("alert.button"), d.URL
		}
	case TplSyncReport:
		d, _ := data.(SyncData)
		c.Tone = "danger"
		if d.Event == "recovered" || d.Event == "done" {
			c.Tone = "success"
		}
		c.Subject = t.T("sync.subject."+d.Event, "job", d.JobName, "org", org)
		c.Heading = t.T("sync.heading."+d.Event, "job", d.JobName)
		c.Paragraphs = []string{t.T("sync.body."+d.Event, "tries", fmt.Sprint(d.Tries), "count", fmt.Sprint(d.Conflicts))}
		if d.Event == "blocked" {
			c.Paragraphs = append(c.Paragraphs, t.T("sync.reason."+d.Reason), t.T("sync.approve"))
		}
		c.Details = []detail{{t.T("sync.started"), t.date(d.Started)}}
		for _, n := range []struct {
			key string
			v   int64
		}{{"copied", d.Copied}, {"updated", d.Updated}, {"deleted", d.Deleted}, {"failed", d.Failed}} {
			if n.v > 0 {
				c.Details = append(c.Details, detail{t.T("sync." + n.key), fmt.Sprint(n.v)})
			}
		}
		if d.Bytes > 0 {
			c.Details = append(c.Details, detail{t.T("sync.size"), bytesHuman(d.Bytes)})
		}
		if d.Error != "" {
			c.Details = append(c.Details, detail{t.T("sync.error"), d.Error})
		}
		if d.URL != "" {
			c.Button, c.URL = t.T("sync.button"), d.URL
		}
	case TplSyncDigest:
		d, _ := data.(SyncDigestData)
		bad := 0
		for _, j := range d.Jobs {
			if !j.Good() {
				bad++
			}
			v := t.T("sync.digest.runs", "count", fmt.Sprint(j.Runs))
			switch {
			case j.Held:
				v = t.T("sync.digest.held")
			case j.Runs == 0:
				v = t.T("sync.digest.none")
			case !j.Good():
				v = t.T("sync.status."+j.Status) + " · " + v
			}
			if n := j.Copied + j.Updated; n > 0 {
				v += " · " + t.T("sync.digest.files", "count", fmt.Sprint(n), "size", bytesHuman(j.Bytes))
			}
			if j.Deleted > 0 {
				v += " · " + t.T("sync.digest.deleted", "count", fmt.Sprint(j.Deleted))
			}
			if j.Error != "" && !j.Good() {
				v += " · " + j.Error
			}
			if len(j.Files) > 0 {
				v += " (" + strings.Join(j.Files, ", ")
				if more := j.Copied + j.Updated - int64(len(j.Files)); more > 0 {
					v += ", +" + fmt.Sprint(more)
				}
				v += ")"
			}
			label := j.Name
			if j.Owner != "" {
				label += " · " + j.Owner
			}
			c.Details = append(c.Details, detail{label, v})
		}
		st := "ok"
		c.Tone = "success"
		if bad > 0 {
			st, c.Tone = "bad", "danger"
		}
		c.Subject = t.T("sync.digest.subject."+st, "count", fmt.Sprint(bad), "org", org)
		c.Heading = t.T("sync.digest.heading." + st)
		scope := "own"
		if d.All {
			scope = "all"
		}
		c.Paragraphs = []string{t.T("sync.digest.body."+scope, "name", d.Name, "org", org, "from", t.date(d.From), "until", t.date(d.Until))}
		c.Note = t.T("sync.digest.note")
		if d.URL != "" {
			c.Button, c.URL = t.T("sync.digest.button"), d.URL
		}
	case TplSyncHeld:
		d, _ := data.(SyncHeldData)
		c.Tone = "danger"
		c.Subject = t.T("sync.held.subject", "owner", d.Owner, "org", org)
		c.Heading = t.T("sync.held.heading", "owner", d.Owner)
		c.Paragraphs = []string{t.T("sync.held." + d.State), t.T("sync.held.body")}
		c.Quote = strings.Join(d.Jobs, "\n")
		if d.URL != "" {
			c.Button, c.URL = t.T("sync.digest.button"), d.URL
		}
	case TplQuotaWarning:
		d, _ := data.(QuotaData)
		c.Tone = "danger"
		used, limit, pct := bytesHuman(d.Used), bytesHuman(d.Limit), fmt.Sprint(d.Percent)
		if d.Share != "" {
			c.Subject = t.T("quota.share.subject", "share", d.Share, "pct", pct, "org", org)
			c.Heading = t.T("quota.share.heading", "share", d.Share)
			c.Paragraphs = []string{t.T("quota.share.body", "share", d.Share, "pct", pct)}
			c.Button = t.T("quota.share.button")
		} else {
			c.Subject = t.T("quota.subject", "pct", pct, "org", org)
			c.Heading = t.T("quota.heading", "name", d.Name)
			c.Paragraphs = []string{t.T("quota.body", "pct", pct, "org", org)}
			c.Button = t.T("quota.button")
			c.Note = t.T("quota.note")
		}
		c.Preheader = t.T("quota.preheader", "used", used, "limit", limit)
		c.URL = d.URL
		c.Details = []detail{{t.T("quota.used"), used + " (" + pct + "%)"}, {t.T("quota.limit"), limit}}
		if d.URL == "" {
			c.Button = ""
		}
	case TplVirusFound:
		d, _ := data.(VirusData)
		c.Tone = "danger"
		c.Subject = t.T("virus.subject", "file", d.FileName, "org", org)
		c.Heading = t.T("virus.heading")
		action := t.T("virus.deleted")
		if d.Quarantined {
			action = t.T("virus.quarantined")
		}
		c.Paragraphs = []string{t.T("virus.body", "org", org), action}
		c.Details = []detail{
			{t.T("virus.file"), d.Path}, {t.T("virus.signature"), d.Signature},
			{t.T("virus.user"), d.Username}, {t.T("virus.at"), t.date(d.At)},
		}
		if d.URL != "" {
			c.Button, c.URL = t.T("virus.button"), d.URL
		}
	case TplUploads:
		d, _ := data.(UploadsData)
		c.Tone = "success"
		who := d.From
		if who == "" {
			who = t.T("uploads.someone")
		}
		title := d.Title
		if title == "" {
			title = d.Folder
		}
		c.Subject = t.T("uploads.subject", "who", who, "count", fmt.Sprint(len(d.Files)), "title", title)
		c.Preheader = t.T("uploads.preheader", "folder", d.Folder)
		c.Heading = t.T("uploads.heading", "who", who)
		c.Paragraphs = []string{t.T("uploads.body", "who", who, "title", title, "org", org)}
		names := d.Files
		more := ""
		if len(names) > 10 {
			more = "\n" + t.T("uploads.more", "count", fmt.Sprint(len(names)-10))
			names = names[:10]
		}
		c.Quote = strings.Join(names, "\n") + more
		c.Details = []detail{{t.T("uploads.folder"), d.Folder}, {t.T("uploads.files"), fmt.Sprint(len(d.Files))}, {t.T("uploads.size"), bytesHuman(d.Bytes)}}
		if d.Email != "" {
			c.Details = append(c.Details, detail{t.T("uploads.email"), d.Email})
		}
		if d.URL != "" {
			c.Button, c.URL = t.T("uploads.button"), d.URL
		}
	default:
		return c, fmt.Errorf("unknown mail template %q", name)
	}
	return c, nil
}

// Render builds the subject, HTML and plain-text body of a template.
func Render(b Branding, logoSrc, name, lang string, data any) (Rendered, error) {
	if _, ok := locales[lang]; !ok {
		lang = "en"
	}
	t := translator{lang: lang, m: locales[lang]}
	c, err := build(b, name, t, data)
	if err != nil {
		return Rendered{}, err
	}
	view := map[string]any{
		"C": c, "B": b, "Lang": lang, "Logo": logoSrc,
		"Footer": b.FooterText, "Support": b.SupportEmail, "SupportLabel": t.T("common.support"),
		"Fallback": t.T("common.fallback"), "Year": time.Now().Year(),
		"Accent": b.AccentColor, "Primary": b.PrimaryColor, "Tone": toneColor(c.Tone, b.PrimaryColor),
	}
	var h bytes.Buffer
	if err := htmlTpl.Execute(&h, view); err != nil {
		return Rendered{}, err
	}
	return Rendered{Subject: c.Subject, HTML: h.String(), Text: plain(c, b, t)}, nil
}

func toneColor(tone, primary string) string {
	switch tone {
	case "danger":
		return "#E5484D"
	case "success":
		return "#17A35B"
	}
	return primary
}

func plain(c content, b Branding, t translator) string {
	var s strings.Builder
	s.WriteString(c.Heading + "\n\n")
	for _, p := range c.Paragraphs {
		s.WriteString(p + "\n\n")
	}
	if c.Quote != "" {
		for _, l := range strings.Split(c.Quote, "\n") {
			s.WriteString("> " + l + "\n")
		}
		if c.QuoteBy != "" {
			s.WriteString("> - " + c.QuoteBy + "\n")
		}
		s.WriteString("\n")
	}
	if c.URL != "" {
		s.WriteString(c.Button + ": " + c.URL + "\n\n")
	}
	for _, d := range c.Details {
		s.WriteString(d.Label + ": " + d.Value + "\n")
	}
	if len(c.Details) > 0 {
		s.WriteString("\n")
	}
	if c.Note != "" {
		s.WriteString(c.Note + "\n\n")
	}
	s.WriteString("-- \n" + b.OrgName + "\n")
	if b.FooterText != "" {
		s.WriteString(b.FooterText + "\n")
	}
	if b.SupportEmail != "" {
		s.WriteString(t.T("common.support") + ": " + b.SupportEmail + "\n")
	}
	return s.String()
}

// Sample returns example data for previews.
func Sample(name, lang string) any {
	now := time.Now()
	msg, share := "Welcome aboard! The project files are in the Marketing share.", "Here are the final files."
	if lang == "nl" {
		msg, share = "Welkom! De projectbestanden staan in de share Marketing.", "Hierbij de definitieve bestanden."
	}
	exp := now.Add(72 * time.Hour)
	switch name {
	case TplTest:
		return TestData{Server: "smtp.example.com:587", SentAt: now}
	case TplInvite, TplPasswordLink:
		return InviteData{Name: "Alex de Vries", Username: "alex", URL: "https://files.example.com/invite/…", ExpiresAt: exp, InvitedBy: "Sam Jansen", Message: msg}
	case TplInviteEntra:
		return InviteData{Name: "Alex de Vries", Username: "alex@example.com", URL: "https://files.example.com/", InvitedBy: "Sam Jansen"}
	case TplShareLink:
		return ShareData{Sender: "Sam Jansen", ItemName: "Campaign 2027", IsDir: true, URL: "https://files.example.com/s/…", ExpiresAt: &exp, PasswordProtected: true, Message: share}
	case TplAlert:
		return AlertData{Rule: "Contracts folder", Count: 3, From: now.Add(-4 * time.Minute), Until: now, WindowMinutes: 5, URL: "https://files.example.com/activity", Events: []AlertEvent{
			{At: now.Add(-4 * time.Minute), User: "alex", Action: "upload", Path: "/Contracts/Offer 2027.pdf", Protocol: "sftp", Address: "203.0.113.24", OK: true},
			{At: now.Add(-2 * time.Minute), User: "alex", Action: "rename", Path: "/Contracts/Draft.docx", Target: "/Contracts/Final.docx", Protocol: "web", Address: "203.0.113.24", OK: true},
			{At: now, User: "sam", Action: "delete", Path: "/Contracts/Old.pdf", Protocol: "ftps", Address: "198.51.100.7", OK: true},
		}}
	case TplQuotaWarning:
		return QuotaData{Name: "Alex de Vries", Used: 9_400 << 20, Limit: 10 << 30, Percent: 91, URL: "https://files.example.com/files"}
	case TplVirusFound:
		return VirusData{FileName: "invoice.pdf.exe", Path: "/Projects/Incoming/invoice.pdf.exe", Signature: "Win.Trojan.Agent-123", Username: "alex", Quarantined: true, At: now, URL: "https://files.example.com/protection"}
	case TplUploads:
		return UploadsData{Name: "Sam Jansen", Title: "Photos for the annual report", Folder: "/Marketing/Annual report", From: "Chris Bakker", Email: "chris@example.org", Files: []string{"IMG_2041.jpg", "IMG_2042.jpg", "notes.docx"}, Bytes: 14 << 20, URL: "https://files.example.com/files?path=…"}
	case TplSyncReport:
		return SyncData{Event: "failed", JobName: "Music library to NAS", Started: now.Add(-2 * time.Minute), Tries: 4, Copied: 18, Failed: 1, Bytes: 640 << 20, Error: "/New/Track 07.wav: connection reset by peer", URL: "https://files.example.com/sync"}
	case TplSyncDigest:
		return SyncDigestData{Name: "Alex de Vries", From: now.Add(-24 * time.Hour), Until: now, URL: "https://files.example.com/sync", Jobs: []SyncDigestJob{
			{Name: "Promo pool", Runs: 24, Status: "ok", LastAt: now, Copied: 12, Updated: 1, Bytes: 480 << 20, Files: []string{"Friday/Intro.wav", "Friday/Jingle.mp3"}},
			{Name: "Show archive", Runs: 1, Status: "ok", LastAt: now},
		}}
	case TplSyncHeld:
		return SyncHeldData{Owner: "alex", State: "disabled", Jobs: []string{"Promo pool", "Show archive"}, URL: "https://files.example.com/sync"}
	case TplBackupReport:
		return BackupData{JobName: "Nightly offsite", OK: false, Kind: "incremental", Started: now.Add(-3 * time.Minute), Duration: 3 * time.Minute, Error: "connect ftp.example.com:21: connection refused", URL: "https://files.example.com/backups"}
	}
	return nil
}

// LocaleKeys is used by tests to check that every language has every key.
func LocaleKeys(lang string) []string {
	out := make([]string, 0, len(locales[lang]))
	for k := range locales[lang] {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var htmlTpl = template.Must(template.New("mail").Parse(`<!doctype html>
<html lang="{{.Lang}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light only"><title>{{.C.Subject}}</title></head>
<body style="margin:0;padding:0;background:#F4F7F9;font-family:Inter,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;color:#212C35;-webkit-font-smoothing:antialiased">
{{if .C.Preheader}}<div style="display:none;max-height:0;overflow:hidden;opacity:0">{{.C.Preheader}}</div>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background:#F4F7F9;padding:32px 12px"><tr><td align="center">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:560px">
<tr><td style="padding:0 4px 18px 4px">
  <table role="presentation" cellpadding="0" cellspacing="0"><tr>
  {{if .Logo}}<td style="padding-right:10px;vertical-align:middle"><img src="{{.Logo}}" width="36" height="36" alt="" style="display:block;border:0;border-radius:8px"></td>{{end}}
  <td style="vertical-align:middle;font-size:17px;font-weight:700;letter-spacing:-0.01em;color:#121A21">{{.B.OrgName}}</td>
  </tr></table>
</td></tr>
<tr><td style="background:#FFFFFF;border-radius:14px;border:1px solid #EBF0F3;overflow:hidden">
  <div style="height:4px;background:{{.Tone}};background-image:linear-gradient(90deg,{{.Tone}},{{.Accent}})"></div>
  <div style="padding:32px 32px 28px 32px">
    <h1 style="margin:0 0 14px 0;font-size:22px;line-height:1.3;font-weight:700;letter-spacing:-0.015em;color:#121A21">{{.C.Heading}}</h1>
    {{range .C.Paragraphs}}<p style="margin:0 0 14px 0;font-size:15px;line-height:1.6;color:#36434D">{{.}}</p>{{end}}
    {{if .C.Quote}}<div style="margin:18px 0;padding:14px 16px;border-left:3px solid {{.Accent}};background:#FAFBFC;border-radius:0 10px 10px 0;font-size:14.5px;line-height:1.55;color:#36434D;white-space:pre-line">{{.C.Quote}}{{if .C.QuoteBy}}<div style="margin-top:6px;font-size:13px;color:#647481">- {{.C.QuoteBy}}</div>{{end}}</div>{{end}}
    {{if .C.URL}}<table role="presentation" cellpadding="0" cellspacing="0" style="margin:22px 0 8px 0"><tr><td style="border-radius:10px;background:{{.Primary}}">
      <a href="{{.C.URL}}" style="display:inline-block;padding:13px 24px;font-size:15px;font-weight:600;color:#FFFFFF;text-decoration:none;border-radius:10px">{{.C.Button}}</a>
    </td></tr></table>{{end}}
    {{if .C.Details}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:20px 0 4px 0;border-top:1px solid #EBF0F3">
      {{range .C.Details}}<tr><td style="padding:10px 0;border-bottom:1px solid #EBF0F3;font-size:13px;color:#647481;width:38%;vertical-align:top">{{.Label}}</td><td style="padding:10px 0;border-bottom:1px solid #EBF0F3;font-size:13.5px;color:#212C35;font-weight:500;word-break:break-word">{{.Value}}</td></tr>{{end}}
    </table>{{end}}
    {{if .C.Note}}<p style="margin:18px 0 0 0;font-size:13px;line-height:1.55;color:#647481">{{.C.Note}}</p>{{end}}
    {{if .C.URL}}<p style="margin:18px 0 0 0;font-size:12px;line-height:1.5;color:#8B9AA7">{{.Fallback}}<br><a href="{{.C.URL}}" style="color:{{.Primary}};word-break:break-all">{{.C.URL}}</a></p>{{end}}
  </div>
</td></tr>
<tr><td style="padding:20px 8px 0 8px;text-align:center;font-size:12px;line-height:1.6;color:#8B9AA7">
  {{if .Footer}}{{.Footer}}<br>{{end}}
  {{if .Support}}{{.SupportLabel}}: <a href="mailto:{{.Support}}" style="color:#647481">{{.Support}}</a><br>{{end}}
  &copy; {{.Year}} {{.B.OrgName}}
</td></tr>
</table>
</td></tr></table>
</body></html>`))
