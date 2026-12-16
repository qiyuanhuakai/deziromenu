package updater

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

const publicFeed = `<feed xmlns="http://www.w3.org/2005/Atom">
<id>tag:github.com,2008:` + DefaultWebRepoURL + `/releases</id>
<entry><updated>2026-11-01T09:00:00Z</updated><link rel="alternate" href="` + DefaultWebRepoURL + `/releases/tag/v0.2.0-rc.2"/></entry>
<entry><updated>2026-11-02T09:00:00Z</updated><link rel="alternate" href="https://example.org/releases/tag/v9.9.9"/></entry>
<entry><updated>2026-11-02T09:00:00Z</updated><link rel="alternate" href="` + DefaultWebRepoURL + `/releases/tag/v0.2.0-rc.10"/></entry>
</feed>`

func TestManualCheckAfterSwitchingNetworks(t *testing.T) {
	var api, web, heads atomic.Int32
	hc := &http.Client{Transport: releaseRoundTrip(func(req *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		switch {
		case req.URL.Host == "api.github.com":
			if api.Add(1) == 1 {
				w.Header().Set("Retry-After", "3600")
				w.WriteHeader(403)
			} else {
				json.NewEncoder(w).Encode([]GitHubRelease{previewRelease("0.2.0-rc.11")})
			}
		case req.Header.Get("Authorization") != "":
			t.Errorf("credentials sent to %s", req.URL.Host)
		case req.URL.String() == DefaultWebRepoURL+"/releases.atom":
			web.Add(1)
			fmt.Fprint(w, publicFeed)
		case req.Method == "HEAD" && strings.HasPrefix(req.URL.String(), DefaultWebRepoURL+"/releases/download/v0.2.0-rc.10/"):
			heads.Add(1)
			w.Header().Set("Content-Length", "123")
		default:
			t.Errorf("unexpected request %s", req.URL)
		}
		return w.Result(), nil
	})}
	c := New(Options{OS: "windows", Arch: "amd64", CurrentVersion: "0.2.0-rc.5", HTTPClient: hc})
	c.githubToken = "api-only"
	c.SetPreview(true)
	info, ok, err := c.CheckManual(t.Context())
	if err != nil || !ok || info.Version != "0.2.0-rc.10" || info.AssetSize != 123 || info.ChecksumURL != DefaultWebRepoURL+"/releases/download/v0.2.0-rc.10/SHA256SUMS.txt" || web.Load() != 1 || heads.Load() != 3 || api.Load() != 1 {
		t.Fatal(info, ok, err, web.Load(), heads.Load(), api.Load())
	}
	if c.apiCooldown(t.Context()) == nil {
		t.Fatal("no quota protection for background checks")
	}
	info, ok, err = c.CheckManual(t.Context())
	if err != nil || !ok || info.Version != "0.2.0-rc.11" || api.Load() != 2 || web.Load() != 1 || c.apiCooldown(t.Context()) != nil {
		t.Fatal(info, ok, err)
	}
}

func TestFeedCannotAuthorizeIncompleteUpdate(t *testing.T) {
	for _, feed := range []string{publicFeed, strings.Replace(publicFeed, "tag:github.com", "wrong", 1), "<html/>"} {
		hc := &http.Client{Transport: releaseRoundTrip(func(req *http.Request) (*http.Response, error) {
			w := httptest.NewRecorder()
			switch {
			case req.URL.Host == "api.github.com":
				w.WriteHeader(429)
			case req.Method == "GET":
				fmt.Fprint(w, feed)
			case strings.HasSuffix(req.URL.Path, ".sigstore.json"):
				w.WriteHeader(404)
			default:
				w.Header().Set("Content-Length", "123")
			}
			return w.Result(), nil
		})}
		c := New(Options{OS: "windows", Arch: "amd64", CurrentVersion: "0.2.0-rc.1", HTTPClient: hc})
		c.SetPreview(true)
		for range 2 {
			info, ok, err := c.CheckManual(t.Context())
			var denied *APIAccessError
			if info != nil || ok || !errors.As(err, &denied) || strings.Contains(err.Error(), "Retry after") {
				t.Fatal(info, ok, err)
			}
		}
	}
}

func TestManualFailurePreservesBackgroundLimit(t *testing.T) {
	var api atomic.Int32
	hc := &http.Client{Transport: releaseRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "api.github.com" {
			t.Fatalf("unexpected request: %s", req.URL.Host)
		}
		if api.Add(1) == 1 {
			w := httptest.NewRecorder()
			w.Header().Set("Retry-After", "900")
			w.WriteHeader(429)
			return w.Result(), nil
		}
		if req.Header.Get("Cache-Control") != "no-cache" {
			t.Error("manual check did not revalidate")
		}
		return nil, errors.New("network offline")
	})}
	c := New(Options{EndpointURL: "https://api.github.com/repos/example/demo/releases/latest", OS: "windows", Arch: "amd64", CurrentVersion: "0.2.0-rc.1", HTTPClient: hc})
	c.SetPreview(true)
	_, _, _ = c.Check(t.Context(), "")
	if _, _, err := c.CheckManual(t.Context()); err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatal(err)
	}
	if _, _, err := c.Check(t.Context(), ""); err == nil || api.Load() != 2 {
		t.Fatal("retry cleared cooldown", api.Load(), err)
	}
}
