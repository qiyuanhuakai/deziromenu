package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

func cmdPlugins(cfg cliConfig, args []string) int {
	if len(args) >= 1 {
		switch args[0] {
		case "schema":
			if len(args) != 1 {
				break
			}
			return writeJSON(cfg.stdout, extension.Schema())
		case "list":
			return cmdMenu(cfg, "plugins", args)
		case "invoke":
			if len(args) > 1 && strings.HasPrefix(args[1], "plugin.") {
				return cmdMenu(cfg, "commands", args)
			}
		case "validate":
			if len(args) != 2 {
				break
			}
			p, err := filepath.Abs(args[1])
			if err != nil {
				break
			}
			ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout)
			defer cancel()
			workers := worker.New("")
			defer workers.Close()
			v, e := extension.Inspect(ctx, p, false, workers)
			if e != nil {
				if strings.HasPrefix(e.Error(), "LUA_SYNTAX") {
					e = errors.New("LUA_SYNTAX")
				}
				return menuFailure(cfg, e)
			}
			return emitResult(cfg, map[string]any{"valid": true, "id": v.Manifest.ID, "version": v.Manifest.Version, "api_version": v.Manifest.API, "sha256": v.Digest, "permissions": v.Manifest.PermissionNames()}, fmt.Sprintf("%s\t%s\t%s", v.Manifest.ID, v.Manifest.Version, v.Digest))
		}
	}
	return menuFailure(cfg, command.ErrInvalid)
}
