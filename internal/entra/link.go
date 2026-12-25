package entra

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/oauth2"

	"github.com/rhisijmuiden/portwell/internal/store"
)

// File access with a Microsoft 365 sign-in. WebDAV and FTP clients can't
// show the Microsoft sign-in page, so Portwell keeps the refresh token of
// the user's web sign-in and redeems it now and then: that fails as soon as
// Entra ID no longer accepts the user (disabled, sessions revoked,
// Conditional Access asks for a new sign-in).

const (
	defaultCheckMinutes = 60
	// linkGrace keeps file access working while Microsoft can't be reached.
	linkGrace = 24 * time.Hour
	// checkTimeout limits one call to Entra ID.
	checkTimeout = 10 * time.Second
	// retryAfter is the pause after a call that got no answer.
	retryAfter = time.Minute
)

// ErrSignInAgain is returned by Check when the user must sign in with
// Microsoft on the website before file access works again.
var ErrSignInAgain = errors.New("microsoft 365 sign-in needed")

// LinkStatus tells a user how their Microsoft 365 file access stands.
type LinkStatus struct {
	Available bool       `json:"available"`
	Status    string     `json:"status"` // none | ok | reauth
	CheckedAt *time.Time `json:"checkedAt"`
	Strict    bool       `json:"strict"`
}

// fileAccessOn reports whether the settings allow file access.
func (s Settings) fileAccessOn() bool { return s.Enabled && s.FileAccess }

// FileAccess reports whether Microsoft 365 file access is on, and whether
// ordinary app passwords and SSH keys of Entra accounts need it too.
func (s *Service) FileAccess(ctx context.Context) (on, strict bool, err error) {
	set, err := s.Load(ctx)
	if err != nil {
		return false, false, err
	}
	return set.fileAccessOn(), set.fileAccessOn() && set.FileAccessStrict, nil
}

// LinkStatus returns the stored state without asking Entra ID.
func (s *Service) LinkStatus(ctx context.Context, u *store.User) (LinkStatus, error) {
	st := LinkStatus{Status: "none"}
	on, strict, err := s.FileAccess(ctx)
	if err != nil {
		return st, err
	}
	if !on || u.Source != "entra" {
		return st, nil
	}
	st.Available, st.Strict = true, strict
	l, err := s.st.GetEntraLink(ctx, u.ID)
	if errors.Is(err, store.ErrNotFound) {
		return st, nil
	} else if err != nil {
		return st, err
	}
	st.Status, st.CheckedAt = l.Status, &l.CheckedAt
	if l.Status == store.EntraLinkOK && time.Since(l.CheckedAt) > linkGrace {
		// Microsoft has not confirmed the sign-in for too long.
		if err := s.Check(ctx, u); errors.Is(err, ErrSignInAgain) {
			st.Status = store.EntraLinkReauth
		}
	}
	return st, nil
}

// Check reports whether Entra ID still accepts the user's sign-in. It
// returns an error wrapping ErrSignInAgain when it does not.
func (s *Service) Check(ctx context.Context, u *store.User) error {
	set, err := s.Load(ctx)
	if err != nil {
		return err
	}
	if !set.fileAccessOn() {
		return fmt.Errorf("%w: Microsoft 365 file access is turned off", ErrSignInAgain)
	}
	if u.Source != "entra" {
		return fmt.Errorf("%w: not a Microsoft 365 account", ErrSignInAgain)
	}
	if _, done, err := s.linkState(ctx, set, u.ID); done {
		return err
	}
	// One call per user at a time. It must not stop halfway when this
	// client hangs up: the new token would be lost.
	_, err, _ = s.checks.Do(u.ID, func() (any, error) {
		// Another call may have finished in the meantime.
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), checkTimeout)
		defer cancel()
		l, done, err := s.linkState(cctx, set, u.ID)
		if done {
			return nil, err
		}
		return nil, s.redeem(cctx, set, u, l)
	})
	return err
}

// linkState loads the link; done is true when it already gives an answer.
func (s *Service) linkState(ctx context.Context, set Settings, userID string) (l *store.EntraLink, done bool, err error) {
	l, err = s.st.GetEntraLink(ctx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, true, fmt.Errorf("%w: not signed in with Microsoft since file access was turned on", ErrSignInAgain)
	}
	if err != nil {
		return nil, true, err
	}
	if l.Status != store.EntraLinkOK {
		return l, true, fmt.Errorf("%w: %s", ErrSignInAgain, l.Reason)
	}
	return l, time.Since(l.CheckedAt) < time.Duration(set.FileAccessCheckMinutes)*time.Minute, nil
}

// redeem asks Entra ID with the stored refresh token.
func (s *Service) redeem(ctx context.Context, set Settings, u *store.User, l *store.EntraLink) error {
	s.mu.Lock()
	failed, recent := s.checkFailed[u.ID]
	s.mu.Unlock()
	if recent && time.Since(failed) < retryAfter {
		return grace(l)
	}
	tok, err := s.refresh(ctx, set, l.RefreshToken)
	if err == nil {
		if oid := tokenOID(tok); oid != "" && !strings.EqualFold(oid, u.EntraOID) {
			return s.refuse(ctx, set, u, l, "the sign-in belongs to another Microsoft account")
		}
		sealed := l.RefreshToken
		if tok.RefreshToken != "" {
			sealed = s.box.Seal(tok.RefreshToken)
		}
		ok, err := s.st.RenewEntraLink(ctx, u.ID, l.RefreshToken, sealed)
		if err != nil {
			return err
		}
		s.setCheckFailed(u.ID, false)
		if !ok { // the link changed meanwhile: that state decides
			_, _, err = s.linkState(ctx, set, u.ID)
			return err
		}
		return nil
	}
	var re *oauth2.RetrieveError
	if errors.As(err, &re) {
		switch re.ErrorCode {
		case "invalid_grant", "interaction_required", "login_required", "consent_required":
			reason, _, _ := strings.Cut(re.ErrorDescription, "\n")
			reason, _, _ = strings.Cut(strings.TrimSpace(reason), " Trace ID:")
			if r := []rune(reason); len(r) > 200 {
				reason = string(r[:200])
			}
			if reason == "" {
				reason = re.ErrorCode
			}
			return s.refuse(ctx, set, u, l, reason)
		}
		err = fmt.Errorf("%s: %s", re.ErrorCode, re.ErrorDescription)
	}
	s.setCheckFailed(u.ID, true)
	s.log.Warn("could not check a Microsoft 365 sign-in", "user", u.Username, "err", err)
	return grace(l)
}

// refuse records that Entra ID said no, unless the user signed in again
// while the old token was being checked.
func (s *Service) refuse(ctx context.Context, set Settings, u *store.User, l *store.EntraLink, reason string) error {
	ok, err := s.st.RefuseEntraLink(ctx, u.ID, l.RefreshToken, reason)
	if err != nil {
		return err
	}
	if !ok {
		if _, done, err := s.linkState(ctx, set, u.ID); done {
			return err
		}
	}
	s.log.Info("microsoft 365 no longer accepts a sign-in", "user", u.Username, "reason", reason)
	return fmt.Errorf("%w: %s", ErrSignInAgain, reason)
}

func grace(l *store.EntraLink) error {
	if time.Since(l.CheckedAt) < linkGrace {
		return nil
	}
	return fmt.Errorf("%w: Microsoft could not be reached for 24 hours", ErrSignInAgain)
}

func (s *Service) setCheckFailed(userID string, failed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if failed {
		s.checkFailed[userID] = time.Now()
	} else {
		delete(s.checkFailed, userID)
	}
}

// refresh redeems a sealed refresh token.
func (s *Service) refresh(ctx context.Context, set Settings, sealed string) (*oauth2.Token, error) {
	plain, err := s.box.Open(sealed)
	if err != nil {
		return nil, err
	}
	cfg := &oauth2.Config{ClientID: set.ClientID, ClientSecret: set.ClientSecret, Endpoint: oauth2.Endpoint{
		TokenURL: s.authority + "/" + set.TenantID + "/oauth2/v2.0/token", AuthStyle: oauth2.AuthStyleInParams,
	}}
	return cfg.TokenSource(ctx, &oauth2.Token{RefreshToken: plain}).Token()
}

// tokenOID reads the object id from the ID token in a refresh response. It
// comes straight from Microsoft over TLS, so its signature is not checked.
func tokenOID(tok *oauth2.Token) string {
	raw, _ := tok.Extra("id_token").(string)
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var c Claims
	if json.Unmarshal(b, &c) != nil {
		return ""
	}
	return c.OID
}

// saveLink keeps the refresh token of a web sign-in.
func (s *Service) saveLink(ctx context.Context, set Settings, u *store.User, tok *oauth2.Token) {
	if !set.FileAccess {
		return
	}
	if tok.RefreshToken == "" {
		s.log.Warn("Microsoft sent no refresh token (is offline_access allowed for the app?)", "user", u.Username)
		return
	}
	if err := s.st.SaveEntraLink(ctx, u.ID, s.box.Seal(tok.RefreshToken)); err != nil {
		s.log.Error("could not store the Microsoft 365 sign-in", "user", u.Username, "err", err)
		return
	}
	s.setCheckFailed(u.ID, false)
}

// dropLinks drops the stored sign-ins when a settings change means
// they no longer prove what they should.
func (s *Service) dropLinks(ctx context.Context, old, set Settings) error {
	switch {
	case !old.fileAccessOn():
		return nil
	case !set.fileAccessOn():
		return s.st.RefuseAllEntraLinks(ctx, "file access was turned off")
	case old.TenantID != set.TenantID || old.ClientID != set.ClientID ||
		(set.RequireMFA && !old.RequireMFA) || strings.Join(old.AllowedDomains, ",") != strings.Join(set.AllowedDomains, ","):
		return s.st.RefuseAllEntraLinks(ctx, "the sign-in settings changed")
	}
	return nil
}

// WatchConnections checks users with open file connections every minute.
// users lists the ids whose connections depend on a Microsoft sign-in, kick
// closes those connections.
func (s *Service) WatchConnections(ctx context.Context, users func() []string, kick func(userID string)) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.checkConnections(ctx, users(), kick)
	}
}

func (s *Service) checkConnections(ctx context.Context, users []string, kick func(string)) {
	for _, id := range users {
		if ctx.Err() != nil {
			return
		}
		u, err := s.st.GetUser(ctx, id)
		if err != nil {
			continue
		}
		if err := s.Check(ctx, u); errors.Is(err, ErrSignInAgain) {
			s.log.Info("closing file connections", "user", u.Username, "err", err)
			kick(id)
		}
	}
}
