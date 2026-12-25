// Package entra adds Microsoft 365 / Entra ID sign-in (OpenID Connect with
// PKCE) for the web UI and optional synchronisation of Entra ID groups to
// Portwell groups through Microsoft Graph.
package entra

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
	"golang.org/x/sync/singleflight"

	"github.com/rhisijmuiden/portwell/internal/secret"
	"github.com/rhisijmuiden/portwell/internal/store"
)

// SettingsKey is the settings row for Entra ID.
const SettingsKey = "entra"

// Settings configures the Entra ID integration.
type Settings struct {
	Enabled      bool   `json:"enabled"`
	TenantID     string `json:"tenantId"`
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"` // sealed at rest
	// RequireMFA rejects sign-ins without multi-factor authentication
	// (the "amr" claim must contain "mfa"). Enforce MFA with Conditional
	// Access in Entra ID as well.
	RequireMFA bool `json:"requireMfa"`
	// AutoProvision creates a Portwell account on first sign-in.
	AutoProvision bool `json:"autoProvision"`
	// AllowedDomains limits sign-in to these e-mail domains (empty: any).
	AllowedDomains []string `json:"allowedDomains"`
	// GroupSync maps Entra ID groups to Portwell groups at sign-in and in
	// the background (needs the GroupMember.Read.All and User.Read.All
	// application permissions).
	GroupSync bool `json:"groupSync"`
	// SyncIntervalMinutes runs the background sync (0 = only at sign-in).
	SyncIntervalMinutes int `json:"syncIntervalMinutes"`
	// DefaultGroupID is added to new accounts.
	DefaultGroupID string `json:"defaultGroupId"`
	// FileAccess lets users sign in to WebDAV, FTP and SFTP on the strength
	// of their Microsoft sign-in: linked app passwords and one-time codes.
	// It asks for the offline_access permission at sign-in.
	FileAccess bool `json:"fileAccess"`
	// FileAccessStrict makes ordinary app passwords and SSH keys of Entra
	// accounts depend on the Microsoft sign-in as well.
	FileAccessStrict bool `json:"fileAccessStrict"`
	// FileAccessCheckMinutes is how often Entra ID is asked again.
	FileAccessCheckMinutes int `json:"fileAccessCheckMinutes"`
}

var guidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Validate checks the settings when enabled.
func (s Settings) Validate() error {
	if s.FileAccessCheckMinutes < 5 || s.FileAccessCheckMinutes > 1440 {
		return errors.New("the Microsoft 365 check interval must be between 5 and 1440 minutes")
	}
	if !s.Enabled {
		return nil
	}
	if !guidRe.MatchString(s.TenantID) {
		return errors.New("tenant ID must be the directory (tenant) GUID from the Entra admin center")
	}
	if !guidRe.MatchString(s.ClientID) {
		return errors.New("client ID must be the application (client) GUID")
	}
	if s.ClientSecret == "" {
		return errors.New("client secret is required")
	}
	if s.SyncIntervalMinutes < 0 {
		return errors.New("sync interval cannot be negative")
	}
	return nil
}

// Service handles sign-in and synchronisation.
type Service struct {
	st  *store.Store
	box *secret.Box
	log *slog.Logger
	// authority is the Microsoft sign-in host (replaced in tests).
	authority string
	// checks runs one Entra ID check per user at a time.
	checks singleflight.Group
	// OnUserDisabled is called when sync disables an account.
	OnUserDisabled func(userID string)

	mu       sync.Mutex
	provider *oidc.Provider
	provKey  string
	sync     SyncStatus
	syncing  bool
	// checkFailed remembers when a check got no answer.
	checkFailed map[string]time.Time
}

// New returns a service.
func New(st *store.Store, box *secret.Box, log *slog.Logger) *Service {
	return &Service{st: st, box: box, log: log, authority: "https://login.microsoftonline.com", checkFailed: map[string]time.Time{}}
}

// Load returns the settings with the client secret decrypted.
func (s *Service) Load(ctx context.Context) (Settings, error) {
	set := Settings{AutoProvision: true, SyncIntervalMinutes: 60, FileAccessCheckMinutes: defaultCheckMinutes}
	raw, err := s.st.GetSetting(ctx, SettingsKey)
	if errors.Is(err, store.ErrNotFound) {
		return set, nil
	} else if err != nil {
		return set, err
	}
	if err := json.Unmarshal([]byte(raw), &set); err != nil {
		return set, err
	}
	sec, err := s.box.Open(set.ClientSecret)
	if err != nil {
		return set, err
	}
	set.ClientSecret = sec
	if set.FileAccessCheckMinutes == 0 {
		set.FileAccessCheckMinutes = defaultCheckMinutes
	}
	return set, nil
}

// Save stores the settings (secret sealed).
func (s *Service) Save(ctx context.Context, set Settings) error {
	set.TenantID, set.ClientID = strings.TrimSpace(set.TenantID), strings.TrimSpace(set.ClientID)
	for i, d := range set.AllowedDomains {
		set.AllowedDomains[i] = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(d), "@"))
	}
	if set.FileAccessCheckMinutes == 0 {
		set.FileAccessCheckMinutes = defaultCheckMinutes
	}
	if err := set.Validate(); err != nil {
		return err
	}
	old, err := s.Load(ctx)
	if err != nil {
		return err
	}
	set.ClientSecret = s.box.Seal(set.ClientSecret)
	b, _ := json.Marshal(set)
	// Links first: if that fails, the settings stay as they were and saving
	// again tries both.
	if err := s.dropLinks(ctx, old, set); err != nil {
		return err
	}
	return s.st.SetSetting(ctx, SettingsKey, string(b))
}

func (s *Service) issuer(tenant string) string { return s.authority + "/" + tenant + "/v2.0" }

func (s *Service) oidcProvider(ctx context.Context, tenant string) (*oidc.Provider, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.provider != nil && s.provKey == tenant {
		return s.provider, nil
	}
	p, err := oidc.NewProvider(ctx, s.issuer(tenant))
	if err != nil {
		return nil, fmt.Errorf("entra id discovery: %w", err)
	}
	s.provider, s.provKey = p, tenant
	return p, nil
}

func (s *Service) oauthConfig(ctx context.Context, set Settings, redirect string) (*oauth2.Config, *oidc.Provider, error) {
	p, err := s.oidcProvider(ctx, set.TenantID)
	if err != nil {
		return nil, nil, err
	}
	scopes := []string{oidc.ScopeOpenID, "profile", "email", "User.Read"}
	if set.FileAccess {
		scopes = append(scopes, oidc.ScopeOfflineAccess)
	}
	return &oauth2.Config{
		ClientID:     set.ClientID,
		ClientSecret: set.ClientSecret,
		Endpoint:     p.Endpoint(),
		RedirectURL:  redirect,
		Scopes:       scopes,
	}, p, nil
}

// Flow is the state kept in a signed cookie during sign-in.
type Flow struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Redirect string `json:"r"`
	Expires  int64  `json:"e"`
}

// AuthURL starts a sign-in and returns the Microsoft login URL.
func (s *Service) AuthURL(ctx context.Context, redirect string, flow Flow) (string, error) {
	set, err := s.Load(ctx)
	if err != nil {
		return "", err
	}
	if !set.Enabled {
		return "", errors.New("Microsoft 365 sign-in is not configured")
	}
	cfg, _, err := s.oauthConfig(ctx, set, redirect)
	if err != nil {
		return "", err
	}
	return cfg.AuthCodeURL(flow.State, oidc.Nonce(flow.Nonce), oauth2.S256ChallengeOption(flow.Verifier),
		oauth2.SetAuthURLParam("prompt", "select_account")), nil
}

// Claims are the ID token claims Portwell uses.
type Claims struct {
	OID               string          `json:"oid"`
	TID               string          `json:"tid"`
	Name              string          `json:"name"`
	Email             string          `json:"email"`
	PreferredUsername string          `json:"preferred_username"`
	UPN               string          `json:"upn"`
	Nonce             string          `json:"nonce"`
	Groups            []string        `json:"groups"`
	ClaimNames        json.RawMessage `json:"_claim_names"`
	AMR               []string        `json:"amr"`
}

func (c Claims) username() string {
	for _, v := range []string{c.Email, c.PreferredUsername, c.UPN} {
		if strings.Contains(v, "@") {
			return strings.ToLower(v)
		}
	}
	return strings.ToLower(c.PreferredUsername)
}

// ErrMFARequired is returned when MFA is required but was not used.
var ErrMFARequired = errors.New("multi-factor authentication is required for Portwell")

// Callback completes a sign-in and returns the Portwell account.
func (s *Service) Callback(ctx context.Context, redirect, code string, flow Flow) (*store.User, error) {
	set, err := s.Load(ctx)
	if err != nil {
		return nil, err
	}
	if !set.Enabled {
		return nil, errors.New("Microsoft 365 sign-in is not configured")
	}
	cfg, p, err := s.oauthConfig(ctx, set, redirect)
	if err != nil {
		return nil, err
	}
	tok, err := cfg.Exchange(ctx, code, oauth2.VerifierOption(flow.Verifier))
	if err != nil {
		return nil, fmt.Errorf("token exchange failed: %w", err)
	}
	rawID, _ := tok.Extra("id_token").(string)
	if rawID == "" {
		return nil, errors.New("no id_token in response")
	}
	idt, err := p.Verifier(&oidc.Config{ClientID: set.ClientID}).Verify(ctx, rawID)
	if err != nil {
		return nil, fmt.Errorf("invalid id token: %w", err)
	}
	var c Claims
	if err := idt.Claims(&c); err != nil {
		return nil, err
	}
	if c.Nonce != flow.Nonce {
		return nil, errors.New("sign-in nonce mismatch")
	}
	if !strings.EqualFold(c.TID, set.TenantID) {
		return nil, errors.New("account belongs to another tenant")
	}
	if set.RequireMFA && !usedMFA(c.AMR, tok.AccessToken) {
		return nil, ErrMFARequired
	}
	username := c.username()
	if username == "" || c.OID == "" {
		return nil, errors.New("the token has no user name")
	}
	if !domainAllowed(set.AllowedDomains, username) {
		return nil, fmt.Errorf("accounts from %s may not sign in", username[strings.LastIndex(username, "@")+1:])
	}
	u, err := s.upsertUser(ctx, set, c.OID, username, c.Name, firstEmail(c.Email, username), true)
	if err != nil {
		return nil, err
	}
	if set.GroupSync {
		groups := c.Groups
		if len(c.ClaimNames) > 0 || groups == nil { // group overage: ask Graph
			if g, err := s.graph(set).memberOf(ctx, c.OID); err == nil {
				groups = g
			} else {
				s.log.Warn("entra group lookup failed", "user", username, "err", err)
			}
		}
		if groups != nil {
			if err := s.applyUserGroups(ctx, u.ID, groups); err != nil {
				s.log.Warn("entra group sync at sign-in failed", "user", username, "err", err)
			}
		}
	}
	s.saveLink(ctx, set, u, tok)
	return u, nil
}

func firstEmail(email, username string) string {
	if email != "" {
		return strings.ToLower(email)
	}
	return username
}

func domainAllowed(domains []string, username string) bool {
	if len(domains) == 0 {
		return true
	}
	at := strings.LastIndex(username, "@")
	return at >= 0 && slices.Contains(domains, username[at+1:])
}

// usedMFA checks the amr claim of the ID token, or of the access token
// (received directly from Microsoft over TLS) when the ID token has none.
func usedMFA(amr []string, accessToken string) bool {
	if slices.Contains(amr, "mfa") {
		return true
	}
	parts := strings.Split(accessToken, ".")
	if len(parts) != 3 {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	var at struct {
		AMR []string `json:"amr"`
	}
	return json.Unmarshal(payload, &at) == nil && slices.Contains(at.AMR, "mfa")
}

// ErrNotProvisioned is returned when auto-provisioning is off.
var ErrNotProvisioned = errors.New("there is no Portwell account for you yet; ask an administrator")

// upsertUser finds the account linked to an Entra object id, links a
// pre-created Entra account by user name, or creates one.
func (s *Service) upsertUser(ctx context.Context, set Settings, oid, username, name, email string, signIn bool) (*store.User, error) {
	u, err := s.st.GetUserByEntraOID(ctx, oid)
	if errors.Is(err, store.ErrNotFound) {
		u, err = s.st.GetUserByUsername(ctx, username)
		if err == nil {
			if u.Source != "entra" || (u.EntraOID != "" && u.EntraOID != oid) {
				return nil, fmt.Errorf("a local account %s already exists; an administrator can convert it to Microsoft 365", username)
			}
		}
	}
	switch {
	case err == nil:
		changed := u.EntraOID != oid || (name != "" && u.DisplayName != name) || (email != "" && u.Email != email)
		u.EntraOID = oid
		if name != "" {
			u.DisplayName = name
		}
		if email != "" {
			u.Email = email
		}
		if changed {
			if err := s.st.UpdateUser(ctx, u); err != nil {
				return nil, err
			}
		}
	case errors.Is(err, store.ErrNotFound):
		if !set.AutoProvision && signIn {
			return nil, ErrNotProvisioned
		}
		u = &store.User{Username: username, Email: email, DisplayName: name, Source: "entra", EntraOID: oid}
		if err := s.st.CreateUser(ctx, u); err != nil {
			return nil, err
		}
		if set.DefaultGroupID != "" {
			members, _ := s.st.GroupMembers(ctx, set.DefaultGroupID)
			ids := []string{u.ID}
			for _, m := range members {
				if m.Source == "manual" {
					ids = append(ids, m.UserID)
				}
			}
			_ = s.st.SetManualMembers(ctx, set.DefaultGroupID, ids)
		}
		s.log.Info("created account from Microsoft 365", "user", username)
	default:
		return nil, err
	}
	if u.Disabled && signIn {
		return nil, errors.New("your Portwell account is disabled")
	}
	return u, nil
}

// applyUserGroups sets the Entra-synced memberships of a user from the
// Entra group ids they belong to.
func (s *Service) applyUserGroups(ctx context.Context, userID string, entraGroups []string) error {
	mapped, err := s.st.MappedGroups(ctx)
	if err != nil {
		return err
	}
	var ids []string
	for _, g := range mapped {
		for _, eg := range entraGroups {
			if strings.EqualFold(g.EntraGroupID, eg) {
				ids = append(ids, g.ID)
			}
		}
	}
	return s.st.SetEntraUserGroups(ctx, userID, ids)
}

// RedirectPath is the callback path to register in the app registration.
const RedirectPath = "/api/v1/auth/entra/callback"
