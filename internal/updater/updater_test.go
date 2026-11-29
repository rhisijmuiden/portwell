package updater

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rhisijmuiden/portwell/internal/version"
)

const releasesJSON = `[
 {"tag_name":"v1.3.0-test.4","prerelease":true,"assets":[]},
 {"tag_name":"v1.2.0","prerelease":false,"assets":[]},
 {"tag_name":"v1.1.0","prerelease":false,"assets":[]},
 {"tag_name":"v9.9.9","draft":true,"assets":[]},
 {"tag_name":"not-semver","assets":[]}
]`

func testSource(t *testing.T) *GitHub {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/o/r/releases" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(releasesJSON))
	}))
	t.Cleanup(srv.Close)
	return &GitHub{Repo: "o/r", BaseURL: srv.URL}
}

func TestPickPerChannel(t *testing.T) {
	rels, err := testSource(t).Releases(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rels) != 3 {
		t.Fatalf("want 3 releases (draft and invalid skipped), got %d", len(rels))
	}
	if got := Pick(rels, "production").Version; got != "1.2.0" {
		t.Fatalf("production: got %s", got)
	}
	if got := Pick(rels, "test").Version; got != "1.3.0-test.4" {
		t.Fatalf("test: got %s", got)
	}
}

func TestCheckDowngradeWhenLeavingTest(t *testing.T) {
	old := version.Version
	t.Cleanup(func() { version.Version = old })
	version.Version = "1.3.0-test.4"
	m := &Manager{Source: testSource(t), InstallMode: ModeManual}
	res, err := m.Check(context.Background(), "production")
	if err != nil {
		t.Fatal(err)
	}
	if !res.UpdateAvailable || !res.Downgrade || res.Latest.Version != "1.2.0" {
		t.Fatalf("unexpected result: %+v", res)
	}
	res, _ = m.Check(context.Background(), "test")
	if res.UpdateAvailable {
		t.Fatalf("already on newest test build: %+v", res)
	}
}

func TestDockerCannotSelfUpdate(t *testing.T) {
	m := &Manager{Source: testSource(t), InstallMode: ModeDocker, DockerImage: "ghcr.io/o/r"}
	if _, err := m.Apply(context.Background(), "production"); err != ErrNotSupported {
		t.Fatalf("want ErrNotSupported, got %v", err)
	}
	res, _ := m.Check(context.Background(), "test")
	if res.DockerImage != "ghcr.io/o/r:test" {
		t.Fatalf("got %q", res.DockerImage)
	}
}

func TestChecksumsAndExtract(t *testing.T) {
	sums := ParseChecksums([]byte("abc123  portwell_1.0.0_linux_amd64.tar.gz\ndef  checksums.txt\n"))
	if sums["portwell_1.0.0_linux_amd64.tar.gz"] != "abc123" {
		t.Fatalf("got %v", sums)
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	body := []byte("#!binary")
	tw.WriteHeader(&tar.Header{Name: "portwell", Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg})
	tw.Write(body)
	tw.Close()
	gz.Close()
	got, err := ExtractBinary(buf.Bytes(), "x.tar.gz", "linux")
	if err != nil || string(got) != string(body) {
		t.Fatalf("extract: %q %v", got, err)
	}
	if ArchiveName("v1.0.0", "windows", "amd64") != "portwell_1.0.0_windows_amd64.zip" {
		t.Fatal("archive name")
	}
}
