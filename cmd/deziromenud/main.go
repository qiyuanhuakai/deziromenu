package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"

	"runtime"
	"runtime/debug"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/server"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

func main() {
	// v0.1.6 steady-state memory discipline: lean idle GOGC=35 / GOMEMLIMIT=256MiB outside active
	// full scans (Engine temporarily raises limits during full scans and runs automatic 15s idle
	// GC + FreeOSMemory + TrimProcessWorkingSet to keep background Working Set minimal).
	if runtime.GOOS == "linux" && os.Getenv("GOGC") == "" {
		debug.SetGCPercent(35)
	}
	if runtime.GOOS == "linux" && os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(256 << 20)
	}
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 1 && args[0] == "retire-seekfs-for-upgrade" {
		return retireSeekfsForUpgrade()
	}
	if len(args) > 0 && args[0] == "seekfs-session" {
		if len(args) == 1 {
			return runSeekfsSession("")
		}
		if len(args) == 2 && args[1] != "" {
			return runSeekfsSession(args[1])
		}
		return 2
	}
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}

	fs := flag.NewFlagSet("deziromenud", flag.ContinueOnError)
	foreground := fs.Bool("foreground", true, "run engine daemon in foreground")
	ownerStr := fs.String("owner", string(model.OwnerModeDaemon), "engine ownership mode: daemon or gui")
	portableDir := fs.String("portable", "", "portable data directory override")
	ipcOverride := fs.String("ipc", "", "override user-private IPC address")
	workerBin := fs.String("extractor-bin", "", "optional path to deziromenu-extractor worker binary")
	seekfsPipe := fs.String("seekfs-pipe", "", "use an existing local seekfs service pipe (Windows)")
	showVersion := fs.Bool("version", false, "print version information and exit")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	_ = foreground

	if *showVersion {
		v := model.CurrentVersionInfo()
		fmt.Printf("%s %s (protocol v%d, backend=%s, %s/%s)\n",
			v.AppName, v.AppVersion, v.ProtocolVersion, v.BackendLabel(), v.Platform, v.Arch)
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

	eng, err := openEngine(paths, instanceID, ownerMode, *workerBin, *seekfsPipe)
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

	// The privileged SeekFS controller has its own version handoff. Only
	// the ordinary server reaches this path, including headless CLI owners.
	installation, release := platform.InstallationContext()
	defer release()
	ctx, stop := signal.NotifyContext(installation, os.Interrupt, syscall.SIGTERM)
	defer stop()

	fmt.Fprintf(os.Stderr, "deziromenud listening on %s (instance=%s owner=%s)\n",
		srv.Address(), instanceID, ownerMode)

	if err := srv.Serve(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "deziromenud: server error: %v\n", err)
		return 1
	}
	return 0
}
