//go:build ignore

// go run ./scripts/version.go -sync updates the static Arch recipes from model.AppVersion.
package main

import (
	"flag"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/release"
)

func main() {
	syncFiles := flag.Bool("sync", false, "refresh Arch packaging metadata")
	format := flag.String("format", "app", "app, linux, arch, pe or tag")
	check := flag.String("check", "", "require the canonical version")
	flag.Parse()
	v, err := release.Parse(model.AppVersion)
	if err != nil {
		panic(err)
	}
	if *check != "" && *check != v.Canonical {
		panic("version does not match model.AppVersion")
	}
	if *syncFiles {
		for _, name := range []string{"PKGBUILD", ".SRCINFO"} {
			path := "packaging/linux/aur/" + name
			buf, err := os.ReadFile(path)
			if err != nil {
				panic(err)
			}
			lines := strings.Split(string(buf), "\n")
			for i, s := range lines {
				switch {
				case strings.HasPrefix(s, "pkgver="):
					lines[i] = "pkgver=" + v.Arch()
				case strings.HasPrefix(s, "_appver="):
					lines[i] = "_appver=" + v.Canonical
				case strings.HasPrefix(s, "\tpkgver = "):
					lines[i] = "\tpkgver = " + v.Arch()
				case strings.HasPrefix(s, "\tsource = "):
					lines[i] = regexp.MustCompile(`(deziromenu-|tags/v)[^/ ]+\.tar\.gz`).ReplaceAllString(s, "${1}"+v.Canonical+".tar.gz")
				}
			}
			if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0644); err != nil {
				panic(err)
			}
		}
	}
	out := map[string]string{"app": v.Canonical, "linux": v.Linux(), "pe": v.PE(), "arch": v.Arch(), "tag": "v" + v.Canonical}[*format]
	if out == "" {
		panic("unknown format")
	}
	fmt.Println(out)
}
