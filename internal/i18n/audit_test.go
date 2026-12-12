package i18n_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
)

// TestRepoI18nKeysAndFormatVerbs walks every production .go file under internal/ and cmd/
// using go/ast and enforces that:
//  1. Every literal i18n key passed to i18n.T/Tf, loc.T/Tf, tr/trf exists and is non-empty in zh-CN, en, and eo.
//  2. Every Tf/trf call's argument count matches the printf format verb count in every locale
//     so `%!(EXTRA ...)` or `%!(MISSING)` can never ship in UI strings or toasts.
func TestRepoI18nKeysAndFormatVerbs(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("os.Getwd: %v", err)
	}
	repoRoot := wd
	for {
		if _, err := os.Stat(filepath.Join(repoRoot, "go.mod")); err == nil {
			break
		}
		parent := filepath.Dir(repoRoot)
		if parent == repoRoot {
			t.Fatalf("cannot locate repo root go.mod from %s", wd)
		}
		repoRoot = parent
	}

	fset := token.NewFileSet()
	checkedCalls := 0

	for _, subdir := range []string{"internal", "cmd"} {
		base := filepath.Join(repoRoot, subdir)
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				t.Errorf("parse %s: %v", path, err)
				return nil
			}
			relPath, _ := filepath.Rel(repoRoot, path)

			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				fnName, pkgIdent := resolveCallTarget(call.Fun)
				var (
					keyArgIdx   = -1
					isFormatted = false
				)
				switch fnName {
				case "T":
					if pkgIdent == "i18n" && len(call.Args) >= 2 {
						keyArgIdx = 1
					} else if pkgIdent != "i18n" && len(call.Args) == 1 {
						// Localizer.T("key")
						keyArgIdx = 0
					}
				case "Tf":
					if pkgIdent == "i18n" && len(call.Args) >= 2 {
						keyArgIdx = 1
						isFormatted = true
					} else if pkgIdent != "i18n" && len(call.Args) >= 1 {
						keyArgIdx = 0
						isFormatted = true
					}
				case "tr":
					if len(call.Args) >= 1 {
						keyArgIdx = 0
					}
				case "trf":
					if len(call.Args) >= 1 {
						keyArgIdx = 0
						isFormatted = true
					}
				}
				if keyArgIdx < 0 || keyArgIdx >= len(call.Args) {
					return true
				}
				lit, ok := call.Args[keyArgIdx].(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				key, err := strconv.Unquote(lit.Value)
				if err != nil || key == "" {
					return true
				}
				// Ignore non-dot strings if an unrelated helper named T() took a non-key literal.
				if !strings.Contains(key, ".") && pkgIdent != "i18n" && fnName != "tr" && fnName != "trf" {
					return true
				}

				checkedCalls++
				pos := fset.Position(call.Pos())
				for _, loc := range i18n.SupportedLocales() {
					if !i18n.HasKey(loc, key) {
						t.Errorf("%s:%d: missing i18n key %q in locale %q", relPath, pos.Line, key, loc)
						continue
					}
					if isFormatted && !call.Ellipsis.IsValid() {
						gotArgs := len(call.Args) - (keyArgIdx + 1)
						wantVerbs := countPrintfVerbs(i18n.T(loc, key))
						if gotArgs != wantVerbs {
							t.Errorf("%s:%d: i18n format mismatch for %q in %q: call passes %d arg(s), template %q has %d verb(s)",
								relPath, pos.Line, key, loc, gotArgs, i18n.T(loc, key), wantVerbs)
						}
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", base, err)
		}
	}

	if checkedCalls < 20 {
		t.Fatalf("AST i18n audit checked unexpectedly few calls (%d)", checkedCalls)
	}
	t.Logf("AST i18n audit verified %d call sites across internal/ and cmd/", checkedCalls)
}

func resolveCallTarget(fun ast.Expr) (fnName, pkgIdent string) {
	switch f := fun.(type) {
	case *ast.Ident:
		return f.Name, ""
	case *ast.SelectorExpr:
		if id, ok := f.X.(*ast.Ident); ok {
			return f.Sel.Name, id.Name
		}
		return f.Sel.Name, ""
	default:
		return "", ""
	}
}

// countPrintfVerbs counts printf formatting directives (excluding escaped "%%").
func countPrintfVerbs(format string) int {
	count := 0
	for i := 0; i < len(format); i++ {
		if format[i] != '%' {
			continue
		}
		if i+1 < len(format) && format[i+1] == '%' {
			i++ // Escaped literal %
			continue
		}
		// Advance past flags, width, precision, explicit arg index to verb letter.
		j := i + 1
		for j < len(format) {
			c := format[j]
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
				count++
				i = j
				break
			}
			j++
		}
	}
	return count
}
