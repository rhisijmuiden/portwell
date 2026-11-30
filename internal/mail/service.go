package mail

import (
	"context"
	"crypto"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	gomail "github.com/wneessen/go-mail"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"

	"github.com/rhisijmuiden/portwell/internal/secret"
	"github.com/rhisijmuiden/portwell/internal/store"
	"github.com/rhisijmuiden/portwell/internal/version"
)

const (
	settingsKey = "mail.settings"
	logoKey     = "mail.logo" // JSON {type, data(base64)}
)

// ErrDisabled is returned when mail is not configured.
var ErrDisabled = errors.New("mail is not configured: set up the SMTP server under System > Mail")

// Message is a mail to render and send.
type Message struct {
	To       []string
	Template string
	Lang     string // empty = the configured default language
	Data     any
}

// Service loads settings and sends mail.
type Service struct {
	store *store.Store
	box   *secret.Box
	log   *slog.Logger
	// BaseURL returns the external URL of the web UI ("" when unknown),
	// used for the logo in mails sent without a request (backup reports).
	BaseURL func() string

	mu       sync.Mutex
	tokenKey string
	tokens   oauth2.TokenSource
}

// New creates the mail service.
func New(st *store.Store, box *secret.Box, log *slog.Logger) *Service {
	return &Service{store: st, box: box, log: log, BaseURL: func() string { return "" }}
}

// Load returns the settings with secrets opened.
func (s *Service) Load(ctx context.Context) (Settings, error) {
	set := Default()
	raw, err := s.store.GetSetting(ctx, settingsKey)
	if errors.Is(err, store.ErrNotFound) {
		return set, nil
	}
	if err != nil {
		return set, err
	}
	if err := json.Unmarshal([]byte(raw), &set); err != nil {
		return Default(), fmt.Errorf("mail settings: %w", err)
	}
	for _, p := range []*string{&set.Password, &set.OAuth2.ClientSecret, &set.OAuth2.RefreshToken, &set.DKIM.PrivateKey} {
		if *p != "" {
			v, err := s.box.Open(*p)
			if err != nil {
				return set, fmt.Errorf("mail settings: %w", err)
			}
			*p = v
		}
	}
	set.Normalize()
	return set, nil
}

// Save validates and stores the settings, sealing the secrets.
func (s *Service) Save(ctx context.Context, set Settings) error {
	if err := set.Validate(); err != nil {
		return err
	}
	for _, p := range []*string{&set.Password, &set.OAuth2.ClientSecret, &set.OAuth2.RefreshToken, &set.DKIM.PrivateKey} {
		if *p != "" {
			*p = s.box.Seal(*p)
		}
	}
	b, _ := json.Marshal(set)
	s.mu.Lock()
	s.tokens, s.tokenKey = nil, ""
	s.mu.Unlock()
	return s.store.SetSetting(ctx, settingsKey, string(b))
}

// Enabled reports whether mail can be sent.
func (s *Service) Enabled(ctx context.Context) bool {
	set, err := s.Load(ctx)
	return err == nil && set.Enabled && set.Host != ""
}

// Logo is an uploaded logo image.
type Logo struct {
	Type string `json:"type"`
	Data []byte `json:"data"`
}

// GetLogo returns the uploaded logo, or the built-in Portwell mark.
func (s *Service) GetLogo(ctx context.Context) (Logo, bool) {
	if raw, err := s.store.GetSetting(ctx, logoKey); err == nil && raw != "" {
		var l Logo
		if json.Unmarshal([]byte(raw), &l) == nil && len(l.Data) > 0 {
			return l, true
		}
	}
	return Logo{Type: "image/png", Data: defaultLogo}, false
}

// SetLogo stores (or with nil data removes) the logo.
func (s *Service) SetLogo(ctx context.Context, l *Logo) error {
	if l == nil {
		return s.store.SetSetting(ctx, logoKey, "")
	}
	b, _ := json.Marshal(l)
	return s.store.SetSetting(ctx, logoKey, string(b))
}

// Send renders and sends a message with the saved settings.
func (s *Service) Send(ctx context.Context, m Message) error {
	set, err := s.Load(ctx)
	if err != nil {
		return err
	}
	if !set.Enabled || set.Host == "" {
		return ErrDisabled
	}
	return s.SendWith(ctx, set, s.BaseURL(), m)
}

// SendWith renders and sends a message with the given settings (used to
// test settings before they are saved). baseURL is used for the logo.
func (s *Service) SendWith(ctx context.Context, set Settings, baseURL string, m Message) error {
	set.Normalize()
	if m.Lang == "" {
		m.Lang = set.Language
	}
	r, err := Render(set.Branding, LogoSrc(set.Branding, baseURL), m.Template, m.Lang, m.Data)
	if err != nil {
		return err
	}
	err = s.deliver(ctx, set, m.To, r)
	entry := store.MailLogEntry{Recipients: strings.Join(m.To, ", "), Subject: r.Subject, Template: m.Template, OK: err == nil}
	if err != nil {
		entry.Error = err.Error()
		s.log.Warn("mail not sent", "to", entry.Recipients, "template", m.Template, "err", err)
	} else {
		s.log.Info("mail sent", "to", entry.Recipients, "template", m.Template)
	}
	_ = s.store.AddMailLog(context.WithoutCancel(ctx), entry)
	return err
}

// LogoSrc returns the image URL used in mails.
func LogoSrc(b Branding, baseURL string) string {
	if b.LogoURL != "" {
		return b.LogoURL
	}
	if baseURL == "" {
		return ""
	}
	return strings.TrimRight(baseURL, "/") + "/api/v1/public/brand/logo"
}

func (s *Service) deliver(ctx context.Context, set Settings, to []string, r Rendered) error {
	if len(to) == 0 {
		return errors.New("no recipients")
	}
	msg := gomail.NewMsg(gomail.WithNoDefaultUserAgent())
	if err := msg.FromFormat(set.FromName, set.FromAddress); err != nil {
		return fmt.Errorf("sender: %w", err)
	}
	if err := msg.To(to...); err != nil {
		return fmt.Errorf("recipient: %w", err)
	}
	if set.ReplyTo != "" {
		if err := msg.ReplyTo(set.ReplyTo); err != nil {
			return fmt.Errorf("reply-to: %w", err)
		}
	}
	msg.Subject(r.Subject)
	msg.SetUserAgent("Portwell " + version.Version)
	msg.SetMessageID()
	msg.SetDate()
	msg.SetGenHeader("Auto-Submitted", "auto-generated")
	msg.SetBodyString(gomail.TypeTextPlain, r.Text)
	msg.AddAlternativeString(gomail.TypeTextHTML, r.HTML)

	opts, err := s.clientOptions(ctx, set)
	if err != nil {
		return err
	}
	c, err := gomail.NewClient(set.Host, opts...)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(set.TimeoutSeconds)*time.Second)
	defer cancel()
	if err := c.DialAndSendWithContext(ctx, msg); err != nil {
		return friendlyError(err)
	}
	return nil
}

func (s *Service) clientOptions(ctx context.Context, set Settings) ([]gomail.Option, error) {
	tlsCfg := &tls.Config{ServerName: set.Host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: set.SkipTLSVerify} //nolint:gosec // admin opt-in for self-signed relays
	opts := []gomail.Option{
		gomail.WithPort(set.Port),
		gomail.WithTimeout(time.Duration(set.TimeoutSeconds) * time.Second),
		gomail.WithTLSConfig(tlsCfg),
	}
	if set.HeloName != "" {
		opts = append(opts, gomail.WithHELO(set.HeloName))
	}
	switch set.Security {
	case SecurityTLS:
		opts = append(opts, gomail.WithSSL())
	case SecurityStartTLS:
		opts = append(opts, gomail.WithTLSPolicy(gomail.TLSMandatory))
	default:
		opts = append(opts, gomail.WithTLSPolicy(gomail.NoTLS))
	}
	pw := set.Password
	switch set.Auth {
	case AuthNone:
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthNoAuth))
	case AuthPlain:
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthPlain))
	case AuthLogin:
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthLogin))
	case AuthCramMD5:
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthCramMD5))
	case AuthSCRAM:
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthSCRAMSHA256))
	case AuthXOAUTH2:
		tok, err := s.accessToken(ctx, set.OAuth2)
		if err != nil {
			return nil, fmt.Errorf("OAuth2 token: %w", err)
		}
		pw = tok
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthXOAUTH2))
	default:
		opts = append(opts, gomail.WithSMTPAuth(gomail.SMTPAuthAutoDiscover))
	}
	if set.Auth != AuthNone {
		opts = append(opts, gomail.WithUsername(set.Username), gomail.WithPassword(pw))
	}
	if set.DKIM.Enabled && set.DKIM.PrivateKey != "" {
		k, err := parseKey(set.DKIM.PrivateKey)
		if err != nil {
			return nil, fmt.Errorf("DKIM: %w", err)
		}
		signer := gomail.NewDKIMSigner(set.DKIM.Domain, set.DKIM.Selector, k)
		opts = append(opts, gomail.WithAlwaysDKIMSign(signer))
	}
	return opts, nil
}

func (s *Service) accessToken(ctx context.Context, o OAuth2) (string, error) {
	url, scope := o.tokenEndpoint()
	key := strings.Join([]string{o.Provider, o.Flow, o.TenantID, o.ClientID, o.ClientSecret, o.RefreshToken, url, scope}, "\x00")
	s.mu.Lock()
	ts := s.tokens
	if ts == nil || s.tokenKey != key {
		bg := context.Background() // token sources outlive the request
		scopes := strings.Fields(scope)
		switch o.Flow {
		case FlowClientCredentials:
			cc := &clientcredentials.Config{ClientID: o.ClientID, ClientSecret: o.ClientSecret, TokenURL: url, Scopes: scopes}
			ts = cc.TokenSource(bg)
		default:
			cfg := &oauth2.Config{ClientID: o.ClientID, ClientSecret: o.ClientSecret, Endpoint: oauth2.Endpoint{TokenURL: url}, Scopes: scopes}
			ts = oauth2.ReuseTokenSource(nil, cfg.TokenSource(bg, &oauth2.Token{RefreshToken: o.RefreshToken}))
		}
		s.tokens, s.tokenKey = ts, key
	}
	s.mu.Unlock()
	type result struct {
		t   *oauth2.Token
		err error
	}
	ch := make(chan result, 1)
	go func() { t, err := ts.Token(); ch <- result{t, err} }()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case r := <-ch:
		if r.err != nil {
			s.mu.Lock()
			s.tokens = nil
			s.mu.Unlock()
			return "", r.err
		}
		return r.t.AccessToken, nil
	}
}

func parseKey(pemText string) (crypto.Signer, error) {
	return gomail.PrivKeyFromPEM([]byte(pemText))
}

// friendlyError adds a hint to common SMTP failures.
func friendlyError(err error) error {
	msg := err.Error()
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "535") || strings.Contains(low, "authentication"):
		return fmt.Errorf("%s (check the user name and password, or the app password / OAuth2 consent)", msg)
	case strings.Contains(low, "starttls"):
		return fmt.Errorf("%s (the server does not offer STARTTLS on this port; try implicit TLS on port 465)", msg)
	case strings.Contains(low, "certificate"):
		return fmt.Errorf("%s (the server certificate is not trusted)", msg)
	case strings.Contains(low, "timeout") || strings.Contains(low, "deadline"):
		return fmt.Errorf("%s (the SMTP server did not answer: check host, port and firewall)", msg)
	}
	return err
}
