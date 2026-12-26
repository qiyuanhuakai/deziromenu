package extension

import (
	"context"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

// Inspect never runs the plugin. Only its metadata survives the review.
func Inspect(ctx context.Context, path string, dev bool, workers *worker.Supervisor) (Version, error) {
	p, err := Load(ctx, path, dev)
	if err != nil {
		return Version{}, err
	}
	return inspectPackage(ctx, p, workers)
}
func inspectPackage(ctx context.Context, p *Package, workers *worker.Supervisor) (Version, error) {
	v := Version{Manifest: p.Manifest, Source: p.source, Digest: p.Digest, Dev: p.dev}
	if !validVersion(v) {
		return Version{}, ErrManifest
	}
	if err := p.Validate(ctx, workers); err != nil {
		return Version{}, err
	}
	return v, nil
}

// Reopen and compare to the version displayed in the fixed host confirmation.
// Install operates on these exact bytes and also checks the expected old revision.
func (m *Manager) Accept(ctx context.Context, v Version, revision string) error {
	p, err := reviewedPackage(ctx, v)
	if err != nil {
		return err
	}
	return m.Install(ctx, p, revision)
}

func reviewedPackage(ctx context.Context, v Version) (*Package, error) {
	if v.User || !validVersion(v) {
		return nil, ErrManifest
	}
	var p *Package
	var err error
	if key, ok := strings.CutPrefix(v.Source, builtinPrefix); ok && !v.Dev {
		p, err = loadBuiltin(ctx, key)
	} else {
		p, err = Load(ctx, v.Source, v.Dev)
	}
	if err != nil {
		return nil, err
	}
	if p.Digest != v.Digest || p.Manifest.ID != v.Manifest.ID {
		return nil, command.ErrStale
	}
	return p, nil
}
