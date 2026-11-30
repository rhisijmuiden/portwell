package protocols

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/jlaffaye/ftp"
	"golang.org/x/crypto/ssh"

	"github.com/rhisijmuiden/portwell/internal/auth"
	"github.com/rhisijmuiden/portwell/internal/security"
	"github.com/rhisijmuiden/portwell/internal/store"
)

func TestIPRulesRefuseConnections(t *testing.T) {
	e := setupEnv(t)
	set := security.Defaults()
	set.Rules = []security.Rule{{CIDR: "127.0.0.0/8", Action: "deny", Protocols: []string{"ftp", "sftp"}}}
	e.deps.Guard.Apply(set)

	if c, err := ftp.Dial(e.addr("ftp"), ftp.DialWithTimeout(3*time.Second)); err == nil {
		c.Quit()
		t.Fatal("FTP connection from a denied address was accepted")
	}
	_, err := ssh.Dial("tcp", e.addr("sftp"), &ssh.ClientConfig{
		User: "jan@example.com", Auth: []ssh.AuthMethod{ssh.Password(e.appPw)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 3 * time.Second,
	})
	if err == nil {
		t.Fatal("SFTP connection from a denied address was accepted")
	}

	e.deps.Guard.Apply(security.Defaults())
	c, err := ftp.Dial(e.addr("ftp"), ftp.DialWithTimeout(3*time.Second))
	must(t, err)
	must(t, c.Login("jan@example.com", e.appPw))
	c.Quit()
}

func TestBandwidthLimitSlowsDownloads(t *testing.T) {
	e := setupEnv(t)
	ctx := context.Background()
	must(t, e.st.SetUserBandwidth(ctx, e.user.ID, store.Bandwidth{DownKBps: 64}))
	e.deps.Bandwidth.Invalidate("")

	c, err := ftp.Dial(e.addr("ftp"), ftp.DialWithTimeout(5*time.Second))
	must(t, err)
	defer c.Quit()
	must(t, c.Login("jan@example.com", e.appPw))
	data := bytes.Repeat([]byte("x"), 160*1024)
	must(t, c.Stor("/Team/big.bin", bytes.NewReader(data))) // uploads are not limited
	start := time.Now()
	r, err := c.Retr("/Team/big.bin")
	must(t, err)
	got, _ := io.ReadAll(r)
	r.Close()
	if len(got) != len(data) {
		t.Fatalf("read %d bytes", len(got))
	}
	// 160 KiB at 64 KiB/s with a 64 KiB burst: at least ~1.5 s.
	if d := time.Since(start); d < 1200*time.Millisecond {
		t.Fatalf("download was not throttled (%v)", d)
	}
}

func TestMFABlocksAccountPasswordOnProtocols(t *testing.T) {
	e := setupEnv(t)
	ctx := context.Background()
	u := &store.User{Username: "local", DisplayName: "Local", Source: "local"}
	must(t, e.st.CreateUser(ctx, u))
	hash, _ := auth.HashPassword("Sterk-wachtwoord-1")
	must(t, e.st.SetPasswordHash(ctx, u.ID, hash))
	if _, err := e.deps.Auth.Password(ctx, "ftp", "local", "Sterk-wachtwoord-1", "127.0.0.1"); err != nil {
		t.Fatalf("account password before 2FA: %v", err)
	}
	must(t, e.st.StartMFA(ctx, u.ID, "sealed"))
	must(t, e.st.EnableMFA(ctx, u.ID, 1, nil))
	if _, err := e.deps.Auth.Password(ctx, "ftp", "local", "Sterk-wachtwoord-1", "127.0.0.1"); err == nil {
		t.Fatal("account password accepted on FTP with 2FA on")
	}
}
