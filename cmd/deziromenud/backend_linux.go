package main

import (
	"github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/server"
	"github.com/qiyuanhuakai/deziromenu/internal/extractor"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
	"os"
	"path/filepath"
)

func retireSeekfsForUpgrade() int { return 2 }
func runSeekfsSession() int       { return 2 }
func openEngine(paths persistence.Paths, id string, owner model.OwnerMode, workerBin, _ string) (server.Engine, error) {
	cfg := extractor.DefaultPoolConfig()
	cfg.WorkerBinary = workerBin
	if workerBin == "" {
		if exe, err := os.Executable(); err == nil {
			p := filepath.Join(filepath.Dir(exe), "deziromenu-extractor")
			if info, err := os.Stat(p); err == nil && !info.IsDir() {
				cfg.WorkerBinary = p
			}
		}
	}
	cfg.AllowInProcessFallback = cfg.WorkerBinary == ""
	return core.Open(core.Options{InstanceID: id, OwnerMode: owner, StateDir: paths.EngineStateDir, IndexDir: paths.IndexCacheDir,
		ProtectedPaths: []string{paths.ConfigDir, paths.StateDir, paths.IconCacheDir, paths.RuntimeDir, paths.TempDir},
		Extractor:      core.NewExtractorPoolAdapterWithConfig(cfg)})
}
