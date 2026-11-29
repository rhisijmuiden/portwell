// Package secret encrypts values at rest (storage passwords, OAuth client
// secrets) with AES-256-GCM. The key lives in <dataDir>/secret.key and is
// created on first start; keep it with your backups.
package secret

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	prefix   = "enc:v1:"
	fileName = "secret.key"
)

// Box seals and opens secrets.
type Box struct {
	aead cipher.AEAD
	mac  []byte
}

// Load reads or creates the key file in dataDir.
func Load(dataDir string) (*Box, error) {
	path := filepath.Join(dataDir, fileName)
	key, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		if err := os.MkdirAll(dataDir, 0o750); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, key, 0o600); err != nil {
			return nil, fmt.Errorf("write %s: %w", path, err)
		}
	} else if err != nil {
		return nil, err
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("%s must hold 32 bytes", path)
	}
	return New(key)
}

// New builds a Box from a 32-byte key.
func New(key []byte) (*Box, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte("portwell-mac"))
	return &Box{aead: aead, mac: m.Sum(nil)}, nil
}

// IsSealed reports whether v is an encrypted value.
func IsSealed(v string) bool { return strings.HasPrefix(v, prefix) }

// Seal encrypts plaintext. Empty input stays empty.
func (b *Box) Seal(plain string) string {
	if plain == "" || IsSealed(plain) {
		return plain
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	ct := b.aead.Seal(nonce, nonce, []byte(plain), nil)
	return prefix + base64.RawStdEncoding.EncodeToString(ct)
}

// Open decrypts a sealed value; plain values are returned unchanged.
func (b *Box) Open(v string) (string, error) {
	if !IsSealed(v) {
		return v, nil
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(v, prefix))
	if err != nil || len(raw) < b.aead.NonceSize() {
		return "", errors.New("secret: malformed value")
	}
	n := b.aead.NonceSize()
	pt, err := b.aead.Open(nil, raw[:n], raw[n:], nil)
	if err != nil {
		return "", errors.New("secret: cannot decrypt (wrong secret.key?)")
	}
	return string(pt), nil
}

// Sign returns an HMAC-SHA256 of data (used for signed cookies).
func (b *Box) Sign(data []byte) []byte {
	m := hmac.New(sha256.New, b.mac)
	m.Write(data)
	return m.Sum(nil)
}

// Verify checks a signature made by Sign.
func (b *Box) Verify(data, sig []byte) bool { return hmac.Equal(b.Sign(data), sig) }
