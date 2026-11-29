package updater

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"runtime"
	"strings"
	"time"

	"github.com/minio/selfupdate"
)

const maxDownload = 300 << 20 // 300 MiB

// ArchiveName is the GoReleaser archive name for a version and platform.
func ArchiveName(ver, goos, goarch string) string {
	ext := "tar.gz"
	if goos == "windows" {
		ext = "zip"
	}
	return fmt.Sprintf("portwell_%s_%s_%s.%s", strings.TrimPrefix(ver, "v"), goos, goarch, ext)
}

func findAsset(r *Release, name string) (Asset, bool) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return Asset{}, false
}

func download(ctx context.Context, c *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "portwell-updater")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: %s", path.Base(url), resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxDownload+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxDownload {
		return nil, errors.New("download too large")
	}
	return b, nil
}

// ParseChecksums parses a sha256sum style checksums.txt.
func ParseChecksums(b []byte) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 {
			out[strings.TrimPrefix(f[1], "*")] = strings.ToLower(f[0])
		}
	}
	return out
}

// ExtractBinary returns the portwell executable from a release archive.
func ExtractBinary(archive []byte, name, goos string) ([]byte, error) {
	want := "portwell"
	if goos == "windows" {
		want = "portwell.exe"
	}
	if strings.HasSuffix(name, ".zip") {
		zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			return nil, err
		}
		for _, f := range zr.File {
			if path.Base(f.Name) == want && !f.FileInfo().IsDir() {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return io.ReadAll(io.LimitReader(rc, maxDownload))
			}
		}
		return nil, fmt.Errorf("%s not found in %s", want, name)
	}
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if h.Typeflag == tar.TypeReg && path.Base(h.Name) == want {
			return io.ReadAll(io.LimitReader(tr, maxDownload))
		}
	}
	return nil, fmt.Errorf("%s not found in %s", want, name)
}

// Fetch downloads and verifies the binary for this platform.
func Fetch(ctx context.Context, c *http.Client, r *Release, progress func(string)) ([]byte, error) {
	if c == nil {
		c = &http.Client{Timeout: 10 * time.Minute}
	}
	name := ArchiveName(r.Version, runtime.GOOS, runtime.GOARCH)
	asset, ok := findAsset(r, name)
	if !ok {
		return nil, fmt.Errorf("release %s has no build for %s/%s", r.Tag, runtime.GOOS, runtime.GOARCH)
	}
	sums, ok := findAsset(r, "checksums.txt")
	if !ok {
		return nil, fmt.Errorf("release %s has no checksums.txt", r.Tag)
	}
	progress("downloading")
	sumFile, err := download(ctx, c, sums.URL)
	if err != nil {
		return nil, err
	}
	archive, err := download(ctx, c, asset.URL)
	if err != nil {
		return nil, err
	}
	progress("verifying")
	want := ParseChecksums(sumFile)[name]
	got := sha256.Sum256(archive)
	if want == "" || hex.EncodeToString(got[:]) != want {
		return nil, fmt.Errorf("checksum mismatch for %s", name)
	}
	return ExtractBinary(archive, name, runtime.GOOS)
}

// Install replaces the running executable with bin.
func Install(bin []byte) error {
	if err := selfupdate.Apply(bytes.NewReader(bin), selfupdate.Options{}); err != nil {
		if rerr := selfupdate.RollbackError(err); rerr != nil {
			return fmt.Errorf("update failed and rollback failed: %v (original: %w)", rerr, err)
		}
		return err
	}
	return nil
}
