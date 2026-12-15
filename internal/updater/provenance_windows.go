package updater

import (
	"context"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/sigstore/sigstore-go/pkg/bundle"
	"github.com/sigstore/sigstore-go/pkg/root"
	"github.com/sigstore/sigstore-go/pkg/verify"
)

// Public Sigstore instance, obtained separately via gh attestation trusted-root.
// Refresh on trust root rotation. Never load trust material from an update.
//
//go:embed sigstore-public-root.json
var sigstoreRoot []byte

// InstallRelease authenticates the official workflow before running any
// shutdown hook. No PATH tools, user certificates or unsigned fallback.
func (c *Client) InstallRelease(ctx context.Context, path string, info model.UpdateInfo, hooks UpgradeHooks) error {
	// Embedders with their own endpoint AND launcher own that platform's
	// trust policy. The built-in installer never takes this path.
	if hooks.LaunchInstaller != nil && c.endpoint != DefaultLatestReleaseURL {
		return PrepareAndLaunchUpgrade(ctx, path, info.ExpectedSHA256, hooks)
	}
	version := info.Version
	if !c.allows(version) || (info.TagName != "" && info.TagName != "v"+version) {
		return errors.New("invalid release version")
	}
	if cmp, err := CompareSemver(c.currentVersion, version); err != nil || cmp >= 0 {
		return errors.New("refusing outdated release")
	}
	name := "deziromenu-" + version + "-windows-" + runtime.GOARCH + "-setup.exe"
	if info.AssetName != name || filepath.Base(path) != name {
		return errors.New("unexpected installer name or architecture")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	url := DefaultWebRepoURL + "/releases/download/v" + version + "/deziromenu-" + version + ".sigstore.json"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", c.userAgent)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("download Sigstore provenance: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download Sigstore provenance: HTTP %d", resp.StatusCode)
	}
	const limit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return err
	}
	if len(data) > limit {
		return errors.New("oversized Sigstore bundle")
	}
	if err = verifyProvenance(data, version, name, info.ExpectedSHA256); err != nil {
		return fmt.Errorf("GitHub Actions provenance: %w", err)
	}
	_, release, err := pinInstaller(path, info.ExpectedSHA256)
	if err != nil {
		return err
	}
	defer release()
	if !c.allows(version) {
		return errors.New("release channel changed")
	}
	return launchVerified(ctx, path, hooks)
}

func verifyProvenance(data []byte, version, name, digest string) error {
	sum, err := hex.DecodeString(digest)
	if err != nil || len(sum) != 32 {
		return errors.New("invalid SHA-256")
	}
	var b bundle.Bundle
	if err = json.Unmarshal(data, &b); err != nil {
		return err
	}
	trust, err := root.NewTrustedRootFromJSON(sigstoreRoot)
	if err != nil {
		return err
	}
	v, err := verify.NewVerifier(trust, verify.WithTransparencyLog(1), verify.WithObserverTimestamps(1), verify.WithSignedCertificateTimestamps(1))
	if err != nil {
		return err
	}
	ref := "refs/tags/v" + version
	id, err := verify.NewShortCertificateIdentity("https://token.actions.githubusercontent.com", "", DefaultWebRepoURL+"/.github/workflows/ci.yml@"+ref, "")
	if err != nil {
		return err
	}
	result, err := v.Verify(&b, verify.NewPolicy(verify.WithArtifactDigest("sha256", sum), verify.WithCertificateIdentity(id)))
	if err != nil {
		return err
	}
	if result.Signature == nil || result.Signature.Certificate == nil || result.Statement == nil || result.Statement.PredicateType != "https://slsa.dev/provenance/v1" {
		return errors.New("missing signed SLSA provenance")
	}
	cert := result.Signature.Certificate
	if cert.SourceRepositoryURI != DefaultWebRepoURL || cert.SourceRepositoryRef != ref || cert.RunnerEnvironment != "github-hosted" || cert.BuildTrigger != "push" {
		return errors.New("unexpected release workflow claims")
	}
	for _, subject := range result.Statement.Subject {
		if subject.GetName() == name && strings.EqualFold(subject.GetDigest()["sha256"], digest) {
			return nil
		}
	}
	return errors.New("installer name and SHA-256 not attested together")
}
