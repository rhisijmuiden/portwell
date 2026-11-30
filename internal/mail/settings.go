// Package mail sends Portwell's mails (invitations, sharing links, backup
// reports) through an administrator-configured SMTP server, rendered from
// built-in templates in the organisation's house style, in English or Dutch.
package mail

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
)

// Connection security.
const (
	SecurityStartTLS = "starttls" // port 587: plain connect, then mandatory STARTTLS
	SecurityTLS      = "tls"      // port 465: implicit TLS (SMTPS)
	SecurityNone     = "none"     // no encryption (only for a relay on a trusted network)
)

// Authentication methods.
const (
	AuthAuto     = "auto" // best mechanism the server offers (SCRAM, CRAM-MD5, PLAIN, LOGIN)
	AuthNone     = "none"
	AuthPlain    = "plain"
	AuthLogin    = "login"
	AuthCramMD5  = "cram-md5"
	AuthSCRAM    = "scram-sha-256"
	AuthXOAUTH2  = "xoauth2"
	defaultHello = ""
)

// OAuth2 flows for XOAUTH2.
const (
	FlowClientCredentials = "client_credentials" // Microsoft 365 app-only (SMTP.SendAsApp)
	FlowRefreshToken      = "refresh_token"      // Gmail / Google Workspace, or any provider
)

// OAuth2 is the token source for XOAUTH2.
type OAuth2 struct {
	Provider     string `json:"provider"` // microsoft | google | custom
	Flow         string `json:"flow"`
	TenantID     string `json:"tenantId,omitempty"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret,omitempty"` // sealed at rest
	RefreshToken string `json:"refreshToken,omitempty"` // sealed at rest
	TokenURL     string `json:"tokenUrl,omitempty"`
	Scope        string `json:"scope,omitempty"`
}

// DKIM signs outgoing mail so receivers can verify the sending domain.
type DKIM struct {
	Enabled    bool   `json:"enabled"`
	Domain     string `json:"domain"`
	Selector   string `json:"selector"`
	PrivateKey string `json:"privateKey,omitempty"` // PEM, sealed at rest
}

// Branding is the house style used in mail templates.
type Branding struct {
	OrgName      string `json:"orgName"`
	PrimaryColor string `json:"primaryColor"`
	AccentColor  string `json:"accentColor"`
	LogoURL      string `json:"logoUrl"` // empty = uploaded logo, or the Portwell mark
	FooterText   string `json:"footerText"`
	SupportEmail string `json:"supportEmail"`
}

// Settings is the SMTP configuration.
type Settings struct {
	Enabled        bool     `json:"enabled"`
	Host           string   `json:"host"`
	Port           int      `json:"port"`
	Security       string   `json:"security"`
	Auth           string   `json:"auth"`
	Username       string   `json:"username"`
	Password       string   `json:"password,omitempty"` // sealed at rest
	OAuth2         OAuth2   `json:"oauth2"`
	FromAddress    string   `json:"fromAddress"`
	FromName       string   `json:"fromName"`
	ReplyTo        string   `json:"replyTo"`
	HeloName       string   `json:"heloName"`
	SkipTLSVerify  bool     `json:"skipTlsVerify"`
	TimeoutSeconds int      `json:"timeoutSeconds"`
	Language       string   `json:"language"` // default mail language: en | nl
	DKIM           DKIM     `json:"dkim"`
	Branding       Branding `json:"branding"`
}

// Default is the configuration before an administrator changes it.
func Default() Settings {
	return Settings{
		Port: 587, Security: SecurityStartTLS, Auth: AuthAuto, TimeoutSeconds: 30, Language: "en",
		OAuth2: OAuth2{Provider: "microsoft", Flow: FlowClientCredentials},
		DKIM:   DKIM{Selector: "portwell"},
		Branding: Branding{
			OrgName: "Portwell", PrimaryColor: "#0F7F84", AccentColor: "#F7B23B",
			FooterText: "Sent by Portwell, the open-source file server.",
		},
	}
}

var hexColor = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// Normalize fills defaults for fields that are empty.
func (s *Settings) Normalize() {
	d := Default()
	s.Host = strings.TrimSpace(s.Host)
	s.FromAddress = strings.TrimSpace(s.FromAddress)
	if s.Security == "" {
		s.Security = d.Security
	}
	if s.Auth == "" {
		s.Auth = d.Auth
	}
	if s.Port == 0 {
		switch s.Security {
		case SecurityTLS:
			s.Port = 465
		case SecurityNone:
			s.Port = 25
		default:
			s.Port = 587
		}
	}
	if s.TimeoutSeconds <= 0 {
		s.TimeoutSeconds = d.TimeoutSeconds
	}
	if s.Language != "nl" {
		s.Language = "en"
	}
	if s.OAuth2.Flow == "" {
		s.OAuth2.Flow = FlowClientCredentials
	}
	if s.DKIM.Selector == "" {
		s.DKIM.Selector = d.DKIM.Selector
	}
	b := &s.Branding
	if strings.TrimSpace(b.OrgName) == "" {
		b.OrgName = d.Branding.OrgName
	}
	if !hexColor.MatchString(b.PrimaryColor) {
		b.PrimaryColor = d.Branding.PrimaryColor
	}
	if !hexColor.MatchString(b.AccentColor) {
		b.AccentColor = d.Branding.AccentColor
	}
}

// Validate checks a configuration before it is saved or used.
func (s *Settings) Validate() error {
	s.Normalize()
	switch s.Security {
	case SecurityStartTLS, SecurityTLS, SecurityNone:
	default:
		return fmt.Errorf("unknown security mode %q", s.Security)
	}
	switch s.Auth {
	case AuthAuto, AuthNone, AuthPlain, AuthLogin, AuthCramMD5, AuthSCRAM, AuthXOAUTH2:
	default:
		return fmt.Errorf("unknown authentication method %q", s.Auth)
	}
	if s.Port < 1 || s.Port > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	if s.Branding.LogoURL != "" && !strings.HasPrefix(s.Branding.LogoURL, "https://") {
		return errors.New("the logo URL must start with https://")
	}
	if s.Branding.SupportEmail != "" {
		if _, err := mail.ParseAddress(s.Branding.SupportEmail); err != nil {
			return errors.New("the support address is not a valid e-mail address")
		}
	}
	if s.ReplyTo != "" {
		if _, err := mail.ParseAddress(s.ReplyTo); err != nil {
			return errors.New("the reply-to address is not a valid e-mail address")
		}
	}
	if !s.Enabled {
		return nil
	}
	if s.Host == "" {
		return errors.New("enter the SMTP server")
	}
	if _, err := mail.ParseAddress(s.FromAddress); err != nil {
		return errors.New("the sender address is not a valid e-mail address")
	}
	if s.Auth != AuthNone && s.Username == "" {
		return errors.New("enter the user name for SMTP authentication")
	}
	if s.Auth == AuthXOAUTH2 {
		o := s.OAuth2
		if o.ClientID == "" {
			return errors.New("OAuth2 needs the application (client) ID")
		}
		switch o.Flow {
		case FlowClientCredentials:
			if o.ClientSecret == "" {
				return errors.New("OAuth2 client credentials need a client secret")
			}
			if o.Provider == "microsoft" && o.TenantID == "" {
				return errors.New("Microsoft 365 needs the directory (tenant) ID")
			}
		case FlowRefreshToken:
			if o.RefreshToken == "" {
				return errors.New("the OAuth2 refresh-token flow needs a refresh token")
			}
		default:
			return fmt.Errorf("unknown OAuth2 flow %q", o.Flow)
		}
		if o.Provider == "custom" && o.TokenURL == "" {
			return errors.New("enter the OAuth2 token URL")
		}
	}
	if s.DKIM.Enabled {
		if s.DKIM.Domain == "" || s.DKIM.PrivateKey == "" {
			return errors.New("DKIM needs a domain and a private key")
		}
		if _, err := parseKey(s.DKIM.PrivateKey); err != nil {
			return fmt.Errorf("DKIM private key: %w", err)
		}
	}
	return nil
}

// tokenEndpoint returns the OAuth2 token URL and scope for a provider.
func (o OAuth2) tokenEndpoint() (url, scope string) {
	url, scope = o.TokenURL, o.Scope
	switch o.Provider {
	case "microsoft":
		if url == "" {
			tenant := o.TenantID
			if tenant == "" {
				tenant = "organizations"
			}
			url = "https://login.microsoftonline.com/" + tenant + "/oauth2/v2.0/token"
		}
		if scope == "" {
			if o.Flow == FlowClientCredentials {
				scope = "https://outlook.office365.com/.default"
			} else {
				scope = "https://outlook.office.com/SMTP.Send offline_access"
			}
		}
	case "google":
		if url == "" {
			url = "https://oauth2.googleapis.com/token"
		}
		if scope == "" {
			scope = "https://mail.google.com/"
		}
	}
	return url, scope
}

// GenerateDKIMKey creates a 2048-bit RSA key (the most widely verified
// DKIM key type) and returns its PEM and the public key for DNS.
func GenerateDKIMKey() (privPEM, publicB64 string, err error) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", "", err
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return "", "", err
	}
	pub, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		return "", "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), base64.StdEncoding.EncodeToString(pub), nil
}

// DKIMRecord returns the DNS TXT record name and value for a key.
func DKIMRecord(d DKIM) (name, value string, err error) {
	k, err := parseKey(d.PrivateKey)
	if err != nil {
		return "", "", err
	}
	var pub []byte
	kt := "rsa"
	switch pk := k.Public().(type) {
	case ed25519.PublicKey:
		kt, pub = "ed25519", pk // RFC 8463: the raw 32-byte key
	default:
		if pub, err = x509.MarshalPKIXPublicKey(pk); err != nil {
			return "", "", err
		}
	}
	return d.Selector + "._domainkey." + d.Domain, "v=DKIM1; k=" + kt + "; p=" + base64.StdEncoding.EncodeToString(pub), nil
}
