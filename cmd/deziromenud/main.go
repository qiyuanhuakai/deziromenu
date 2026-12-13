package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/core"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/ntfshelper"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/server"
	"github.com/qiyuanhuakai/deziromenu/internal/extractor"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

func main() {
	// v0.1.6 steady-state memory discipline: lean idle GOGC=35 / GOMEMLIMIT=256MiB outside active
	// full scans (Engine temporarily raises limits during full scans and runs automatic 15s idle
	// GC + FreeOSMemory + TrimProcessWorkingSet to keep background Working Set minimal).
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(35)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(256 << 20)
	}
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}

	fs := flag.NewFlagSet("deziromenud", flag.ContinueOnError)
	foreground := fs.Bool("foreground", true, "run engine daemon in foreground")
	ownerStr := fs.String("owner", string(model.OwnerModeDaemon), "engine ownership mode: daemon or gui")
	portableDir := fs.String("portable", "", "portable data directory override")
	ipcOverride := fs.String("ipc", "", "override user-private IPC address")
	workerBin := fs.String("extractor-bin", "", "optional path to deziromenu-extractor worker binary")
	ntfsPipe := fs.String("ntfs-pipe", ntfshelper.DefaultPipeName, "optional Windows NTFS metadata helper pipe address")
	showVersion := fs.Bool("version", false, "print version information and exit")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	_ = foreground

	if *showVersion {
		v := model.CurrentVersionInfo()
		fmt.Printf("%s %s (protocol v%d, index v%d, seekfs %s, fork %s, %s/%s)\n",
			v.AppName, v.AppVersion, v.ProtocolVersion, v.IndexFormatVersion,
			v.SeekfsBaseline, v.ForkVersion, v.Platform, v.Arch)
		return 0
	}

	ownerMode := model.OwnerMode(*ownerStr)
	if ownerMode != model.OwnerModeDaemon && ownerMode != model.OwnerModeGUI {
		fmt.Fprintf(os.Stderr, "deziromenud: invalid --owner %q (expected daemon or gui)\n", *ownerStr)
		return 2
	}

	paths, err := persistence.ResolvePaths(persistence.PathOptions{
		PortableDir: *portableDir,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "deziromenud: resolve paths failed: %v\n", err)
		return 1
	}
	if *ipcOverride != "" {
		paths.IPCAddress = *ipcOverride
	}
	if err := paths.EnsureAllDirs(); err != nil {
		fmt.Fprintf(os.Stderr, "deziromenud: create private directories failed: %v\n", err)
		return 1
	}

	instanceID := uuid.NewString()
	lockInfo := platform.InstanceLockInfo{
		InstanceID: instanceID,
		PID:        os.Getpid(),
		OwnerMode:  ownerMode,
		StartedAt:  time.Now().UTC(),
		IPCAddress: paths.IPCAddress,
	}
	instLock, existing, err := platform.AcquireInstanceLock(paths.EngineLockFile, lockInfo)
	if err != nil {
		if errors.Is(err, platform.ErrLockHeld) {
			if existing != nil {
				fmt.Fprintf(os.Stderr, "deziromenud: instance already running (instance_id=%s pid=%d owner=%s ipc=%s)\n",
					existing.InstanceID, existing.PID, existing.OwnerMode, existing.IPCAddress)
			} else {
				fmt.Fprintf(os.Stderr, "deziromenud: another engine instance already holds lock %s\n", paths.EngineLockFile)
			}
			return 0
		}
		fmt.Fprintf(os.Stderr, "deziromenud: acquire instance lock failed: %v\n", err)
		return 1
	}
	defer instLock.Release()

	// Configure real killable extractor worker pool (Spec TXT-003, TXT-004, §15.2).
	poolCfg := extractor.DefaultPoolConfig()
	if *workerBin != "" {
		poolCfg.WorkerBinary = *workerBin
	} else {
		poolCfg.WorkerBinary = findSiblingWorkerBinary()
	}
	poolCfg.AllowInProcessFallback = poolCfg.WorkerBinary == ""
	extractorAdapter := core.NewExtractorPoolAdapterWithConfig(poolCfg)

	var ntfsCli *ntfshelper.HelperClient
	if runtime.GOOS == "windows" {
		ntfsCli = ntfshelper.NewHelperClient(*ntfsPipe)
	}

	limits := model.DefaultResourceLimits()
	limits.FilenameCacheBytes = 4 << 20 // 4 MiB lean default filename query cache (v0.1.6)

	eng, err := core.Open(core.Options{
		InstanceID: instanceID,
		OwnerMode:  ownerMode,
		StateDir:   paths.EngineStateDir,
		IndexDir:   paths.IndexCacheDir,
		ProtectedPaths: []string{
			paths.ConfigDir,
			paths.StateDir,
			paths.EngineStateDir,
			paths.IndexCacheDir,
			paths.IconCacheDir,
			paths.RuntimeDir,
			paths.TempDir,
		},
		Extractor:        extractorAdapter,
		NTFSHelperClient: ntfsCli,
		Limits:           limits,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "deziromenud: open engine failed: %v\n", err)
		return 1
	}
	defer eng.Close()

	srv, err := server.New(server.Options{
		IPCAddress: paths.IPCAddress,
		Engine:     eng,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "deziromenud: start IPC server failed: %v\n", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Fprintf(os.Stderr, "deziromenud listening on %s (instance=%s owner=%s)\n",
		srv.Address(), instanceID, ownerMode)

	if err := srv.Serve(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "deziromenud: server error: %v\n", err)
		return 1
	}
	return 0
}

func findSiblingWorkerBinary() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	name := "deziromenu-extractor"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	candidate := filepath.Join(filepath.Dir(exe), name)
	if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
		return candidate
	}
	return ""
}
