//go:build ignore

// stage_guides installs the same small, explicit set of documentation and
// inert examples on each platform. Never glob a developer's working directory.
package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

func must(e error) {
	if e != nil {
		panic(e)
	}
}
func main() {
	if len(os.Args) != 2 {
		panic("usage: go run ./scripts/stage_guides.go <destination>")
	}
	dest := os.Args[1]
	b, e := os.ReadFile("packaging/guides.list")
	must(e)
	allowed := regexp.MustCompile("^[a-zA-Z0-9_-]+(/[a-zA-Z0-9_-]+)*[.](md|toml|lua|json)$")
	dirs := map[string]bool{}
	var add, remove bytes.Buffer
	for _, name := range strings.Fields(string(b)) {
		if !allowed.MatchString(name) {
			panic(name)
		}
		f := filepath.Join("docs", name)
		src, e := os.Lstat(f)
		must(e)
		if !src.Mode().IsRegular() || src.Size() > 512<<10 {
			panic(f)
		}
		target := filepath.Join(dest, f)
		must(os.MkdirAll(filepath.Dir(target), 0755))
		data, e := os.ReadFile(f)
		must(e)
		must(os.WriteFile(target, data, 0644))
		if filepath.Separator == '\\' {
			d := filepath.Dir(f)
			for p := d; p != "."; p = filepath.Dir(p) {
				dirs[p] = true
			}
			fmt.Fprintf(&add, "SetOutPath \"$INSTDIR\\%s\"\nFile \"${STAGE_DIR}\\%s\"\n", d, f)
			fmt.Fprintf(&remove, "Delete \"$INSTDIR\\%s\"\n", f)
		}
	}
	if len(dirs) == 0 {
		return
	}
	list := []string{}
	for d := range dirs {
		list = append(list, d)
	}
	slices.Sort(list)
	slices.Reverse(list)
	for _, d := range list {
		fmt.Fprintf(&remove, "RMDir \"$INSTDIR\\%s\"\n", d)
	}
	add.WriteString("SetOutPath \"$INSTDIR\"\n")
	must(os.WriteFile(filepath.Join(dest, "install-guides.nsh"), add.Bytes(), 0644))
	must(os.WriteFile(filepath.Join(dest, "remove-guides.nsh"), remove.Bytes(), 0644))
}
