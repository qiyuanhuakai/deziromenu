package updater

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// DefaultWebRepoURL is the rate-limit-free GitHub web repository URL used as the primary update check source.
const DefaultWebRepoURL = "https://github.com/qiyuanhuakai/deziromenu"

// DefaultLatestReleaseURL targets the GitHub Releases API (used only for best-effort release-note enrichment).
const DefaultLatestReleaseURL = "https://api.github.com/repos/qiyuanhuakai/deziromenu/releases/latest"

// LinuxDistroFamily identifies the preferred Linux installer format.
type LinuxDistroFamily string

const (
	DistroDebian LinuxDistroFamily = "deb"
	DistroRPM    LinuxDistroFamily = "rpm"
	DistroArch   LinuxDistroFamily = "aur"
	DistroOther  LinuxDistroFamily = "other"
)

// GitHubAsset represents one downloadable release asset from the GitHub API or SHA256SUMS.txt.
type GitHubAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// GitHubRelease represents the subset of GitHub Releases payload used by Updater.
type GitHubRelease struct {
	TagName     string        `json:"tag_name"`
	Name        string        `json:"name"`
	HTMLURL     string        `json:"html_url"`
	Body        string        `json:"body"`
	Draft       bool          `json:"draft"`
	Prerelease  bool          `json:"prerelease"`
	PublishedAt time.Time     `json:"published_at"`
	Assets      []GitHubAsset `json:"assets"`
}

// Options configures the auto-updater client (injectable for deterministic testing).
type Options struct {
	// WebRepoURL is the rate-limit-free GitHub repo base URL (default: https://github.com/qiyuanhuakai/deziromenu).
	// Primary check uses GET <WebRepoURL>/releases/latest redirect + <WebRepoURL>/releases/download/<tag>/SHA256SUMS.txt.
	WebRepoURL string
	// EndpointURL is the GitHub API releases/latest URL (used for best-effort enrichment or when WebRepoURL is unset with a custom EndpointURL).
	EndpointURL    string
	CurrentVersion string
	OS             string
	Arch           string
	LinuxDistro    LinuxDistroFamily
	HTTPClient     *http.Client
	UserAgent      string
	GitHubToken    string
}

// Client checks GitHub Releases, respects quota responses from the API,
// downloads platform installers, verifies SHA-256, and executes Spec §17.1 safe upgrade hooks.
type Client struct {
	webRepoURL     string
	endpoint       string
	useWebPrimary  bool
	currentVersion string
	goos           string
	goarch         string
	linuxDistro    LinuxDistroFamily
	httpClient     *http.Client
	downloadClient *http.Client
	userAgent      string
	githubToken    string

	mu           sync.Mutex
	preview      atomic.Bool
	apiLimit     APIAccessError
	listETag     string
	listBest     GitHubRelease
	cachedETag   string
	cachedAPIRel *GitHubRelease
}

// NormalizeVersion strips any number of leading "v"/"V" prefixes so versions never render as "vv0.1.2".
func NormalizeVersion(raw string) string {
	s := strings.TrimSpace(raw)
	for strings.HasPrefix(s, "v") || strings.HasPrefix(s, "V") {
		s = s[1:]
	}
	return s
}

// New creates a new updater Client.
func New(opts Options) *Client {
	webRepo := strings.TrimRight(strings.TrimSpace(opts.WebRepoURL), "/")
	ep := strings.TrimSpace(opts.EndpointURL)

	// Use rate-limit-free GitHub web redirect + SHA256SUMS.txt whenever WebRepoURL is provided
	// OR when using default production endpoints (neither custom EndpointURL nor WebRepoURL).
	useWeb := false
	if webRepo != "" {
		useWeb = true
	} else if ep == "" || ep == DefaultLatestReleaseURL {
		webRepo = DefaultWebRepoURL
		useWeb = true
	}
	if ep == "" {
		ep = DefaultLatestReleaseURL
	}

	cur := NormalizeVersion(opts.CurrentVersion)
	if cur == "" {
		cur = NormalizeVersion(model.AppVersion)
	}
	goos := opts.OS
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := opts.Arch
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	distro := opts.LinuxDistro
	if distro == "" && goos == "linux" {
		distro = DetectLinuxDistro("/etc/os-release")
	}
	hc, dl := opts.HTTPClient, opts.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
		// Release metadata is small. Let the app's ten-minute download
		// deadline cover the whole installer even on slower connections.
		dl = &http.Client{Timeout: 10 * time.Minute}
	}
	ua := opts.UserAgent
	if ua == "" {
		ua = fmt.Sprintf("DeziroMenu/%s (%s; %s)", cur, goos, goarch)
	}
	tok := strings.TrimSpace(opts.GitHubToken)
	if tok == "" {
		tok = strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
	}
	return &Client{
		webRepoURL:     webRepo,
		endpoint:       ep,
		useWebPrimary:  useWeb,
		currentVersion: cur,
		goos:           goos,
		goarch:         goarch,
		linuxDistro:    distro,
		httpClient:     hc,
		downloadClient: dl,
		userAgent:      ua,
		githubToken:    tok,
	}
}

// DetectLinuxDistro inspects an os-release file to determine deb vs rpm vs Arch/AUR.
func DetectLinuxDistro(osReleasePath string) LinuxDistroFamily {
	b, err := os.ReadFile(osReleasePath)
	if err != nil {
		return DistroDebian
	}
	return ParseLinuxDistro(string(b))
}

// ParseLinuxDistro classifies /etc/os-release content into Debian, RPM, or Arch/AUR.
func ParseLinuxDistro(content string) LinuxDistroFamily {
	var id, idLike string
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "ID=") {
			id = strings.ToLower(strings.Trim(strings.TrimPrefix(line, "ID="), `"'`))
		} else if strings.HasPrefix(line, "ID_LIKE=") {
			idLike = strings.ToLower(strings.Trim(strings.TrimPrefix(line, "ID_LIKE="), `"'`))
		}
	}
	all := id + " " + idLike
	switch {
	case strings.Contains(all, "arch") || strings.Contains(all, "manjaro") || strings.Contains(all, "endeavouros"):
		return DistroArch
	case strings.Contains(all, "fedora") || strings.Contains(all, "rhel") || strings.Contains(all, "centos") ||
		strings.Contains(all, "rocky") || strings.Contains(all, "alma") || strings.Contains(all, "suse"):
		return DistroRPM
	case strings.Contains(all, "debian") || strings.Contains(all, "ubuntu") || strings.Contains(all, "mint") || strings.Contains(all, "pop"):
		return DistroDebian
	default:
		return DistroOther
	}
}

// CheckManual always revalidates over the network. A quota observed on a
// different connection must not suppress an explicit check. Background
// checks still honor the server's retry instructions and skipped versions.
func (c *Client) CheckManual(ctx context.Context) (*model.UpdateInfo, bool, error) {
	return c.check(ctx, "", true)
}

// Check queries GitHub Releases and returns (*model.UpdateInfo, true, nil) when a newer
// non-skipped version is available, or (nil, false, nil) when already up to date.
//
// In default/web mode, Check uses the rate-limit-free GitHub web redirect
// (`/releases/latest` -> `/releases/tag/<tag>`) plus `/releases/download/<tag>/SHA256SUMS.txt`,
// and only queries `api.github.com` as best-effort enrichment (silently ignoring HTTP 403/429).
func (c *Client) Check(ctx context.Context, skippedVersion string) (*model.UpdateInfo, bool, error) {
	return c.check(ctx, skippedVersion, false)
}

func (c *Client) check(ctx context.Context, skippedVersion string, manual bool) (*model.UpdateInfo, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	var (
		rel  GitHubRelease
		sums map[string]string
		err  error
	)

	preview := c.preview.Load()
	if preview {
		rel, err = c.fetchCandidates(ctx, manual)
		if err != nil {
			return nil, false, err
		}
		if rel.TagName == "" {
			return nil, false, nil
		}
	} else if c.useWebPrimary {
		rel, sums, err = c.checkViaWebRedirect(ctx)
		if err != nil {
			// Fallback to GitHub API only if web redirect itself failed (e.g. corporate mirror).
			apiRel, apiErr := c.fetchAPIRelease(ctx, manual)
			if apiErr != nil {
				return nil, false, err
			}
			rel = apiRel
		} else {
			// Best-effort enrichment for release notes / published_at / asset sizes; silently ignore 403/429/errors!
			enrichCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			apiRel, apiErr := c.fetchAPIRelease(enrichCtx, manual)
			cancel()
			if apiErr == nil && NormalizeVersion(apiRel.TagName) == NormalizeVersion(rel.TagName) {
				if apiRel.Body != "" {
					rel.Body = apiRel.Body
				}
				if !apiRel.PublishedAt.IsZero() {
					rel.PublishedAt = apiRel.PublishedAt
				}
				if apiRel.HTMLURL != "" {
					rel.HTMLURL = apiRel.HTMLURL
				}
				if len(apiRel.Assets) > 0 {
					sizeByName := make(map[string]int64, len(apiRel.Assets))
					for _, a := range apiRel.Assets {
						sizeByName[a.Name] = a.Size
					}
					for i := range rel.Assets {
						if sz, ok := sizeByName[rel.Assets[i].Name]; ok && sz > 0 {
							rel.Assets[i].Size = sz
						}
					}
				}
			}
		}
	} else {
		rel, err = c.fetchAPIRelease(ctx, manual)
		if err != nil {
			return nil, false, err
		}
	}

	if rel.Draft || !preview && rel.Prerelease || !c.allows(strings.TrimPrefix(rel.TagName, "v")) {
		return nil, false, nil
	}

	latestVer := NormalizeVersion(rel.TagName)
	cmp, err := CompareSemver(c.currentVersion, latestVer)
	if err != nil {
		return nil, false, err
	}
	if cmp >= 0 {
		return nil, false, nil
	}
	if skippedVersion != "" {
		if NormalizeVersion(skippedVersion) == latestVer {
			return nil, false, nil
		}
	}

	info := SelectInstallerAsset(rel, c.goos, c.goarch, c.linuxDistro)
	info.Version = latestVer
	if preview && c.goos == "windows" && info.AssetName != "deziromenu-"+latestVer+"-windows-"+c.goarch+"-setup.exe" {
		return nil, false, errors.New("unexpected preview asset")
	}
	if info.AssetName != "" && info.ExpectedSHA256 == "" && sums != nil {
		if h, ok := sums[info.AssetName]; ok {
			info.ExpectedSHA256 = h
		}
	}
	return &info, true, nil
}

// checkViaWebRedirect resolves the latest release tag via GitHub's rate-limit-free HTTP redirect
// and constructs the asset list directly from the release's SHA256SUMS.txt.
func (c *Client) checkViaWebRedirect(ctx context.Context) (GitHubRelease, map[string]string, error) {
	latestURL := c.webRepoURL + "/releases/latest"

	// Create a shallow copy of httpClient with a redirect inspector so we never mutate caller's client.
	probeClient := *c.httpClient
	var redirectedTag string
	var finalTagURL string
	probeClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if tag := extractTagFromPath(req.URL.Path); tag != "" {
			redirectedTag = tag
			finalTagURL = req.URL.String()
			return http.ErrUseLastResponse // Stop immediately once we have the tag!
		}
		if len(via) >= 5 {
			return errors.New("too many redirects resolving latest release")
		}
		return nil
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, latestURL, nil)
	if err != nil {
		return GitHubRelease{}, nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := probeClient.Do(req)
	if err != nil {
		return GitHubRelease{}, nil, fmt.Errorf("updater web redirect check failed: %w", err)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()

	if redirectedTag == "" {
		if loc := resp.Header.Get("Location"); loc != "" {
			if tag := extractTagFromPath(loc); tag != "" {
				redirectedTag = tag
				finalTagURL = loc
			}
		}
	}
	if redirectedTag == "" && resp.Request != nil && resp.Request.URL != nil {
		if tag := extractTagFromPath(resp.Request.URL.Path); tag != "" {
			redirectedTag = tag
			finalTagURL = resp.Request.URL.String()
		}
	}
	if redirectedTag == "" {
		return GitHubRelease{}, nil, fmt.Errorf("updater: could not resolve latest release tag from %s (HTTP %d)", latestURL, resp.StatusCode)
	}

	if finalTagURL == "" || !strings.HasPrefix(finalTagURL, "http") {
		finalTagURL = fmt.Sprintf("%s/releases/tag/%s", c.webRepoURL, redirectedTag)
	}

	dlBase := fmt.Sprintf("%s/releases/download/%s", c.webRepoURL, redirectedTag)
	checksumURL := dlBase + "/SHA256SUMS.txt"

	// Fetch SHA256SUMS.txt directly from github.com (no API rate limit!).
	sums, err := c.fetchAllSHA256Sums(ctx, checksumURL)
	if err != nil {
		return GitHubRelease{}, nil, fmt.Errorf("updater: failed to read release checksums for %s: %w", redirectedTag, err)
	}

	// Deterministic asset ordering from SHA256SUMS.txt.
	names := make([]string, 0, len(sums))
	for name := range sums {
		names = append(names, name)
	}
	sort.Strings(names)

	assets := make([]GitHubAsset, 0, len(names)+1)
	for _, name := range names {
		assets = append(assets, GitHubAsset{
			Name:               name,
			BrowserDownloadURL: dlBase + "/" + name,
		})
	}
	assets = append(assets, GitHubAsset{
		Name:               "SHA256SUMS.txt",
		BrowserDownloadURL: checksumURL,
	})

	rel := GitHubRelease{
		TagName: redirectedTag,
		Name:    "DeziroMenu " + redirectedTag,
		HTMLURL: finalTagURL,
		Assets:  assets,
	}
	return rel, sums, nil
}

func extractTagFromPath(rawPath string) string {
	const marker = "/releases/tag/"
	idx := strings.Index(rawPath, marker)
	if idx < 0 {
		return ""
	}
	rest := rawPath[idx+len(marker):]
	if q := strings.IndexAny(rest, "?#"); q >= 0 {
		rest = rest[:q]
	}
	rest = strings.Trim(rest, "/")
	if rest == "" {
		return ""
	}
	return path.Clean(rest)
}

func (c *Client) fetchAPIRelease(ctx context.Context, manual bool) (GitHubRelease, error) {
	if err := c.apiCooldown(ctx); !manual && err != nil {
		return GitHubRelease{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint, nil)
	if err != nil {
		return GitHubRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if manual {
		req.Header.Set("Cache-Control", "no-cache")
	}
	req.Header.Set("User-Agent", c.userAgent)
	if c.githubToken != "" && c.endpoint == DefaultLatestReleaseURL {
		req.Header.Set("Authorization", "Bearer "+c.githubToken)
	}

	c.mu.Lock()
	etag := c.cachedETag
	cached := c.cachedAPIRel
	c.mu.Unlock()
	if etag != "" && cached != nil {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return GitHubRelease{}, fmt.Errorf("updater check request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusForbidden {
		return GitHubRelease{}, c.apiDenied(resp)
	}
	if resp.StatusCode == http.StatusNotModified && cached != nil {
		c.apiAccepted()
		return *cached, nil
	}
	if resp.StatusCode != http.StatusOK {
		return GitHubRelease{}, fmt.Errorf("updater check HTTP %d", resp.StatusCode)
	}

	var rel GitHubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return GitHubRelease{}, fmt.Errorf("decode github release: %w", err)
	}

	c.apiAccepted()
	if newETag := resp.Header.Get("ETag"); newETag != "" {
		cp := rel
		c.mu.Lock()
		c.cachedETag = newETag
		c.cachedAPIRel = &cp
		c.mu.Unlock()
	}
	return rel, nil
}

// SelectInstallerAsset picks the matching non-portable installer package for (goos, goarch, distro).
// Portable ZIP archives are NEVER selected (v0.1.0+ policy).
func SelectInstallerAsset(rel GitHubRelease, goos, goarch string, distro LinuxDistroFamily) model.UpdateInfo {
	info := model.UpdateInfo{
		TagName:      rel.TagName,
		Version:      NormalizeVersion(rel.TagName),
		ReleaseURL:   rel.HTMLURL,
		PublishedAt:  rel.PublishedAt,
		ReleaseNotes: rel.Body,
	}

	// Locate SHA256SUMS.txt first.
	for _, a := range rel.Assets {
		if strings.EqualFold(a.Name, "SHA256SUMS.txt") {
			info.ChecksumURL = a.BrowserDownloadURL
			break
		}
	}

	archAliases := archTokens(goarch)

	if goos == "windows" {
		info.PackageKind = "exe_installer"
		for _, a := range rel.Assets {
			low := strings.ToLower(a.Name)
			if strings.Contains(low, "portable") || strings.HasSuffix(low, ".zip") {
				continue // Never select portable ZIPs.
			}
			if !strings.Contains(low, "windows") {
				continue
			}
			if !matchesAny(low, archAliases) {
				continue
			}
			if strings.HasSuffix(low, ".exe") || strings.HasSuffix(low, ".msi") {
				info.AssetName = a.Name
				info.AssetURL = a.BrowserDownloadURL
				info.AssetSize = a.Size
				if strings.HasSuffix(low, ".msi") {
					info.PackageKind = "msi_installer"
				}
				return info
			}
		}
		return info
	}

	if goos == "linux" {
		if distro == DistroArch {
			info.PackageKind = "aur"
			if rel.Prerelease || strings.Contains(info.Version, "-") {
				// AUR helpers follow the stable package. Give the user the
				// matching release recipe, never execute it from the app.
				for _, a := range rel.Assets {
					if a.Name == "PKGBUILD" && a.BrowserDownloadURL == DefaultWebRepoURL+"/releases/download/v"+info.Version+"/PKGBUILD" {
						info.InstallHint = a.BrowserDownloadURL
					}
				}
				return info
			}
			info.InstallHint = "yay -S deziromenu-bin  # or paru -S deziromenu-bin"
			return info
		}
		wantExt := ".deb"
		info.PackageKind = "deb"
		if distro == DistroRPM {
			wantExt = ".rpm"
			info.PackageKind = "rpm"
		}
		for _, a := range rel.Assets {
			low := strings.ToLower(a.Name)
			if strings.Contains(low, "portable") {
				continue
			}
			if strings.HasSuffix(low, wantExt) && matchesAny(low, archAliases) {
				info.AssetName = a.Name
				info.AssetURL = a.BrowserDownloadURL
				info.AssetSize = a.Size
				if wantExt == ".deb" {
					info.InstallHint = "sudo apt install ./" + a.Name
				} else {
					info.InstallHint = "sudo dnf install ./" + a.Name
				}
				return info
			}
		}
	}
	return info
}

func archTokens(goarch string) []string {
	switch strings.ToLower(goarch) {
	case "amd64", "x86_64":
		return []string{"amd64", "x86_64"}
	case "arm64", "aarch64":
		return []string{"arm64", "aarch64"}
	default:
		return []string{strings.ToLower(goarch)}
	}
}

func matchesAny(s string, tokens []string) bool {
	for _, t := range tokens {
		if strings.Contains(s, t) {
			return true
		}
	}
	return false
}

// ParseSHA256Sums parses standard sha256sum format (`<hex>  <filename>`) into a map[filename]hex.
func ParseSHA256Sums(content string) map[string]string {
	out := make(map[string]string)
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		hash := strings.ToLower(fields[0])
		name := strings.TrimPrefix(fields[1], "*")
		if len(hash) == 64 {
			out[name] = hash
		}
	}
	return out
}

func (c *Client) fetchAllSHA256Sums(ctx context.Context, checksumURL string) (map[string]string, error) {
	if checksumURL == "" {
		return nil, errors.New("updater: release missing SHA256SUMS.txt")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, checksumURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch checksums: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch checksums HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return nil, err
	}
	return ParseSHA256Sums(string(raw)), nil
}

// FetchExpectedSHA256 downloads SHA256SUMS.txt and extracts the expected hash for assetName.
func (c *Client) FetchExpectedSHA256(ctx context.Context, checksumURL, assetName string) (string, error) {
	sums, err := c.fetchAllSHA256Sums(ctx, checksumURL)
	if err != nil {
		return "", err
	}
	want, ok := sums[assetName]
	if !ok {
		return "", fmt.Errorf("updater: %q not listed in SHA256SUMS.txt", assetName)
	}
	return want, nil
}

// DownloadAndVerify downloads the installer asset to destDir and strictly verifies its SHA-256 checksum.
// On mismatch or error, any partial/tampered file is immediately deleted.
func (c *Client) DownloadAndVerify(ctx context.Context, info *model.UpdateInfo, destDir string, onProgress func(pct int)) (string, error) {
	if info == nil || info.AssetURL == "" || info.AssetName == "" {
		return "", errors.New("updater: no downloadable installer asset for this platform")
	}
	expected := strings.ToLower(strings.TrimSpace(info.ExpectedSHA256))
	if expected == "" {
		var err error
		expected, err = c.FetchExpectedSHA256(ctx, info.ChecksumURL, info.AssetName)
		if err != nil {
			return "", err
		}
		info.ExpectedSHA256 = expected
	}
	if _, err := hex.DecodeString(expected); len(expected) != 2*sha256.Size || err != nil {
		return "", fmt.Errorf("updater: invalid expected sha256 %q", expected)
	}

	const maxInstallerSize = 512 << 20
	safeName := info.AssetName
	if !filepath.IsLocal(safeName) || safeName == "." || strings.ContainsAny(safeName, "/\\:\x00") || filepath.Base(safeName) != safeName {
		return "", errors.New("updater: invalid installer file name")
	}
	if info.AssetSize < 0 || info.AssetSize > maxInstallerSize {
		return "", errors.New("updater: invalid installer size")
	}
	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return "", fmt.Errorf("create update dir: %w", err)
	}
	targetPath := filepath.Join(destDir, safeName)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.AssetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.downloadClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("download installer: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download installer HTTP %d", resp.StatusCode)
	}

	total := info.AssetSize
	if total == 0 {
		total = resp.ContentLength
	}
	if total > maxInstallerSize || (resp.ContentLength >= 0 && total != resp.ContentLength) {
		return "", errors.New("updater: unexpected installer content length")
	}
	f, err := os.CreateTemp(destDir, ".installer-*.download")
	if err != nil {
		return "", err
	}
	tmpPath := f.Name()
	defer func() {
		if f != nil {
			_ = f.Close()
		}
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
	}()
	hasher := sha256.New()
	buf := make([]byte, 32*1024)
	var written int64
	lastPct := -1
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if written+int64(n) > maxInstallerSize || (total > 0 && written+int64(n) > total) {
				return "", errors.New("updater: installer exceeds advertised size")
			}
			chunk := buf[:n]
			if _, werr := f.Write(chunk); werr != nil {
				return "", werr
			}
			_, _ = hasher.Write(chunk)
			written += int64(n)
			if onProgress != nil && total > 0 {
				pct := int((written * 100) / total)
				pct = min(99, pct)
				if pct != lastPct {
					lastPct = pct
					onProgress(pct)
				}
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return "", rerr
		}
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}
	if written == 0 || (total > 0 && written != total) {
		return "", errors.New("updater: incomplete installer")
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	err = f.Close()
	f = nil
	if err != nil {
		return "", err
	}

	actual := hex.EncodeToString(hasher.Sum(nil))
	if actual != expected {
		return "", fmt.Errorf("updater: SHA-256 checksum mismatch for %s (got %s, want %s)", safeName, actual, expected)
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return "", err
	}
	tmpPath = ""
	if onProgress != nil {
		onProgress(100)
	}
	return targetPath, nil
}

// UpgradeHooks enforces Spec §17.1 & v0.1.5 safe upgrade ordering:
// 1. Re-verify installer SHA-256 on disk
// 2. StopWrites (optional) -> CommitCheckpoint -> StopEngine -> StopAllHelpers (terminating lingering siblings)
// 3. Launch verified installer detached
// 4. QuitSelf so deziromenu.exe exits immediately and unlocks its binary for overwrite
type UpgradeHooks struct {
	StopWrites       func(ctx context.Context) error
	CommitCheckpoint func(ctx context.Context) error
	StopEngine       func(ctx context.Context) error
	StopAllHelpers   func(ctx context.Context) error
	LaunchInstaller  func(ctx context.Context, installerPath string) error
	QuitSelf         func()
}

// VerifyFileSHA256 recomputes SHA-256 of path and verifies it matches expectedHex.
func VerifyFileSHA256(path, expectedHex string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	actual := hex.EncodeToString(h.Sum(nil))
	want := strings.ToLower(strings.TrimSpace(expectedHex))
	if actual != want {
		return fmt.Errorf("updater: pre-launch SHA-256 mismatch (got %s, want %s)", actual, want)
	}
	return nil
}

// PrepareAndLaunchUpgrade runs the Spec §17.1 safe upgrade pipeline in strict order:
// The default Windows launcher pins the file before hashing and verifies its
// Authenticode signature before any shutdown hook can interrupt the GUI.
func PrepareAndLaunchUpgrade(ctx context.Context, installerPath, expectedSHA256 string, hooks UpgradeHooks) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Custom launchers own their platform checks. The production path always
	// uses the native verifier and keeps the checked file open until launch.
	if hooks.LaunchInstaller == nil {
		absolute, err := filepath.Abs(installerPath)
		if err != nil {
			return err
		}
		installerPath = absolute
		release, err := verifyInstaller(installerPath, expectedSHA256)
		if err != nil {
			return err
		}
		defer release()
	} else if err := VerifyFileSHA256(installerPath, expectedSHA256); err != nil {
		return err
	}
	return launchVerified(ctx, installerPath, hooks)
}

func launchVerified(ctx context.Context, installerPath string, hooks UpgradeHooks) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if hooks.StopWrites != nil {
		if err := hooks.StopWrites(ctx); err != nil {
			return fmt.Errorf("upgrade stop writes failed: %w", err)
		}
	}
	if hooks.CommitCheckpoint != nil {
		if err := hooks.CommitCheckpoint(ctx); err != nil {
			return fmt.Errorf("upgrade checkpoint failed: %w", err)
		}
	}
	if hooks.StopEngine != nil {
		if err := hooks.StopEngine(ctx); err != nil {
			return fmt.Errorf("upgrade stop engine failed: %w", err)
		}
	}
	if hooks.StopAllHelpers != nil {
		if err := hooks.StopAllHelpers(ctx); err != nil {
			return fmt.Errorf("upgrade stop helpers failed: %w", err)
		}
	}
	var launchErr error
	if hooks.LaunchInstaller != nil {
		launchErr = hooks.LaunchInstaller(ctx, installerPath)
	} else {
		launchErr = defaultLaunchInstaller(installerPath)
	}
	if launchErr != nil {
		return launchErr
	}
	if hooks.QuitSelf != nil {
		hooks.QuitSelf()
	}
	return nil
}
