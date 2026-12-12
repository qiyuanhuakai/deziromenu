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
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// DefaultLatestReleaseURL targets the official DeziroMenu GitHub Releases API.
const DefaultLatestReleaseURL = "https://api.github.com/repos/qiyuanhuakai/deziromenu/releases/latest"

// LinuxDistroFamily identifies the preferred Linux installer format.
type LinuxDistroFamily string

const (
	DistroDebian LinuxDistroFamily = "deb"
	DistroRPM    LinuxDistroFamily = "rpm"
	DistroArch   LinuxDistroFamily = "aur"
	DistroOther  LinuxDistroFamily = "other"
)

// GitHubAsset represents one downloadable release asset from the GitHub API.
type GitHubAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// GitHubRelease represents the subset of GitHub Releases API payload used by Updater.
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
	EndpointURL    string
	CurrentVersion string
	OS             string
	Arch           string
	LinuxDistro    LinuxDistroFamily
	HTTPClient     *http.Client
	UserAgent      string
}

// Client checks GitHub Releases, downloads platform installers, verifies SHA-256,
// and executes Spec §17.1 safe upgrade hooks.
type Client struct {
	endpoint       string
	currentVersion string
	goos           string
	goarch         string
	linuxDistro    LinuxDistroFamily
	httpClient     *http.Client
	userAgent      string
}

// New creates a new updater Client.
func New(opts Options) *Client {
	ep := strings.TrimSpace(opts.EndpointURL)
	if ep == "" {
		ep = DefaultLatestReleaseURL
	}
	cur := strings.TrimSpace(opts.CurrentVersion)
	if cur == "" {
		cur = model.AppVersion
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
	hc := opts.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	ua := opts.UserAgent
	if ua == "" {
		ua = fmt.Sprintf("DeziroMenu/%s (%s; %s)", cur, goos, goarch)
	}
	return &Client{
		endpoint:       ep,
		currentVersion: cur,
		goos:           goos,
		goarch:         goarch,
		linuxDistro:    distro,
		httpClient:     hc,
		userAgent:      ua,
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

// Check queries GitHub Releases and returns (*model.UpdateInfo, true, nil) when a newer
// non-skipped version is available, or (nil, false, nil) when already up to date.
func (c *Client) Check(ctx context.Context, skippedVersion string) (*model.UpdateInfo, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.endpoint, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, false, fmt.Errorf("updater check request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("updater check HTTP %d", resp.StatusCode)
	}
	var rel GitHubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return nil, false, fmt.Errorf("decode github release: %w", err)
	}
	if rel.Draft {
		return nil, false, nil
	}

	latestVer := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v"), "V")
	cmp, err := CompareSemver(c.currentVersion, latestVer)
	if err != nil {
		return nil, false, err
	}
	if cmp >= 0 {
		return nil, false, nil
	}
	if skippedVersion != "" {
		skipClean := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(skippedVersion), "v"), "V")
		if skipClean == latestVer {
			return nil, false, nil
		}
	}

	info := SelectInstallerAsset(rel, c.goos, c.goarch, c.linuxDistro)
	info.Version = latestVer
	return &info, true, nil
}

// SelectInstallerAsset picks the matching non-portable installer package for (goos, goarch, distro).
// Portable ZIP archives are NEVER selected (v0.1.0 policy).
func SelectInstallerAsset(rel GitHubRelease, goos, goarch string, distro LinuxDistroFamily) model.UpdateInfo {
	info := model.UpdateInfo{
		TagName:      rel.TagName,
		Version:      strings.TrimPrefix(strings.TrimPrefix(rel.TagName, "v"), "V"),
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

// FetchExpectedSHA256 downloads SHA256SUMS.txt and extracts the expected hash for assetName.
func (c *Client) FetchExpectedSHA256(ctx context.Context, checksumURL, assetName string) (string, error) {
	if checksumURL == "" {
		return "", errors.New("updater: release missing SHA256SUMS.txt")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, checksumURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch checksums: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetch checksums HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return "", err
	}
	sums := ParseSHA256Sums(string(raw))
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
	if len(expected) != 64 {
		return "", fmt.Errorf("updater: invalid expected sha256 %q", expected)
	}

	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return "", fmt.Errorf("create update dir: %w", err)
	}
	// Sanitize filename to prevent path traversal from remote metadata.
	safeName := filepath.Base(info.AssetName)
	targetPath := filepath.Join(destDir, safeName)
	tmpPath := targetPath + ".download"

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, info.AssetURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("download installer: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download installer HTTP %d", resp.StatusCode)
	}

	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(tmpPath)
	}

	hasher := sha256.New()
	total := resp.ContentLength
	if total <= 0 {
		total = info.AssetSize
	}

	buf := make([]byte, 32*1024)
	var written int64
	lastPct := -1
	for {
		if err := ctx.Err(); err != nil {
			cleanup()
			return "", err
		}
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			if _, werr := f.Write(chunk); werr != nil {
				cleanup()
				return "", werr
			}
			_, _ = hasher.Write(chunk)
			written += int64(n)
			if onProgress != nil && total > 0 {
				pct := int((written * 100) / total)
				if pct > 100 {
					pct = 100
				}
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
			cleanup()
			return "", rerr
		}
	}

	if err := f.Sync(); err != nil {
		cleanup()
		return "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}

	actual := hex.EncodeToString(hasher.Sum(nil))
	if actual != expected {
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("updater: SHA-256 checksum mismatch for %s (got %s, want %s)", safeName, actual, expected)
	}

	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if onProgress != nil {
		onProgress(100)
	}
	return targetPath, nil
}

// UpgradeHooks enforces Spec §17.1 safe upgrade ordering:
// 1. Commit checkpoints and stop new writes
// 2. Stop running engine cleanly
// 3. Re-verify installer SHA-256 on disk
// 4. Launch verified installer binary/package
type UpgradeHooks struct {
	CommitCheckpoint func(ctx context.Context) error
	StopEngine       func(ctx context.Context) error
	LaunchInstaller  func(ctx context.Context, installerPath string) error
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

// PrepareAndLaunchUpgrade runs the Spec §17.1 safe upgrade pipeline in strict order.
func PrepareAndLaunchUpgrade(ctx context.Context, installerPath, expectedSHA256 string, hooks UpgradeHooks) error {
	if err := VerifyFileSHA256(installerPath, expectedSHA256); err != nil {
		return err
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
	if hooks.LaunchInstaller != nil {
		return hooks.LaunchInstaller(ctx, installerPath)
	}
	return defaultLaunchInstaller(installerPath)
}

func defaultLaunchInstaller(installerPath string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		if strings.HasSuffix(strings.ToLower(installerPath), ".msi") {
			cmd = exec.Command("msiexec", "/i", installerPath)
		} else {
			cmd = exec.Command(installerPath)
		}
	default:
		// On Linux, open with system package handler via xdg-open (never shell-interpolated).
		cmd = exec.Command("xdg-open", installerPath)
	}
	return cmd.Start()
}
