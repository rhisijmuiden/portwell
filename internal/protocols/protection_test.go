package protocols

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jlaffaye/ftp"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"

	"github.com/rhisijmuiden/portwell/internal/store"
)

// The recycle bin, versions and quotas work the same over every protocol.
func TestProtectionOverProtocols(t *testing.T) {
	e := setupEnv(t)
	ctx := context.Background()

	c := sshClient(t, e, ssh.Password(e.appPw))
	sc, err := sftp.NewClient(c)
	must(t, err)
	defer sc.Close()
	put := func(p, body string) error {
		f, err := sc.Create(p) // WRITE|CREAT|TRUNC
		if err != nil {
			return err
		}
		if _, err := f.ReadFrom(strings.NewReader(body)); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	}
	must(t, put("/Team/plan.txt", "first"))
	must(t, put("/Team/plan.txt", "second"))
	must(t, sc.Remove("/Team/plan.txt"))

	bin, err := e.st.ListBinItems(ctx, store.BinTrash, nil)
	must(t, err)
	if len(bin) != 1 || bin[0].Path != "/team/plan.txt" || bin[0].Username != "jan@example.com" {
		t.Fatalf("bin: %+v", bin)
	}
	vs, err := e.st.ListVersions(ctx, bin[0].BackendID, "/team/plan.txt")
	must(t, err)
	if len(vs) != 1 || vs[0].Size != 5 {
		t.Fatalf("versions: %+v", vs)
	}
	// The reserved folder is not reachable over SFTP either.
	if _, err := sc.Stat("/Team/../.portwell"); err == nil {
		t.Fatal("reserved folder reachable")
	}

	// Quota on personal storage over FTP.
	gs, _ := e.st.UserGroups(ctx, e.user.ID)
	must(t, e.st.SetQuota(ctx, store.QuotaGroup, gs[0].ID, 2048))
	must(t, e.prot.InvalidateQuotas(ctx))
	fc, err := ftp.Dial(e.addr("ftp"), ftp.DialWithTimeout(5*time.Second))
	must(t, err)
	defer fc.Quit()
	must(t, fc.Login("jan@example.com", e.appPw))
	must(t, fc.Stor("/Home/a.bin", bytes.NewReader(make([]byte, 1500))))
	err = fc.Stor("/Home/b.bin", bytes.NewReader(make([]byte, 1500)))
	if err == nil {
		t.Fatal("upload over quota succeeded over FTP")
	}
	if _, err := sc.Stat("/Home/b.bin"); err == nil {
		// Some FTP clients leave the partial file; it must not be over quota.
		fi, _ := sc.Stat("/Home/b.bin")
		if fi.Size() > 548 {
			t.Fatalf("partial file too large: %d", fi.Size())
		}
	}
	if err := put("/Home/c.bin", string(make([]byte, 1500))); err == nil {
		t.Fatal("upload over quota succeeded over SFTP")
	}
}
