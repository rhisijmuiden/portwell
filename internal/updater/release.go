// Package updater checks GitHub Releases for new Portwell versions and
// replaces the running binary in place.
//
// Channels map to releases as follows:
//   - production: the newest release that is not a pre-release (tagged
//     vX.Y.Z from the main branch).
//   - test: the newest release of any kind, including pre-releases tagged
//     vX.Y.Z-test.N from the test branch.
package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"

	"github.com/rhisijmuiden/portwell/internal/version"
)

// Release is a published Portwell release.
type Release struct {
	Version     string    `json:"version"`
	Tag         string    `json:"tag"`
	Name        string    `json:"name"`
	Notes       string    `json:"notes"`
	URL         string    `json:"url"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"publishedAt"`
	Assets      []Asset   `json:"-"`
}

// Asset is a downloadable release file.
type Asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
	Size int64  `json:"size"`
}

type ghRelease struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []Asset   `json:"assets"`
}

// Source lists releases.
type Source interface {
	Releases(ctx context.Context) ([]Release, error)
}

// GitHub reads releases from the GitHub REST API.
type GitHub struct {
	Repo    string // owner/name
	BaseURL string // defaults to https://api.github.com
	Client  *http.Client

	mu      sync.Mutex
	cached  []Release
	fetched time.Time
}

const cacheTTL = 5 * time.Minute

// Releases returns published (non-draft) releases, newest API order.
func (g *GitHub) Releases(ctx context.Context) ([]Release, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.cached != nil && time.Since(g.fetched) < cacheTTL {
		return g.cached, nil
	}
	base := g.BaseURL
	if base == "" {
		base = "https://api.github.com"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		fmt.Sprintf("%s/repos/%s/releases?per_page=50", strings.TrimRight(base, "/"), g.Repo), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "portwell-updater/"+version.Version)
	resp, err := g.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch releases: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch releases: GitHub answered %s", resp.Status)
	}
	var raw []ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode releases: %w", err)
	}
	out := make([]Release, 0, len(raw))
	for _, r := range raw {
		if r.Draft || !semver.IsValid(r.TagName) {
			continue
		}
		out = append(out, Release{
			Version:     strings.TrimPrefix(r.TagName, "v"),
			Tag:         r.TagName,
			Name:        r.Name,
			Notes:       r.Body,
			URL:         r.HTMLURL,
			Prerelease:  r.Prerelease,
			PublishedAt: r.PublishedAt,
			Assets:      r.Assets,
		})
	}
	g.cached, g.fetched = out, time.Now()
	return out, nil
}

// Invalidate drops the cache so the next call hits the API.
func (g *GitHub) Invalidate() {
	g.mu.Lock()
	g.cached = nil
	g.mu.Unlock()
}

func (g *GitHub) client() *http.Client {
	if g.Client != nil {
		return g.Client
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// Pick returns the newest release for a channel, or nil.
func Pick(releases []Release, channel string) *Release {
	var best *Release
	for i := range releases {
		r := &releases[i]
		if channel != version.ChannelTest && r.Prerelease {
			continue
		}
		if best == nil || semver.Compare(r.Tag, best.Tag) > 0 {
			best = r
		}
	}
	return best
}

// Compare compares two versions without the leading "v".
func Compare(a, b string) int {
	return semver.Compare("v"+strings.TrimPrefix(a, "v"), "v"+strings.TrimPrefix(b, "v"))
}
