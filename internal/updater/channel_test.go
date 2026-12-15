package updater

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func previewRelease(v string) GitHubRelease {
	r := GitHubRelease{TagName: "v" + v, HTMLURL: DefaultWebRepoURL + "/releases/tag/v" + v, PublishedAt: time.Unix(1, 0), Prerelease: strings.Contains(v, "-")}
	for _, name := range []string{"SHA256SUMS.txt", "deziromenu-" + v + ".sigstore.json", "deziromenu-" + v + "-windows-amd64-setup.exe"} {
		r.Assets = append(r.Assets, GitHubAsset{Name: name, Size: 100, BrowserDownloadURL: DefaultWebRepoURL + "/releases/download/v" + v + "/" + name})
	}
	return r
}

func TestPreviewChannel(t *testing.T) {
	draft := previewRelease("0.3.0")
	draft.Draft = true
	bad := previewRelease("0.2.0-rc.1")
	bad.Prerelease = false
	wrong := previewRelease("0.2.0-beta.9")
	wrong.Assets[1].BrowserDownloadURL = "https://example.org/not-official"
	missing := previewRelease("0.2.0-beta.8")
	missing.Assets = missing.Assets[:2]
	foreign := previewRelease("0.2.0-beta.2")
	foreign.HTMLURL = "https://example.org/other"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			json.NewEncoder(w).Encode(previewRelease("0.2.0-beta.1"))
		case "/releases":
			if r.Header.Get("If-None-Match") == "test-etag" {
				w.WriteHeader(304)
				return
			}
			w.Header().Set("ETag", "test-etag")
			json.NewEncoder(w).Encode([]GitHubRelease{draft, bad, wrong, missing, foreign, previewRelease("0.2.0-alpha.2"), previewRelease("0.2.0-alpha.10"), previewRelease("0.1.10"), previewRelease("0.2.0-beta.02")})
		default:
			w.WriteHeader(429)
		}
	}))
	defer server.Close()
	c := New(Options{OS: "windows", Arch: "amd64", CurrentVersion: "0.1.10", EndpointURL: server.URL + "/releases/latest"})
	if _, ok, err := c.Check(t.Context(), ""); ok || err != nil {
		t.Fatal(ok, err)
	}
	c.SetPreview(true)
	for range 2 {
		r, ok, err := c.Check(t.Context(), "")
		if !ok || err != nil || r.Version != "0.2.0-alpha.10" {
			t.Fatal(r, ok, err)
		}
	}
	c.SetPreview(false)
	if c.allows("0.2.0-rc.1") || !c.allows("0.2.0") {
		t.Fatal("stable channel violation")
	}
	c.SetPreview(true)
	c.endpoint = server.URL + "/limit"
	if _, _, err := c.Check(t.Context(), ""); err == nil || !strings.Contains(err.Error(), "rate limit") {
		t.Fatal(err)
	}
}

func TestUpgradeSequence(t *testing.T) {
	versions := []string{"0.1.10", "0.2.0-alpha.2", "0.2.0-alpha.10", "0.2.0-beta.1", "0.2.0-rc.1", "0.2.0"}
	for i, from := range versions {
		t.Run(from, func(t *testing.T) {
			upto := min(len(versions), i+2)
			var list []GitHubRelease
			for _, v := range versions[:upto] {
				list = append(list, previewRelease(v))
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/releases/latest" {
					latest := list[0]
					if !list[upto-1].Prerelease {
						latest = list[upto-1]
					}
					json.NewEncoder(w).Encode(latest)
					return
				}
				json.NewEncoder(w).Encode(list)
			}))
			defer server.Close()
			c := New(Options{OS: "windows", Arch: "amd64", CurrentVersion: from, EndpointURL: server.URL + "/releases/latest"})
			for _, on := range []bool{false, true, false} {
				c.SetPreview(on)
				r, ok, err := c.Check(t.Context(), "")
				want := i+1 < len(versions) && (on || versions[i+1] == "0.2.0")
				if err != nil || ok != want || ok && (r == nil || r.Version != versions[i+1]) {
					t.Fatalf("preview=%v got %+v ok=%v err=%v", on, r, ok, err)
				}
			}
		})
	}
}

func TestArchPreviewRecipe(t *testing.T) {
	const v = "0.2.0-rc.2"
	r := previewRelease(v)
	link := DefaultWebRepoURL + "/releases/download/v" + v + "/PKGBUILD"
	r.Assets = append(r.Assets, GitHubAsset{Name: "PKGBUILD", BrowserDownloadURL: link, Size: 500})
	c := New(Options{OS: "linux", Arch: "amd64", LinuxDistro: DistroArch})
	if !c.candidate(r) || SelectInstallerAsset(r, "linux", "amd64", DistroArch).InstallHint != link {
		t.Fatal("missing release-specific recipe")
	}
	r.Assets[len(r.Assets)-1].BrowserDownloadURL = "https://example.org/PKGBUILD"
	if c.candidate(r) || SelectInstallerAsset(r, "linux", "amd64", DistroArch).InstallHint != "" {
		t.Fatal("accepted unofficial recipe")
	}
}
