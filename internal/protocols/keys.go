package protocols

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
)

// certSource serves the FTPS certificate and reloads it when the files
// change (e.g. renewed by a script or ACME client).
type certSource struct {
	certFile, keyFile string

	mu      sync.Mutex
	cert    *tls.Certificate
	modTime time.Time
}

func newCertSource(dataDir string, s TLSSettings, hosts []string) (*certSource, error) {
	c := &certSource{certFile: s.CertFile, keyFile: s.KeyFile}
	if c.certFile == "" {
		dir := filepath.Join(dataDir, "tls")
		c.certFile, c.keyFile = filepath.Join(dir, "selfsigned.crt"), filepath.Join(dir, "selfsigned.key")
		if _, err := os.Stat(c.certFile); errors.Is(err, os.ErrNotExist) {
			if err := writeSelfSigned(dir, c.certFile, c.keyFile, hosts); err != nil {
				return nil, err
			}
		}
	}
	if _, err := c.get(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *certSource) get() (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	fi, err := os.Stat(c.certFile)
	if err != nil {
		if c.cert != nil {
			return c.cert, nil
		}
		return nil, fmt.Errorf("tls certificate: %w", err)
	}
	if c.cert != nil && fi.ModTime().Equal(c.modTime) {
		return c.cert, nil
	}
	cert, err := tls.LoadX509KeyPair(c.certFile, c.keyFile)
	if err != nil {
		if c.cert != nil {
			return c.cert, nil
		}
		return nil, fmt.Errorf("tls certificate: %w", err)
	}
	c.cert, c.modTime = &cert, fi.ModTime()
	return c.cert, nil
}

func (c *certSource) tlsConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			return c.get()
		},
	}
}

// Info describes the certificate in use (for the admin UI).
func (c *certSource) Info() map[string]any {
	cert, err := c.get()
	if err != nil || cert.Leaf == nil {
		return map[string]any{"file": c.certFile}
	}
	return map[string]any{
		"file": c.certFile, "subject": cert.Leaf.Subject.CommonName, "dnsNames": cert.Leaf.DNSNames,
		"notAfter": cert.Leaf.NotAfter, "selfSigned": cert.Leaf.Issuer.String() == cert.Leaf.Subject.String(),
	}
}

func writeSelfSigned(dir, certFile, keyFile string, hosts []string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	host, _ := os.Hostname()
	tpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Portwell " + host, Organization: []string{"Portwell"}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().AddDate(10, 0, 0),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	for _, h := range append(hosts, host) {
		if h == "" {
			continue
		}
		if ip := net.ParseIP(h); ip != nil {
			tpl.IPAddresses = append(tpl.IPAddresses, ip)
		} else {
			tpl.DNSNames = append(tpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	kb, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return err
	}
	return os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
}

// hostKeys loads or creates the SSH host keys (Ed25519 and RSA 3072).
func hostKeys(dataDir string) ([]ssh.Signer, error) {
	dir := filepath.Join(dataDir, "ssh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	var out []ssh.Signer
	for _, kind := range []string{"ed25519", "rsa"} {
		file := filepath.Join(dir, "ssh_host_"+kind+"_key")
		pemBytes, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			var priv any
			if kind == "ed25519" {
				_, priv, err = ed25519.GenerateKey(rand.Reader)
			} else {
				priv, err = rsa.GenerateKey(rand.Reader, 3072)
			}
			if err != nil {
				return nil, err
			}
			blk, err := ssh.MarshalPrivateKey(priv, "portwell host key")
			if err != nil {
				return nil, err
			}
			pemBytes = pem.EncodeToMemory(blk)
			if err := os.WriteFile(file, pemBytes, 0o600); err != nil {
				return nil, err
			}
		} else if err != nil {
			return nil, err
		}
		signer, err := ssh.ParsePrivateKey(pemBytes)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		out = append(out, signer)
	}
	return out, nil
}
