package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/rhisijmuiden/portwell/internal/backup"
	pmail "github.com/rhisijmuiden/portwell/internal/mail"
	"github.com/rhisijmuiden/portwell/internal/store"
)

// ---------------------------------------------------------------- mail settings

type mailView struct {
	pmail.Settings
	HasPassword     bool     `json:"hasPassword"`
	HasClientSecret bool     `json:"hasClientSecret"`
	HasRefreshToken bool     `json:"hasRefreshToken"`
	HasDKIMKey      bool     `json:"hasDkimKey"`
	DKIMRecordName  string   `json:"dkimRecordName,omitempty"`
	DKIMRecordValue string   `json:"dkimRecordValue,omitempty"`
	HasLogo         bool     `json:"hasLogo"`
	Templates       []string `json:"templates"`
}

func (s *Server) mailView(ctx context.Context, set pmail.Settings) mailView {
	v := mailView{Settings: set, Templates: pmail.Templates}
	if set.DKIM.PrivateKey != "" {
		v.HasDKIMKey = true
		v.DKIMRecordName, v.DKIMRecordValue, _ = pmail.DKIMRecord(set.DKIM)
	}
	mask := func(p *string, has *bool) {
		if *p != "" {
			*has, *p = true, secretMask
		}
	}
	mask(&v.Password, &v.HasPassword)
	mask(&v.OAuth2.ClientSecret, &v.HasClientSecret)
	mask(&v.OAuth2.RefreshToken, &v.HasRefreshToken)
	v.DKIM.PrivateKey = ""
	_, v.HasLogo = s.mail.GetLogo(ctx)
	return v
}

func (s *Server) handleGetMail(w http.ResponseWriter, r *http.Request) {
	set, err := s.mail.Load(r.Context())
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.mailView(r.Context(), set))
}

// mailInput decodes settings and keeps saved secrets that came back masked.
func (s *Server) mailInput(w http.ResponseWriter, r *http.Request, in *pmail.Settings) bool {
	old, err := s.mail.Load(r.Context())
	if err != nil {
		storeError(w, err)
		return false
	}
	keep := func(p *string, saved string) {
		if *p == secretMask {
			*p = saved
		}
	}
	keep(&in.Password, old.Password)
	keep(&in.OAuth2.ClientSecret, old.OAuth2.ClientSecret)
	keep(&in.OAuth2.RefreshToken, old.OAuth2.RefreshToken)
	if in.DKIM.PrivateKey == "" || in.DKIM.PrivateKey == secretMask {
		in.DKIM.PrivateKey = old.DKIM.PrivateKey
	}
	return true
}

func (s *Server) handlePutMail(w http.ResponseWriter, r *http.Request) {
	var in pmail.Settings
	if !decodeJSON(w, r, &in) || !s.mailInput(w, r, &in) {
		return
	}
	if err := s.mail.Save(r.Context(), in); err != nil {
		badRequest(w, err.Error())
		return
	}
	s.auditWeb(r, nil, "mail_settings_changed", true, "")
	s.handleGetMail(w, r)
}

func (s *Server) handleTestMail(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Settings pmail.Settings `json:"settings"`
		To       string         `json:"to"`
		Lang     string         `json:"lang"`
	}
	if !decodeJSON(w, r, &body) || !s.mailInput(w, r, &body.Settings) {
		return
	}
	if _, err := mail.ParseAddress(body.To); err != nil {
		badRequest(w, "Enter a valid e-mail address to send the test to.")
		return
	}
	set := body.Settings
	set.Enabled = true
	if err := set.Validate(); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	err := s.mail.SendWith(ctx, set, s.baseURL(r), pmail.Message{
		To: []string{body.To}, Template: pmail.TplTest, Lang: body.Lang,
		Data: pmail.TestData{Server: set.Host + ":" + strconv.Itoa(set.Port), SentAt: time.Now()},
	})
	s.auditWeb(r, nil, "mail_test", err == nil, body.To)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleGenerateDKIM(w http.ResponseWriter, r *http.Request) {
	set, err := s.mail.Load(r.Context())
	if err != nil {
		storeError(w, err)
		return
	}
	priv, _, err := pmail.GenerateDKIMKey()
	if err != nil {
		storeError(w, err)
		return
	}
	var body struct {
		Domain   string `json:"domain"`
		Selector string `json:"selector"`
	}
	_ = decodeOptionalJSON(r, &body)
	set.DKIM.PrivateKey = priv
	if body.Domain != "" {
		set.DKIM.Domain = strings.ToLower(strings.TrimSpace(body.Domain))
	}
	if body.Selector != "" {
		set.DKIM.Selector = strings.TrimSpace(body.Selector)
	}
	if set.DKIM.Domain == "" {
		if a, err := mail.ParseAddress(set.FromAddress); err == nil {
			set.DKIM.Domain = a.Address[strings.LastIndex(a.Address, "@")+1:]
		}
	}
	set.DKIM.Enabled = false // turned on by the admin once the DNS record exists
	if err := s.mail.Save(r.Context(), set); err != nil {
		badRequest(w, err.Error())
		return
	}
	s.auditWeb(r, nil, "dkim_key_generated", true, set.DKIM.Domain)
	writeJSON(w, http.StatusOK, s.mailView(r.Context(), set))
}

func (s *Server) handleMailPreview(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Branding pmail.Branding `json:"branding"`
		Template string         `json:"template"`
		Lang     string         `json:"lang"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	set := pmail.Default()
	set.Branding = body.Branding
	set.Normalize()
	out, err := pmail.Render(set.Branding, pmail.LogoSrc(set.Branding, s.baseURL(r)), body.Template, body.Lang, pmail.Sample(body.Template, body.Lang))
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMailLog(w http.ResponseWriter, r *http.Request) {
	l, err := s.store.ListMailLog(r.Context(), 200)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, l)
}

func (s *Server) handleMailStatus(w http.ResponseWriter, r *http.Request) {
	set, _ := s.mail.Load(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"enabled": set.Enabled && set.Host != "", "language": set.Language})
}

var logoTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

func (s *Server) handlePutLogo(w http.ResponseWriter, r *http.Request) {
	ct := strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0])
	if !logoTypes[ct] {
		badRequest(w, "Upload a PNG, JPEG, GIF or WebP image (SVG is not shown by most mail programs).")
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 512<<10))
	if err != nil {
		badRequest(w, "The logo can be at most 512 KB.")
		return
	}
	if http.DetectContentType(b) != ct {
		badRequest(w, "The file is not a valid "+ct+" image.")
		return
	}
	if err := s.mail.SetLogo(r.Context(), &pmail.Logo{Type: ct, Data: b}); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "mail_logo_changed", true, "")
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleDeleteLogo(w http.ResponseWriter, r *http.Request) {
	if err := s.mail.SetLogo(r.Context(), nil); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePublicLogo(w http.ResponseWriter, r *http.Request) {
	l, _ := s.mail.GetLogo(r.Context())
	w.Header().Set("Content-Type", l.Type)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Write(l.Data)
}

// ---------------------------------------------------------------- mail sending helpers

// mailAddresses parses a list of recipients.
func mailAddresses(in []string) ([]string, error) {
	out := []string{}
	for _, raw := range in {
		for _, part := range strings.FieldsFunc(raw, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' }) {
			a, err := mail.ParseAddress(part)
			if err != nil {
				return nil, errors.New(part + " is not a valid e-mail address")
			}
			out = append(out, a.Address)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("enter at least one e-mail address")
	}
	if len(out) > 50 {
		return nil, errors.New("send to at most 50 addresses at once")
	}
	return out, nil
}

func (s *Server) senderName(r *http.Request) string {
	p := s.principal(r)
	if p.User != nil {
		if p.User.DisplayName != "" {
			return p.User.DisplayName
		}
		return p.User.Username
	}
	return ""
}

// handleSendLink mails a sharing link.
func (s *Server) handleSendLink(w http.ResponseWriter, r *http.Request) {
	l := s.ownLink(w, r)
	if l == nil {
		return
	}
	var body struct {
		To      []string `json:"to"`
		Message string   `json:"message"`
		Lang    string   `json:"lang"`
	}
	if !decodeJSON(w, r, &body) {
		return
	}
	to, err := mailAddresses(body.To)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	v := s.viewLink(r, l)
	if v.URL == "" {
		badRequest(w, "This link was created before links could be copied again; create a new link to mail it.")
		return
	}
	sender := s.senderName(r)
	if sender == "" {
		sender = "Portwell"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	err = s.mail.Send(ctx, pmail.Message{To: to, Template: pmail.TplShareLink, Lang: body.Lang, Data: pmail.ShareData{
		Sender: sender, ItemName: v.Name, IsDir: l.IsDir, URL: v.URL, ExpiresAt: l.ExpiresAt,
		PasswordProtected: l.HasPassword(), AllowUpload: l.AllowUpload, Message: strings.TrimSpace(body.Message),
		Request: l.IsRequest(), Title: l.Title,
	}})
	s.auditWeb(r, nil, "link_mailed", err == nil, l.Path+" to "+strings.Join(to, ", "))
	if err != nil {
		writeError(w, http.StatusBadGateway, "mail_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sent": len(to)})
}

// sendInvite mails an invitation (or password link) to a user.
func (s *Server) sendInvite(r *http.Request, u *store.User, tpl, url string, exp time.Time, lang, message string) error {
	if u.Email == "" {
		return errors.New("this user has no e-mail address")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	return s.mail.Send(ctx, pmail.Message{To: []string{u.Email}, Template: tpl, Lang: lang, Data: pmail.InviteData{
		Name: u.DisplayName, Username: u.Username, URL: url, ExpiresAt: exp, InvitedBy: s.senderName(r), Message: strings.TrimSpace(message),
	}})
}

// ---------------------------------------------------------------- backups

type jobView struct {
	*store.BackupJob
	Config  backup.JobConfig `json:"config"`
	LastRun *store.BackupRun `json:"lastRun,omitempty"`
}

func maskJob(c *backup.JobConfig) {
	for _, p := range []*string{&c.Target.Password, &c.Target.PrivateKey, &c.Target.KeyPassphrase, &c.Passphrase} {
		if *p != "" {
			*p = secretMask
		}
	}
}

func keepJobSecrets(in *backup.JobConfig, old backup.JobConfig) {
	pairs := [][2]*string{
		{&in.Target.Password, &old.Target.Password}, {&in.Target.PrivateKey, &old.Target.PrivateKey},
		{&in.Target.KeyPassphrase, &old.Target.KeyPassphrase}, {&in.Passphrase, &old.Passphrase},
	}
	for _, p := range pairs {
		if *p[0] == secretMask {
			*p[0] = *p[1]
		}
	}
}

func (s *Server) viewJob(ctx context.Context, j *store.BackupJob) (jobView, error) {
	c, err := s.backup.DecodeJob(j)
	if err != nil {
		return jobView{}, err
	}
	maskJob(&c)
	v := jobView{BackupJob: j, Config: c}
	if runs, err := s.store.ListBackupRuns(ctx, j.ID, 5); err == nil {
		for _, r := range runs {
			if r.Kind != "restore" {
				v.LastRun = r
				break
			}
		}
	}
	return v, nil
}

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.store.ListBackupJobs(r.Context())
	if err != nil {
		storeError(w, err)
		return
	}
	out := []jobView{}
	for _, j := range jobs {
		v, err := s.viewJob(r.Context(), j)
		if err != nil {
			storeError(w, err)
			return
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": out, "progress": s.backup.Progress(), "targetTypes": backup.TargetTypes})
}

type jobInput struct {
	Name    string           `json:"name"`
	Enabled bool             `json:"enabled"`
	Config  backup.JobConfig `json:"config"`
}

func (s *Server) handleCreateJob(w http.ResponseWriter, r *http.Request) {
	var in jobInput
	if !decodeJSON(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		badRequest(w, "Enter a name for the backup job.")
		return
	}
	j := &store.BackupJob{Name: in.Name, Enabled: in.Enabled}
	if err := s.backup.EncodeJob(j, in.Config); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.store.CreateBackupJob(r.Context(), j); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "backup_job_created", true, j.Name)
	v, _ := s.viewJob(r.Context(), j)
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) handleGetJob(w http.ResponseWriter, r *http.Request) {
	j, err := s.store.GetBackupJob(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	v, err := s.viewJob(r.Context(), j)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleUpdateJob(w http.ResponseWriter, r *http.Request) {
	j, err := s.store.GetBackupJob(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	old, err := s.backup.DecodeJob(j)
	if err != nil {
		storeError(w, err)
		return
	}
	var in jobInput
	if !decodeJSON(w, r, &in) {
		return
	}
	keepJobSecrets(&in.Config, old)
	if n := strings.TrimSpace(in.Name); n != "" {
		j.Name = n
	}
	j.Enabled = in.Enabled
	if err := s.backup.EncodeJob(j, in.Config); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.store.UpdateBackupJob(r.Context(), j); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "backup_job_changed", true, j.Name)
	v, _ := s.viewJob(r.Context(), j)
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) handleDeleteJob(w http.ResponseWriter, r *http.Request) {
	j, err := s.store.GetBackupJob(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	if err := s.store.DeleteBackupJob(r.Context(), j.ID); err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "backup_job_deleted", true, j.Name)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleRunJob(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Kind string `json:"kind"`
	}
	_ = decodeOptionalJSON(r, &body)
	if body.Kind != "full" && body.Kind != "incremental" {
		body.Kind = "auto"
	}
	id, err := s.backup.Start(r.Context(), r.PathValue("id"), body.Kind)
	if errors.Is(err, backup.ErrBusy) {
		writeError(w, http.StatusConflict, "busy", err.Error())
		return
	}
	if err != nil {
		storeError(w, err)
		return
	}
	s.auditWeb(r, nil, "backup_started", true, body.Kind)
	writeJSON(w, http.StatusAccepted, map[string]string{"runId": id})
}

// targetFrom resolves the target of a request: a job (optionally with an
// edited target whose masked secrets come from the job) or an ad-hoc one.
func (s *Server) targetFrom(ctx context.Context, jobID string, t *backup.TargetConfig) (backup.TargetConfig, string, error) {
	if jobID == "" {
		if t == nil {
			return backup.TargetConfig{}, "", errors.New("choose a backup job or enter a backup target")
		}
		return *t, "", nil
	}
	j, err := s.store.GetBackupJob(ctx, jobID)
	if err != nil {
		return backup.TargetConfig{}, "", err
	}
	c, err := s.backup.DecodeJob(j)
	if err != nil {
		return backup.TargetConfig{}, "", err
	}
	if t == nil {
		return c.Target, c.Passphrase, nil
	}
	in := backup.JobConfig{Target: *t, Passphrase: secretMask}
	keepJobSecrets(&in, c)
	return in.Target, c.Passphrase, nil
}

type targetRequest struct {
	JobID      string               `json:"jobId"`
	Target     *backup.TargetConfig `json:"target"`
	Passphrase string               `json:"passphrase"`
	SetID      string               `json:"setId"`
}

func (s *Server) decodeTarget(w http.ResponseWriter, r *http.Request) (targetRequest, backup.TargetConfig, string, bool) {
	var in targetRequest
	if !decodeJSON(w, r, &in) {
		return in, backup.TargetConfig{}, "", false
	}
	tc, pass, err := s.targetFrom(r.Context(), in.JobID, in.Target)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			storeError(w, err)
		} else {
			badRequest(w, err.Error())
		}
		return in, tc, "", false
	}
	if in.Passphrase != "" && in.Passphrase != secretMask {
		pass = in.Passphrase
	}
	return in, tc, pass, true
}

func (s *Server) handleTestTarget(w http.ResponseWriter, r *http.Request) {
	_, tc, _, ok := s.decodeTarget(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	writeJSON(w, http.StatusOK, backup.TestTarget(ctx, tc))
}

func (s *Server) handleListSets(w http.ResponseWriter, r *http.Request) {
	_, tc, _, ok := s.decodeTarget(w, r)
	if !ok {
		return
	}
	if err := tc.Validate(); err != nil {
		badRequest(w, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	sets, err := s.backup.List(ctx, tc)
	if err != nil {
		writeError(w, http.StatusBadGateway, "target_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sets)
}

func (s *Server) handleSetSummary(w http.ResponseWriter, r *http.Request) {
	in, tc, pass, ok := s.decodeTarget(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	sum, err := s.backup.Summary(ctx, tc, pass, in.SetID)
	if err != nil {
		writeError(w, http.StatusBadGateway, "target_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleDeleteSet(w http.ResponseWriter, r *http.Request) {
	in, tc, _, ok := s.decodeTarget(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	removed, err := s.backup.DeleteSet(ctx, tc, in.SetID)
	if err != nil {
		writeError(w, http.StatusBadGateway, "target_failed", err.Error())
		return
	}
	s.auditWeb(r, nil, "backup_deleted", true, strings.Join(removed, ", "))
	writeJSON(w, http.StatusOK, map[string]any{"removed": removed})
}

func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	var in backup.RestoreRequest
	if !decodeJSON(w, r, &in) {
		return
	}
	if in.Passphrase == secretMask {
		in.Passphrase = ""
	}
	if in.JobID != "" && in.Target != nil {
		tc, _, err := s.targetFrom(r.Context(), in.JobID, in.Target)
		if err != nil {
			badRequest(w, err.Error())
			return
		}
		in.Target = &tc
		pass := in.Passphrase
		if pass == "" {
			_, pass, _ = s.targetFrom(r.Context(), in.JobID, nil)
		}
		in.JobID, in.Passphrase = "", pass
	}
	id, err := s.backup.StartRestore(r.Context(), in)
	if errors.Is(err, backup.ErrBusy) {
		writeError(w, http.StatusConflict, "busy", err.Error())
		return
	}
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	s.auditWeb(r, nil, "restore_started", true, in.SetID)
	writeJSON(w, http.StatusAccepted, map[string]string{"runId": id})
}

func (s *Server) handleListRuns(w http.ResponseWriter, r *http.Request) {
	runs, err := s.store.ListBackupRuns(r.Context(), r.URL.Query().Get("job"), 100)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs, "progress": s.backup.Progress()})
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.store.GetBackupRun(r.Context(), r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}
