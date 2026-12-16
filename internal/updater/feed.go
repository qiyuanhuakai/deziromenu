package updater

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/release"
)

// The public Atom feed only lists published releases (including previews).
// Never use a tag list or follow untrusted links from release notes. Use
// canonical versions to construct all download URLs at the official origin.
func (c *Client) fetchPublishedFeed(ctx context.Context) (GitHubRelease, error) {
	const releases = DefaultWebRepoURL + "/releases"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, releases+".atom", nil)
	if err != nil {
		return GitHubRelease{}, err
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "application/atom+xml")
	req.Header.Set("Cache-Control", "no-cache")
	// This endpoint is public and fixed. Asset downloads below may
	// redirect to GitHub's CDN, but the feed itself must stay here.
	feedClient := *c.httpClient
	feedClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := feedClient.Do(req)
	if err != nil {
		return GitHubRelease{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return GitHubRelease{}, fmt.Errorf("GitHub releases feed HTTP %d", resp.StatusCode)
	}
	var feed struct {
		XMLName xml.Name `xml:"http://www.w3.org/2005/Atom feed"`
		ID      string   `xml:"id"`
		Entries []struct {
			Updated time.Time `xml:"updated"`
			Link    struct {
				Rel  string `xml:"rel,attr"`
				Href string `xml:"href,attr"`
			} `xml:"link"`
		} `xml:"entry"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&feed); err != nil {
		return GitHubRelease{}, err
	}
	if feed.ID != "tag:github.com,2008:"+releases {
		return GitHubRelease{}, errors.New("unexpected GitHub releases feed")
	}
	var list []GitHubRelease
	for _, e := range feed.Entries {
		version, found := strings.CutPrefix(e.Link.Href, releases+"/tag/v")
		v, err := release.Parse(version)
		if !found || e.Link.Rel != "alternate" || e.Updated.IsZero() || err != nil || v.Canonical != version {
			continue
		}
		list = append(list, GitHubRelease{TagName: "v" + version, Prerelease: v.Preview, HTMLURL: e.Link.Href, PublishedAt: e.Updated})
	}
	sort.Slice(list, func(i, j int) bool {
		cmp, _ := CompareSemver(list[i].TagName, list[j].TagName)
		return cmp > 0
	})
	if len(list) == 0 {
		return GitHubRelease{}, errors.New("no published versions in GitHub releases feed")
	}
	// Probe only potential upgrades. Never turn an incomplete newer release
	// into an "up to date" result or loop over the whole history on errors.
	for i, r := range list {
		if cmp, err := CompareSemver(c.currentVersion, r.TagName); err == nil && cmp >= 0 {
			if i == 0 {
				return GitHubRelease{}, nil
			}
			break
		}
		if i >= 2 || ctx.Err() != nil {
			break
		}
		version := strings.TrimPrefix(r.TagName, "v")
		prefix := releases + "/download/" + r.TagName + "/"
		var probes sync.WaitGroup
		for _, name := range []string{c.installAsset(version), "SHA256SUMS.txt", "deziromenu-" + version + ".sigstore.json"} {
			r.Assets = append(r.Assets, GitHubAsset{Name: name, BrowserDownloadURL: prefix + name})
		}
		for i := range r.Assets {
			probes.Go(func() {
				a := &r.Assets[i]
				req, err := http.NewRequestWithContext(ctx, http.MethodHead, a.BrowserDownloadURL, nil)
				if err != nil {
					return
				}
				req.Header.Set("User-Agent", c.userAgent)
				resp, err := c.httpClient.Do(req)
				if err != nil {
					return
				}
				defer resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					a.Size = resp.ContentLength
				}
			})
		}
		probes.Wait()
		if c.candidate(r) {
			return r, nil
		}
	}
	return GitHubRelease{}, errors.New("could not confirm the published release assets")
}
