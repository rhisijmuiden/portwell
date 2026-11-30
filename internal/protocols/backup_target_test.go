package protocols

import (
	"context"
	"io"
	"net"
	"strconv"
	"strings"
	"testing"

	"github.com/rhisijmuiden/portwell/internal/backup"
)

// Portwell's own FTP, FTPS and SFTP/SCP servers act as backup targets here.
func TestBackupTargets(t *testing.T) {
	e := setupEnv(t)
	hostPort := func(name string) (string, int) {
		h, p, _ := net.SplitHostPort(e.addr(name))
		n, _ := strconv.Atoi(p)
		return h, n
	}
	ctx := context.Background()
	fh, fp := hostPort("ftp")
	ih, ip := hostPort("ftps")
	sh, sp := hostPort("sftp")
	base := backup.TargetConfig{Username: e.user.Username, Password: e.appPw, Path: "/Team/backups"}
	cases := map[string]backup.TargetConfig{}
	c := base
	c.Type, c.Host, c.Port = backup.TypeFTP, fh, fp
	cases["ftp"] = c
	c.Type, c.TLS, c.SkipTLSVerify = backup.TypeFTPS, "explicit", true
	cases["ftps-explicit"] = c
	c.TLS, c.Host, c.Port = "implicit", ih, ip
	cases["ftps-implicit"] = c
	c = base
	c.Type, c.Host, c.Port = backup.TypeSFTP, sh, sp
	cases["sftp"] = c
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			res := backup.TestTarget(ctx, tc)
			if strings.HasPrefix(name, "sftp") {
				if res.HostKey == "" || !res.HostKeyNew {
					t.Fatalf("host key not reported: %+v", res)
				}
				tc.HostKey = res.HostKey
			}
			if !res.OK {
				t.Fatalf("test failed: %s", res.Error)
			}
			tg, err := backup.Dial(ctx, tc, false, nil)
			must(t, err)
			defer tg.Close()
			must(t, tg.MkdirAll(ctx, "set1"))
			must(t, tg.Put(ctx, "set1/x", strings.NewReader("hello"), 5))
			es, err := tg.List(ctx, "")
			must(t, err)
			if len(es) == 0 || es[0].Name != "set1" || !es[0].IsDir {
				t.Fatalf("list: %+v", es)
			}
			rc, err := tg.Get(ctx, "set1/x")
			must(t, err)
			b, _ := io.ReadAll(rc)
			rc.Close()
			if string(b) != "hello" {
				t.Fatalf("got %q", b)
			}
			must(t, tg.RemoveAll(ctx, "set1"))
		})
	}
	t.Run("sftp-wrong-hostkey", func(t *testing.T) {
		tc := cases["sftp"]
		tc.HostKey = "SHA256:not-the-key"
		if _, err := backup.Dial(ctx, tc, false, nil); err == nil || !strings.Contains(err.Error(), "changed") {
			t.Fatalf("expected host key mismatch, got %v", err)
		}
	})
	t.Run("scp-transfer", func(t *testing.T) {
		tc := cases["sftp"]
		res := backup.TestTarget(ctx, tc)
		tc.Type, tc.HostKey = backup.TypeSCP, res.HostKey
		tg, err := backup.Dial(ctx, tc, false, nil)
		must(t, err)
		defer tg.Close()
		// Portwell's server has no shell, so only the SCP transfers themselves are tested.
		must(t, tg.Put(ctx, "scp.bin", strings.NewReader("over scp"), 8))
		rc, err := tg.Get(ctx, "scp.bin")
		must(t, err)
		b, _ := io.ReadAll(rc)
		rc.Close()
		if string(b) != "over scp" {
			t.Fatalf("got %q", b)
		}
	})
}

func TestShellWords(t *testing.T) {
	got := shellWords(`scp -t -- '/Team/my files/it'\''s' "a \"b\"" c\ d`)
	want := []string{"scp", "-t", "--", "/Team/my files/it's", `a "b"`, "c d"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("%q", got)
	}
}
