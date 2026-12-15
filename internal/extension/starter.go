package extension

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

// CreateStarter writes a standalone, permission-free project to a new
// subdirectory. It never edits an installed plugin or installs a draft.
func CreateStarter(ctx context.Context, parent string) (string, error) {
	if !filepath.IsAbs(parent) || strings.Contains(strings.TrimPrefix(parent, filepath.VolumeName(parent)), ":") {
		return "", ErrPackage
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	dir, err := os.OpenRoot(parent)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	suffix := uuid.NewString()[:8]
	name := "deziromenu-plugin-" + suffix
	if err = dir.Mkdir(name, 0700); err != nil {
		return "", err
	}
	dst, err := dir.OpenRoot(name)
	if err != nil {
		return "", err
	}
	defer dst.Close()
	manifest := fmt.Sprintf(`id = "local.demo.%s"
name = "Hello Deziro"
version = "1.0.0"
api_version = 1
runtime = "moelua"
entry = "main.lua"

[[commands]]
id = "run"
title = "Hello Deziro"
kind = "action"
handler = "run"
aliases = ["demo"]

[[commands.args]]
name = "text"
type = "text"
`, suffix)
	for _, file := range []struct{ name, body string }{{"plugin.toml", manifest}, {"main.lua", ExampleCode + "\n"}} {
		f, e := dst.OpenFile(file.name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return "", e
		}
		_, e = io.WriteString(f, file.body)
		closeErr := f.Close()
		if e != nil {
			return "", e
		}
		if closeErr != nil {
			return "", closeErr
		}
	}
	return filepath.Join(parent, name), nil
}
