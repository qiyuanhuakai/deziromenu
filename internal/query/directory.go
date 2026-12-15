package query

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// ResolveDirectory handles the invoker's cwd, including a forwarded second
// instance. A native path is never URL-decoded or passed through the DSL.
func ResolveDirectory(raw, cwd string) (string, error) {
	invalid := errors.New("invalid local directory")
	if raw == "" || !utf8.ValidString(raw) || strings.ContainsRune(raw, 0) {
		return "", invalid
	}
	if strings.HasPrefix(strings.ToLower(raw), "file:") {
		u, err := url.Parse(raw)
		if err != nil || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Host != "" && !strings.EqualFold(u.Host, "localhost") || !strings.HasPrefix(u.Path, "/") || strings.HasPrefix(u.Path, "//") || strings.ContainsRune(u.Path, 0) || !utf8.ValidString(u.Path) {
			return "", invalid
		}
		raw = filepath.FromSlash(u.Path)
		if runtime.GOOS == "windows" {
			raw = strings.TrimPrefix(raw, `\`)
			if !filepath.IsAbs(raw) {
				return "", invalid
			}
		}
	}
	if !filepath.IsAbs(raw) {
		if filepath.VolumeName(raw) != "" {
			return "", invalid
		}
		if cwd == "" {
			var err error
			cwd, err = os.Getwd()
			if err != nil {
				return "", err
			}
		}
		if !filepath.IsAbs(cwd) {
			return "", invalid
		}
		raw = filepath.Join(cwd, raw)
	}
	return filepath.Clean(raw), nil
}

// WithinDirectory intersects disjunctive in: clauses with the explicit
// directory. Appending them as additional alternatives would broaden a query.
func WithinDirectory(ast model.QueryAST, dir string) (model.QueryAST, error) {
	if !filepath.IsAbs(dir) {
		return ast, errors.New("invalid directory")
	}
	cs := runtime.GOOS != "windows"
	dirs := []string{dir}
	if len(ast.Filters.InPaths) > 0 {
		dirs = nil
		for _, p := range ast.Filters.InPaths {
			if !filepath.IsAbs(p) {
				continue
			}
			p = filepath.Clean(p)
			switch {
			case pathUnderPrefix(dir, p, cs):
				dirs = []string{dir}
			case pathUnderPrefix(p, dir, cs):
				dirs = appendUniqueString(dirs, p)
			}
		}
		if len(dirs) == 0 {
			return ast, errors.New("disjoint locations")
		}
	}
	ast.Filters.InPaths = dirs
	return ast, nil
}
