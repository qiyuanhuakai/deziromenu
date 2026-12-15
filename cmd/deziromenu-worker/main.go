// deziromenu-worker handles a single job on private pipes. No IPC listener,
// index discovery, settings writes or elevation in this process.
package main

import (
	"fmt"
	"github.com/qiyuanhuakai/deziromenu/internal/extension/lua"
	"github.com/qiyuanhuakai/deziromenu/internal/gittool"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/preview"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
	"os"
)

func main() {
	if len(os.Args) != 2 {
		os.Exit(2)
	}
	switch os.Args[1] {
	case "--version":
		fmt.Println(model.AppName, model.AppVersion)
	case "preview":
		if worker.Serve(os.Stdin, os.Stdout, preview.Run) != nil {
			os.Exit(1)
		}
	case worker.GitVersionMethod:
		if worker.Serve(os.Stdin, os.Stdout, gittool.Run) != nil {
			os.Exit(1)
		}
	case "lua":
		if worker.Serve(os.Stdin, os.Stdout, lua.Run) != nil {
			os.Exit(1)
		}
	default:
		os.Exit(2)
	}
}
