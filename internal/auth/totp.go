package auth

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"image/png"
	"strings"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
)

// TOTP parameters (RFC 6238 defaults that every authenticator app supports).
const (
	totpPeriod = 30
	totpSkew   = 1 // accept one step before and after (clock drift)
)

// TOTPKey is a new enrolment.
type TOTPKey struct {
	Secret string `json:"secret"` // base32, for manual entry
	URI    string `json:"uri"`    // otpauth:// URI
	QR     string `json:"qr"`     // PNG data URL of the URI
}

// NewTOTP creates a secret for account (shown as issuer: account in the app).
func NewTOTP(issuer, account string) (*TOTPKey, error) {
	k, err := totp.Generate(totp.GenerateOpts{Issuer: issuer, AccountName: account, Period: totpPeriod, SecretSize: 20, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
	if err != nil {
		return nil, err
	}
	out := &TOTPKey{Secret: k.Secret(), URI: k.URL()}
	if img, err := k.Image(240, 240); err == nil {
		var buf bytes.Buffer
		if png.Encode(&buf, img) == nil {
			out.QR = "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
		}
	}
	return out, nil
}

// normalizeCode strips spaces and dashes people type.
func normalizeCode(c string) string {
	return strings.Map(func(r rune) rune {
		if r == ' ' || r == '-' {
			return -1
		}
		return r
	}, strings.TrimSpace(c))
}

// CheckTOTP verifies a 6-digit code against secret at time t. It returns
// the matched time step (for replay protection) and whether it matched.
func CheckTOTP(secret, code string, t time.Time) (int64, bool) {
	code = normalizeCode(code)
	if len(code) != 6 {
		return 0, false
	}
	step := t.Unix() / totpPeriod
	opts := totp.ValidateOpts{Period: totpPeriod, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1}
	for d := int64(-totpSkew); d <= totpSkew; d++ {
		s := step + d
		want, err := totp.GenerateCodeCustom(secret, time.Unix(s*totpPeriod, 0), opts)
		if err != nil {
			return 0, false
		}
		if len(want) == len(code) && equalHash(want, code) {
			return s, true
		}
	}
	return 0, false
}

// LooksLikeTOTP reports whether c is a 6-digit code (else: recovery code).
func LooksLikeTOTP(c string) bool {
	c = normalizeCode(c)
	if len(c) != 6 {
		return false
	}
	for _, r := range c {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

const recoveryAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// NewRecoveryCodes returns n one-time codes (xxxxx-xxxxx) and their hashes.
func NewRecoveryCodes(n int) (codes, hashes []string) {
	for range n {
		b := make([]byte, 10)
		if _, err := rand.Read(b); err != nil {
			panic(err)
		}
		var sb strings.Builder
		for i, v := range b {
			if i == 5 {
				sb.WriteByte('-')
			}
			sb.WriteByte(recoveryAlphabet[int(v)%len(recoveryAlphabet)])
		}
		codes = append(codes, sb.String())
		hashes = append(hashes, HashRecoveryCode(sb.String()))
	}
	return codes, hashes
}

// HashRecoveryCode hashes a recovery code (codes are random, so a plain
// SHA-256 is enough).
func HashRecoveryCode(c string) string {
	h := sha256.Sum256([]byte("portwell-recovery:" + strings.ToLower(normalizeCode(c))))
	return hex.EncodeToString(h[:])
}
