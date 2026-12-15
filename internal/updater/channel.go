package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/qiyuanhuakai/deziromenu/internal/release"
	"io"
	"net/http"
	"strings"
)

// SetPreview controls both discovery and installation, including after a channel
// switch while a download is pending. Stable discovery never uses the list cache.
func (c *Client) SetPreview(enabled bool) { c.preview.Store(enabled) }
func (c *Client) allows(version string) bool {
	v, err := release.Parse(version)
	return err == nil && (!v.Preview || c.preview.Load())
}

func (c *Client) candidate(r GitHubRelease) bool {
	v, err := release.Parse(strings.TrimPrefix(r.TagName, "v"))
	if err != nil || r.TagName != "v"+v.Canonical || r.Prerelease != v.Preview || r.Draft || r.PublishedAt.IsZero() || r.HTMLURL != DefaultWebRepoURL+"/releases/tag/"+r.TagName {
		return false
	}
	prefix := DefaultWebRepoURL + "/releases/download/" + r.TagName + "/"
	assets := map[string]bool{}
	for _, a := range r.Assets {
		if assets[a.Name] || strings.ContainsAny(a.Name, "/\\") || a.BrowserDownloadURL != prefix+a.Name || a.Size <= 0 {
			return false
		}
		assets[a.Name] = true
	}
	if !assets["SHA256SUMS.txt"] || !assets["deziromenu-"+v.Canonical+".sigstore.json"] {
		return false
	}
	if c.goos == "windows" {
		return assets["deziromenu-"+v.Canonical+"-windows-"+c.goarch+"-setup.exe"]
	}
	if c.linuxDistro == DistroArch {
		return assets["PKGBUILD"]
	}
	if c.linuxDistro == DistroRPM {
		return assets["deziromenu-"+v.Canonical+"-1."+map[string]string{"amd64": "x86_64", "arm64": "aarch64"}[c.goarch]+".rpm"]
	}
	return assets["deziromenu_"+v.Canonical+"_"+c.goarch+".deb"]
}

// Only published release objects qualify. A newer git tag alone proves
// neither the availability of a complete installer nor its provenance.
func (c *Client) fetchCandidates(ctx context.Context) (GitHubRelease, error) {
	endpoint := strings.TrimSuffix(c.endpoint, "/latest") + "?per_page=50"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return GitHubRelease{}, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/vnd.github+json")
	if c.githubToken != "" && c.endpoint == DefaultLatestReleaseURL {
		req.Header.Set("Authorization", "Bearer "+c.githubToken)
	}
	c.mu.Lock()
	etag, saved := c.listETag, c.listBest
	c.mu.Unlock()
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return GitHubRelease{}, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 304:
		if etag != "" {
			return saved, nil
		}
	case 403, 429:
		return GitHubRelease{}, fmt.Errorf("GitHub release API rate limit or access denied (HTTP %d, reset %s)", resp.StatusCode, resp.Header.Get("X-RateLimit-Reset"))
	}
	if resp.StatusCode != 200 {
		return GitHubRelease{}, fmt.Errorf("GitHub releases HTTP %d", resp.StatusCode)
	}
	var list []GitHubRelease
	if err = json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&list); err != nil {
		return GitHubRelease{}, err
	}
	var best GitHubRelease
	for _, r := range list {
		if !c.candidate(r) {
			continue
		}
		if cmp, _ := CompareSemver(best.TagName, r.TagName); best.TagName == "" || cmp < 0 {
			best = r
		}
	}
	c.mu.Lock()
	c.listETag = resp.Header.Get("ETag")
	c.listBest = best
	c.mu.Unlock()
	return best, nil
}
