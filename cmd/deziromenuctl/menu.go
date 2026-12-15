package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/menuapi"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

func cmdMenu(cfg cliConfig, namespace string, args []string) int {
	if len(args) == 0 {
		return menuFailure(cfg, command.ErrInvalid)
	}
	r := menuapi.Request{Method: namespace + "." + args[0]}
	args = args[1:]
	switch r.Method {
	case "plugins.list", "commands.list", "quicklinks.list", "snippets.list", "favorites.list":
	case "commands.invoke":
		if len(args) == 0 || !command.ValidID(args[0]) {
			return menuFailure(cfg, command.ErrInvalid)
		}
		r.Command.ID = args[0]
		args = args[1:]
	default:
		return menuFailure(cfg, command.ErrInvalid)
	}
	fs := flag.NewFlagSet(namespace, flag.ContinueOnError)
	fs.SetOutput(cfg.stderr)
	if r.Method == "commands.invoke" {
		data := fs.String("args-json", "{}", "argument object")
		fs.StringVar(&r.Command.Revision, "revision", "", "require this revision")
		if fs.Parse(args) != nil || len(*data) > 96<<10 || json.Unmarshal([]byte(*data), &r.Command.Args) != nil || r.Command.Args == nil {
			return menuFailure(cfg, command.ErrInvalid)
		}
	} else {
		fs.StringVar(&r.Query, "query", "", "filter metadata")
		fs.IntVar(&r.Limit, "limit", 50, "maximum number of results")
		fs.IntVar(&r.Offset, "offset", 0, "page offset")
		if fs.Parse(args) != nil {
			return ExitInvalidArgs
		}
	}
	if fs.NArg() != 0 {
		return menuFailure(cfg, command.ErrInvalid)
	}
	return runMenu(cfg, r)
}
func menuFailure(cfg cliConfig, err error) int {
	code := menuapi.Code(err)
	if cfg.jsonOut {
		_ = writeJSON(cfg.stderr, map[string]string{"error": code})
	} else {
		fmt.Fprintln(cfg.stderr, code)
	}
	switch code {
	case "INVALID_ARGUMENT":
		return ExitInvalidArgs
	case "MENU_UNAVAILABLE":
		return ExitBackendUnavailable
	}
	return ExitBackendError
}
func runMenu(cfg cliConfig, r menuapi.Request) int {
	if cfg.startMenu && cfg.noStart || r.Limit < 0 || r.Limit > 200 || r.Offset < 0 {
		return menuFailure(cfg, command.ErrInvalid)
	}
	paths, err := persistence.ResolvePaths(persistence.PathOptions{PortableDir: cfg.portableDir})
	if err != nil {
		return menuFailure(cfg, command.ErrInvalid)
	}
	ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout)
	defer cancel()
	r.Caller = command.CLI
	out, err := menuapi.Call(ctx, paths, r)
	// Only retry a failed dial, never replay a partially transmitted action.
	if errors.Is(err, menuapi.ErrUnavailable) && cfg.startMenu {
		if startMenu(cfg) != nil {
			return menuFailure(cfg, menuapi.ErrUnavailable)
		}
		deadline := time.Now().Add(8 * time.Second)
		for errors.Is(err, menuapi.ErrUnavailable) && time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				return menuFailure(cfg, ctx.Err())
			case <-time.After(80 * time.Millisecond):
			}
			out, err = menuapi.Call(ctx, paths, r)
		}
	}
	if err != nil {
		return menuFailure(cfg, err)
	}
	if cfg.jsonOut {
		return writeJSON(cfg.stdout, out)
	}
	for _, p := range out.Plugins {
		fmt.Fprintf(cfg.stdout, "%s\t%s\t%s\tenabled=%t\n", p.ID, p.Name, p.Version, p.Enabled)
	}
	for _, d := range out.Commands {
		fmt.Fprintf(cfg.stdout, "%s\t%s\n", d.ID, d.Title)
	}
	for _, d := range out.Apps {
		fmt.Fprintf(cfg.stdout, "%s\t%s\n", d.ID, d.Title)
	}
	if o := out.Outcome; o != nil {
		if o.Text != "" {
			fmt.Fprintln(cfg.stdout, o.Text)
		} else {
			fmt.Fprintln(cfg.stdout, o.Type)
		}
	}
	return ExitOK
}
func startMenu(cfg cliConfig) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	base := "deziromenu"
	if runtime.GOOS == "windows" {
		base += ".exe"
	}
	args := []string{"--background"}
	if cfg.portableDir != "" {
		args = append(args, "--portable-dir", cfg.portableDir)
	}
	cmd := exec.Command(filepath.Join(filepath.Dir(exe), base), args...)
	configureDetachedDaemonCmd(cmd)
	if err = cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
