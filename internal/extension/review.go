package extension

import (
	"context"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

// Inspect never runs the plugin. Only its metadata survives the review.
func Inspect(ctx context.Context, path string, dev bool, workers *worker.Supervisor) (Version, error) {
	p, err := Load(ctx, path, dev)
	if err != nil {
		return Version{}, err
	}
	v := Version{Manifest: p.Manifest, Source: p.source, Digest: p.Digest, Dev: p.dev}
	if !validVersion(v) {
		return Version{}, ErrManifest
	}
	if err = p.Validate(ctx, workers); err != nil {
		return Version{}, err
	}
	return v, nil
}

// Reopen and compare to the version displayed in the fixed host confirmation.
// Install operates on these exact bytes and also checks the expected old revision.
func (m *Manager) Accept(ctx context.Context, v Version, revision string) error {
	if v.User || !validVersion(v) {
		return ErrManifest
	}
	p, err := Load(ctx, v.Source, v.Dev)
	if err != nil {
		return err
	}
	if p.Digest != v.Digest || p.Manifest.ID != v.Manifest.ID {
		return command.ErrStale
	}
	return m.Install(ctx, p, revision)
}
