package auth

import (
	"crypto/rand"
	"strings"
	"sync"
	"time"
)

// codeLifetime is how long a sign-in code works.
const codeLifetime = 5 * time.Minute

// SignInCodes holds the one-time codes that carry a browser sign-in over to
// an SFTP client. They live in memory only.
type SignInCodes struct {
	mu    sync.Mutex
	codes map[string]signInCode // user id -> code
}

type signInCode struct {
	hash    string
	expires time.Time
}

// NewSignInCodes returns an empty set.
func NewSignInCodes() *SignInCodes { return &SignInCodes{codes: map[string]signInCode{}} }

// Issue makes a code like "ABCD-EFGH" (about 40 bits) for a user. It
// replaces their previous code.
func (c *SignInCodes) Issue(userID string) (code string, expires time.Time) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = appAlphabet[int(b[i])%len(appAlphabet)]
	}
	s := strings.ToUpper(string(b))
	code = s[:4] + "-" + s[4:]
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, e := range c.codes {
		if now.After(e.expires) {
			delete(c.codes, id)
		}
	}
	e := signInCode{hash: HashAppPassword(code), expires: now.Add(codeLifetime)}
	c.codes[userID] = e
	return code, e.expires.UTC()
}

// redeem checks a code and uses it up.
func (c *SignInCodes) redeem(userID, code string) bool {
	if c == nil {
		return false
	}
	h := HashAppPassword(code)
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.codes[userID]
	if !ok || !equalHash(h, e.hash) {
		return false
	}
	delete(c.codes, userID)
	return time.Now().Before(e.expires)
}
