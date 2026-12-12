package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/ntfshelper"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) > 0 && args[0] == "serve" {
		args = args[1:]
	}

	fs := flag.NewFlagSet("deziromenu-ntfs-helper", flag.ContinueOnError)
	foreground := fs.Bool("foreground", true, "run NTFS metadata helper in foreground")
	pipeName := fs.String("pipe", ntfshelper.DefaultPipeName, "Windows Named Pipe address")
	frnCap := fs.Int("frn-cache-cap", ntfshelper.DefaultFRNCacheCapacity, "bounded FRN/ancestor cache entry limit")
	selfTest := fs.Bool("self-test", false, "verify helper capabilities, elevation state, and exit")
	showVersion := fs.Bool("version", false, "print version information and exit")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	_ = foreground

	if *showVersion {
		v := model.CurrentVersionInfo()
		fmt.Printf("%s-ntfs-helper %s (helper-protocol v%d, %s/%s, elevated=%v)\n",
			v.AppName, v.AppVersion, ntfshelper.HelperProtocolVersion, runtime.GOOS, runtime.GOARCH, ntfshelper.IsCurrentProcessElevated())
		return 0
	}

	if *selfTest {
		elevated := ntfshelper.IsCurrentProcessElevated()
		fmt.Printf("metadata_only=true protocol_v=%d platform=%s elevated=%v frn_cache_cap=%d pipe=%s\n",
			ntfshelper.HelperProtocolVersion, runtime.GOOS, elevated, *frnCap, *pipeName)
		if runtime.GOOS != "windows" {
			fmt.Fprintln(os.Stderr, "deziromenu-ntfs-helper: Windows-only component (gracefully inactive on non-Windows)")
			return 0
		}
		if !elevated {
			fmt.Fprintln(os.Stderr, "deziromenu-ntfs-helper: running unprivileged; raw NTFS MFT/USN reads require elevation, engine will fall back to ordinary directory walk")
		}
		return 0
	}

	if runtime.GOOS != "windows" {
		fmt.Fprintf(os.Stderr, "deziromenu-ntfs-helper: %v\n", ntfshelper.ErrUnsupportedPlatform)
		return 1
	}

	srv, err := ntfshelper.NewHelperServer(ntfshelper.ServerOptions{
		PipeName:         *pipeName,
		FRNCacheCapacity: *frnCap,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "deziromenu-ntfs-helper: listen failed: %v\n", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st := srv.StatusSnapshot()
	fmt.Fprintf(os.Stderr, "deziromenu-ntfs-helper listening on %s (elevated=%v frn_cache_cap=%d started=%s)\n",
		*pipeName, st.Elevated, st.FRNCacheCapacity, time.Now().UTC().Format(time.RFC3339))

	if err := srv.Serve(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "deziromenu-ntfs-helper: serve error: %v\n", err)
		return 1
	}
	return 0
}
