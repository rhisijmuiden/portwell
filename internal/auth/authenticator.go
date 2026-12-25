package auth

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/rhisijmuiden/portwell/internal/store"
)

// Protocols that accept app passwords.
const (
	ProtoFTP    = "ftp"
	ProtoSFTP   = "sftp" // also SCP
	ProtoWebDAV = "webdav"
)

// AllProtocols lists the protocols an app password can be limited to.
var AllProtocols = []string{ProtoFTP, ProtoSFTP, ProtoWebDAV}

// Authenticator checks protocol sign-ins.
type Authenticator struct {
	Store   *store.Store
	Limiter *Limiter
	Log     *slog.Logger
	// AllowAccountPassword lets local accounts use their web password on
	// FTP/SFTP/WebDAV (Entra ID users always need an app password or key).
	AllowAccountPassword func() bool
	// OnFailure is called after a failed attempt (activity log).
	OnFailure func(protocol, username, remoteIP, reason string)
	// CheckMicrosoft asks whether Entra ID still accepts the user's sign-in
	// (nil: linked passwords and sign-in codes never work).
	CheckMicrosoft func(ctx context.Context, u *store.User) error
	// MicrosoftStrict reports whether ordinary app passwords and SSH keys
	// of Entra ID accounts need that check too.
	MicrosoftStrict func(ctx context.Context) bool
	// Codes are the one-time codes for SFTP (nil: off).
	Codes *SignInCodes

	mu       sync.Mutex
	refusals map[string]time.Time // user id -> last logged refusal
}

// Result is a successful sign-in.
type Result struct {
	User   *store.User
	Method string // password | app-password | ssh-key
	Detail string // app password or key name
	// Microsoft is set when the session depends on the user's Microsoft
	// 365 sign-in, so it must end when that is withdrawn.
	Microsoft bool
}

// refusalLogEvery limits how often a refused Microsoft sign-in is logged
// per user: Windows Explorer keeps trying in the background.
const refusalLogEvery = 10 * time.Minute

// microsoft checks the user's Microsoft 365 sign-in. A refusal is not a
// wrong password, so the brute-force protection does not count it.
func (a *Authenticator) microsoft(ctx context.Context, protocol string, u *store.User, ip string) error {
	err := errors.New("microsoft 365 file access is not available")
	if a.CheckMicrosoft != nil {
		err = a.CheckMicrosoft(ctx, u)
	}
	if err == nil {
		return nil
	}
	now := time.Now()
	a.mu.Lock()
	logIt := now.Sub(a.refusals[u.ID]) >= refusalLogEvery
	if logIt {
		if a.refusals == nil {
			a.refusals = map[string]time.Time{}
		}
		a.refusals[u.ID] = now
	}
	a.mu.Unlock()
	if logIt && a.OnFailure != nil {
		a.OnFailure(protocol, u.Username, ip, err.Error())
	}
	return ErrReauth
}

func (a *Authenticator) strictFor(ctx context.Context, u *store.User) bool {
	return u.Source == "entra" && a.MicrosoftStrict != nil && a.MicrosoftStrict(ctx)
}

func (a *Authenticator) fail(protocol, user, ip, reason string) {
	a.Limiter.Fail(protocol, ip, user)
	if a.OnFailure != nil {
		a.OnFailure(protocol, user, ip, reason)
	}
	time.Sleep(300 * time.Millisecond)
}

// Password verifies a user name with an app password (or, for local
// accounts, their own password).
func (a *Authenticator) Password(ctx context.Context, protocol, username, secret, ip string) (*Result, error) {
	username = strings.TrimSpace(username)
	if a.Limiter.Blocked(protocol, ip, username) {
		return nil, ErrLocked
	}
	u, err := a.Store.GetUserByUsername(ctx, username)
	if err != nil || u.Disabled || secret == "" {
		VerifyPassword(dummyHash, secret)
		reason := "unknown user"
		if err == nil && u.Disabled {
			reason = "account disabled"
		}
		a.fail(protocol, username, ip, reason)
		return nil, ErrInvalid
	}
	if aps, err := a.Store.ListAppPasswords(ctx, u.ID); err == nil {
		h := HashAppPassword(secret)
		for _, ap := range aps {
			if ap.ExpiresAt != nil && time.Now().After(*ap.ExpiresAt) {
				continue
			}
			if !slices.Contains(ap.Protocols, protocol) {
				continue
			}
			if equalHash(h, ap.Hash) {
				ms := ap.Linked || a.strictFor(ctx, u)
				if ms {
					if err := a.microsoft(ctx, protocol, u, ip); err != nil {
						return nil, err
					}
				}
				a.Limiter.Success(ip, username)
				_ = a.Store.TouchAppPassword(ctx, ap.ID)
				_ = a.Store.TouchLogin(ctx, u.ID)
				return &Result{User: u, Method: "app-password", Detail: ap.Name, Microsoft: ms}, nil
			}
		}
	}
	if protocol == ProtoSFTP && a.Codes.redeem(u.ID, secret) {
		if err := a.microsoft(ctx, protocol, u, ip); err != nil {
			return nil, err
		}
		a.Limiter.Success(ip, username)
		_ = a.Store.TouchLogin(ctx, u.ID)
		return &Result{User: u, Method: "microsoft-365", Microsoft: true}, nil
	}
	allowPw := a.AllowAccountPassword == nil || a.AllowAccountPassword()
	// With two-factor sign-in the account password alone must not open the
	// file protocols: those users need an app password or an SSH key.
	if allowPw && a.Store.MFAEnabled(ctx, u.ID) {
		allowPw = false
	}
	if u.Source == "local" && u.HasPassword() && allowPw && VerifyPassword(u.PasswordHash, secret) {
		a.Limiter.Success(ip, username)
		_ = a.Store.TouchLogin(ctx, u.ID)
		return &Result{User: u, Method: "password"}, nil
	}
	if u.Source != "local" || !u.HasPassword() || !allowPw {
		VerifyPassword(dummyHash, secret) // take as long as for other accounts
	}
	a.fail(protocol, username, ip, "wrong password")
	return nil, ErrInvalid
}

// LocalPassword checks a local account's own password (web sign-in).
func (a *Authenticator) LocalPassword(ctx context.Context, username, password, ip string) (*store.User, error) {
	if a.Limiter.Blocked("web", ip, username) {
		return nil, ErrLocked
	}
	u, err := a.Store.GetUserByUsername(ctx, username)
	if err != nil || u.Disabled || u.Source != "local" || !u.HasPassword() {
		VerifyPassword(dummyHash, password)
		a.fail("web", username, ip, "unknown user or no local password")
		return nil, ErrInvalid
	}
	if !VerifyPassword(u.PasswordHash, password) {
		a.fail("web", username, ip, "wrong password")
		return nil, ErrInvalid
	}
	a.Limiter.Success(ip, username)
	return u, nil
}

// PublicKey looks up an SSH key for SFTP/SCP. SSH clients offer keys before
// they prove they own them, so when Result.Microsoft is set the caller must
// call ConfirmMicrosoft after that proof.
func (a *Authenticator) PublicKey(ctx context.Context, username string, key ssh.PublicKey, ip string) (*Result, error) {
	if a.Limiter.Blocked(ProtoSFTP, ip, username) {
		return nil, ErrLocked
	}
	u, err := a.Store.GetUserByUsername(ctx, username)
	if err != nil || u.Disabled {
		// Key probes are normal for SSH clients; do not count them as failures.
		return nil, ErrInvalid
	}
	k, err := a.Store.FindSSHKey(ctx, u.ID, ssh.FingerprintSHA256(key))
	if err != nil {
		return nil, ErrInvalid
	}
	_ = a.Store.TouchSSHKey(ctx, k.ID)
	_ = a.Store.TouchLogin(ctx, u.ID)
	return &Result{User: u, Method: "ssh-key", Detail: k.Name, Microsoft: a.strictFor(ctx, u)}, nil
}

// ConfirmMicrosoft checks the Microsoft 365 sign-in of a user whose key has
// been verified.
func (a *Authenticator) ConfirmMicrosoft(ctx context.Context, protocol, userID, ip string) error {
	u, err := a.Store.GetUser(ctx, userID)
	if err != nil || u.Disabled {
		return ErrInvalid
	}
	return a.microsoft(ctx, protocol, u, ip)
}

// ParseAuthorizedKey validates an OpenSSH public key line.
func ParseAuthorizedKey(line string) (key ssh.PublicKey, comment string, err error) {
	key, comment, _, _, err = ssh.ParseAuthorizedKey([]byte(strings.TrimSpace(line)))
	if err != nil {
		return nil, "", errors.New("not a valid OpenSSH public key (expected e.g. ssh-ed25519 AAAA... name)")
	}
	switch key.Type() {
	case ssh.KeyAlgoED25519, ssh.KeyAlgoRSA, ssh.KeyAlgoECDSA256, ssh.KeyAlgoECDSA384, ssh.KeyAlgoECDSA521,
		ssh.KeyAlgoSKED25519, ssh.KeyAlgoSKECDSA256:
	default:
		return nil, "", errors.New("unsupported key type " + key.Type())
	}
	if ck, ok := key.(ssh.CryptoPublicKey); ok && key.Type() == ssh.KeyAlgoRSA {
		if rk, ok := ck.CryptoPublicKey().(interface{ Size() int }); ok && rk.Size()*8 < 2048 {
			return nil, "", errors.New("RSA keys must be at least 2048 bits")
		}
	}
	return key, comment, nil
}

// IsAdmin reports whether a user has admin rights directly or via a group.
func IsAdmin(ctx context.Context, st *store.Store, u *store.User) bool {
	if u == nil || u.Disabled {
		return false
	}
	if u.IsAdmin {
		return true
	}
	gs, err := st.UserGroups(ctx, u.ID)
	if err != nil {
		return false
	}
	for _, g := range gs {
		if g.IsAdmin {
			return true
		}
	}
	return false
}
