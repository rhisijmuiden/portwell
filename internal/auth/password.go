// Package auth verifies credentials for the web UI and the file protocols:
// local passwords (argon2id), app passwords and SSH keys, with brute-force
// protection.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/crypto/argon2"
)

// argon2id parameters (OWASP recommendation: 19 MiB, t=2, p=1).
const (
	argonMemory  = 19 * 1024
	argonTime    = 2
	argonThreads = 1
	argonKeyLen  = 32
)

// MinPasswordLength is the minimum length of a local password.
const MinPasswordLength = 10

// ErrWeakPassword is returned by CheckPassword.
var ErrWeakPassword = fmt.Errorf("password must be at least %d characters and contain letters and digits", MinPasswordLength)

// CheckPassword enforces the password policy.
func CheckPassword(pw string) error {
	if len([]rune(pw)) < MinPasswordLength {
		return ErrWeakPassword
	}
	var letter, digit bool
	for _, r := range pw {
		letter = letter || unicode.IsLetter(r)
		digit = digit || unicode.IsDigit(r)
	}
	if !letter || !digit {
		return ErrWeakPassword
	}
	return nil
}

// HashPassword returns an argon2id hash in PHC string format.
func HashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	b64 := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// VerifyPassword checks pw against a hash made by HashPassword.
func VerifyPassword(hash, pw string) bool {
	parts := strings.Split(hash, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var m, t uint32
	var p uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	b64 := base64.RawStdEncoding
	salt, err1 := b64.DecodeString(parts[4])
	want, err2 := b64.DecodeString(parts[5])
	if err1 != nil || err2 != nil {
		return false
	}
	got := argon2.IDKey([]byte(pw), salt, t, m, p, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// dummyHash is verified for unknown users so timing does not reveal them.
var dummyHash, _ = HashPassword("portwell-dummy-password-1")

const appAlphabet = "abcdefghjkmnpqrstuvwxyz23456789"

// NewAppPassword returns a random app password like "abcd-efgh-jkmn-pqrs-tuvw"
// (about 120 bits) and its storage hash.
func NewAppPassword() (plain, hash string) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	var sb strings.Builder
	for i, c := range b {
		if i > 0 && i%4 == 0 {
			sb.WriteByte('-')
		}
		sb.WriteByte(appAlphabet[int(c)%len(appAlphabet)])
	}
	plain = sb.String()
	return plain, HashAppPassword(plain)
}

// HashAppPassword hashes a (high-entropy) app password. Dashes and case
// are ignored so users can type it either way.
func HashAppPassword(plain string) string {
	norm := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(plain), "-", ""))
	h := sha256.Sum256([]byte("portwell-app:" + norm))
	return hex.EncodeToString(h[:])
}

func equalHash(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// ErrInvalid is returned for any failed sign-in.
var ErrInvalid = errors.New("invalid user name or password")

// ErrReauth is returned when the credentials are right but Microsoft 365 no
// longer vouches for the user: they must sign in on the website again.
var ErrReauth = errors.New("sign in with Microsoft again on the Portwell website")

// ErrLocked is returned while an address is blocked after failures.
var ErrLocked = errors.New("too many failed attempts, try again later")
