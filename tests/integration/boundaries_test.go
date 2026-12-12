package integration_test

import (
	"bytes"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const modulePath = "github.com/qiyuanhuakai/deziromenu"

func repoRoot(t *testing.T) string {
	t.Helper()
	if wd, err := os.Getwd(); err == nil {
		dir := wd
		for {
			if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
				return dir
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				break
			}
			dir = parent
		}
	}
	_, file, _, ok := runtime.Caller(0)
	if ok {
		root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			return root
		}
	}
	t.Fatal("go.mod not found walking up from working directory or caller path")
	return ""
}

func collectImportsInDir(t *testing.T, dir string) map[string][]string {
	t.Helper()
	result := make(map[string][]string)
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return result
	}
	fset := token.NewFileSet()
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}
		f, parseErr := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if parseErr != nil {
			t.Errorf("failed to parse %s: %v", path, parseErr)
			return nil
		}
		var imps []string
		for _, imp := range f.Imports {
			imps = append(imps, strings.Trim(imp.Path.Value, `"`))
		}
		result[path] = imps
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return result
}

func assertNoForbiddenImports(t *testing.T, root, relDir string, forbiddenSubstrings []string) {
	t.Helper()
	absDir := filepath.Join(root, filepath.FromSlash(relDir))
	importsByFile := collectImportsInDir(t, absDir)
	if len(importsByFile) == 0 {
		t.Fatalf("expected Go source files in %s, found none", relDir)
	}
	for file, imps := range importsByFile {
		relFile, _ := filepath.Rel(root, file)
		for _, imp := range imps {
			low := strings.ToLower(imp)
			for _, forbid := range forbiddenSubstrings {
				if strings.Contains(low, strings.ToLower(forbid)) {
					t.Errorf("BOUNDARY VIOLATION: %s imports forbidden package %q (matches rule %q)",
						filepath.ToSlash(relFile), imp, forbid)
				}
			}
		}
	}
}

// TestArchitectureBoundaries enforces Spec §11.2 and §16 PORT-001 module dependency boundaries.
func TestArchitectureBoundaries(t *testing.T) {
	root := repoRoot(t)

	t.Run("appcore_no_ui_framework", func(t *testing.T) {
		assertNoForbiddenImports(t, root, "internal/appcore", []string{
			"github.com/egoist/mygo",
			"github.com/qiyuanhuakai/deziro-ui",
			modulePath + "/internal/ui",
		})
	})

	t.Run("ui_mygo_no_engine_or_protocol", func(t *testing.T) {
		assertNoForbiddenImports(t, root, "internal/ui/mygo", []string{
			modulePath + "/internal/engine",
			modulePath + "/internal/protocol",
			modulePath + "/internal/client",
			modulePath + "/internal/extractor",
		})
	})

	t.Run("engine_core_no_windows_service_win32_or_gtk", func(t *testing.T) {
		assertNoForbiddenImports(t, root, "internal/engine/core", []string{
			"golang.org/x/sys/windows",
			"github.com/egoist/mygo",
			"github.com/qiyuanhuakai/deziro-ui",
			modulePath + "/internal/ui",
			"gtk",
			"webkit",
			"webview",
		})
		// Also ensure engine/core contains no *_windows.go files (platform code belongs in internal/engine/platform).
		coreDir := filepath.Join(root, "internal", "engine", "core")
		_ = filepath.WalkDir(coreDir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(d.Name(), "_windows.go") && !strings.HasSuffix(d.Name(), "_test.go") {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("PORT-001 VIOLATION: Windows-specific file %s should live in internal/engine/platform, not internal/engine/core", filepath.ToSlash(rel))
			}
			return nil
		})
	})

	t.Run("engine_server_no_ui", func(t *testing.T) {
		assertNoForbiddenImports(t, root, "internal/engine/server", []string{
			"github.com/egoist/mygo",
			"github.com/qiyuanhuakai/deziro-ui",
			modulePath + "/internal/ui",
		})
	})

	t.Run("extractor_no_network_or_ui", func(t *testing.T) {
		assertNoForbiddenImports(t, root, "internal/extractor", []string{
			"net/http",
			"github.com/egoist/mygo",
			"github.com/qiyuanhuakai/deziro-ui",
			modulePath + "/internal/ui",
		})
	})

	t.Run("client_no_ui_or_engine_core", func(t *testing.T) {
		assertNoForbiddenImports(t, root, "internal/client", []string{
			"github.com/egoist/mygo",
			"github.com/qiyuanhuakai/deziro-ui",
			modulePath + "/internal/ui",
			modulePath + "/internal/engine/core",
			modulePath + "/internal/engine/server",
		})
	})
}

// TestNoWebViewDependencies verifies Spec §1.1 & AC-REL-03: built with -tags mygo_nowebview and zero WebView2/WebKitGTK deps.
func TestNoWebViewDependencies(t *testing.T) {
	root := repoRoot(t)

	cmd := exec.Command("go", "list", "-tags", "mygo_nowebview", "-deps", "./...")
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go list -tags mygo_nowebview -deps ./... failed: %v\nstderr:\n%s", err, stderr.String())
	}

	forbidden := []string{"webview2", "go-webview", "webkit2gtk", "webkitgtk", "go-webkit"}
	lines := strings.Split(stdout.String(), "\n")
	for _, line := range lines {
		pkg := strings.TrimSpace(line)
		if pkg == "" {
			continue
		}
		low := strings.ToLower(pkg)
		for _, f := range forbidden {
			if strings.Contains(low, f) {
				t.Errorf("AC-REL-03 VIOLATION: WebView dependency %q pulled into build with -tags mygo_nowebview", pkg)
			}
		}
	}

	// Verify all expected binaries build with -tags mygo_nowebview on host OS.
	tmpBinDir := t.TempDir()
	binaries := []string{
		"./cmd/deziromenu",
		"./cmd/deziromenud",
		"./cmd/deziromenuctl",
		"./cmd/deziromenu-extractor",
		"./cmd/deziromenu-ntfs-helper",
	}
	for _, pkg := range binaries {
		pkgDir := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(pkg, "./")))
		if _, err := os.Stat(pkgDir); os.IsNotExist(err) {
			t.Errorf("expected binary package %s does not exist", pkg)
			continue
		}
		outPath := filepath.Join(tmpBinDir, filepath.Base(pkg))
		if runtime.GOOS == "windows" {
			outPath += ".exe"
		}
		buildCmd := exec.Command("go", "build", "-tags", "mygo_nowebview", "-o", outPath, pkg)
		buildCmd.Dir = root
		out, err := buildCmd.CombinedOutput()
		if err != nil {
			t.Errorf("build %s with -tags mygo_nowebview failed: %v\n%s", pkg, err, string(out))
		}
	}
}

// TestLinuxCrossCompile verifies PORT-001..005 & AC-REL-03: headless binaries and all pure-Go packages cross-compile cleanly for linux/amd64.
func TestLinuxCrossCompile(t *testing.T) {
	root := repoRoot(t)
	linuxEnv := append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0")

	headlessCmds := []string{
		"./cmd/deziromenud",
		"./cmd/deziromenuctl",
		"./cmd/deziromenu-extractor",
		"./cmd/deziromenu-ntfs-helper",
	}
	tmpBinDir := t.TempDir()
	for _, pkg := range headlessCmds {
		outPath := filepath.Join(tmpBinDir, filepath.Base(pkg))
		cmd := exec.Command("go", "build", "-tags", "mygo_nowebview", "-o", outPath, pkg)
		cmd.Dir = root
		cmd.Env = linuxEnv
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Errorf("GOOS=linux GOARCH=amd64 go build %s failed: %v\n%s", pkg, err, string(out))
		}
	}

	// Verify headless binaries do NOT pull in MyGo or deziro-ui on Linux (AC-REL-03).
	for _, pkg := range headlessCmds {
		cmd := exec.Command("go", "list", "-tags", "mygo_nowebview", "-deps", pkg)
		cmd.Dir = root
		cmd.Env = linuxEnv
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Errorf("GOOS=linux go list -deps %s failed: %v\n%s", pkg, err, string(out))
			continue
		}
		for _, line := range strings.Split(string(out), "\n") {
			dep := strings.TrimSpace(line)
			if strings.Contains(dep, "github.com/egoist/mygo") || strings.Contains(dep, "github.com/qiyuanhuakai/deziro-ui") || strings.Contains(dep, "golang.org/x/sys/windows") {
				t.Errorf("PORT-001/AC-REL-03 VIOLATION: Linux headless binary %s depends on %q", pkg, dep)
			}
		}
	}

	// Vet all pure-Go / non-CGO internal packages under GOOS=linux GOARCH=amd64.
	linuxPkgs := []string{
		"./internal/model/...",
		"./internal/protocol/...",
		"./internal/query/...",
		"./internal/persistence/...",
		"./internal/extractor/...",
		"./internal/engine/...",
		"./internal/client/...",
		"./internal/appcore/...",
		"./internal/desktop/...",
		"./cmd/deziromenud/...",
		"./cmd/deziromenuctl/...",
		"./cmd/deziromenu-extractor/...",
	}
	args := append([]string{"vet", "-tags", "mygo_nowebview"}, linuxPkgs...)
	vetCmd := exec.Command("go", args...)
	vetCmd.Dir = root
	vetCmd.Env = linuxEnv
	if out, err := vetCmd.CombinedOutput(); err != nil {
		t.Errorf("GOOS=linux GOARCH=amd64 go vet failed: %v\n%s", err, string(out))
	}

	// Verify Linux platform layer actually implements mmap and real file locking (PORT-004).
	platformDir := filepath.Join(root, "internal", "engine", "platform")
	if entries, err := os.ReadDir(platformDir); err == nil {
		var sawMmap, sawLock bool
		for _, e := range entries {
			if !strings.HasSuffix(e.Name(), "_linux.go") {
				continue
			}
			b, rerr := os.ReadFile(filepath.Join(platformDir, e.Name()))
			if rerr != nil {
				continue
			}
			src := string(b)
			if strings.Contains(src, "Mmap(") || strings.Contains(src, "unix.Mmap") || strings.Contains(src, "syscall.Mmap") {
				sawMmap = true
			}
			if strings.Contains(src, "Flock(") || strings.Contains(src, "FcntlFlock(") {
				sawLock = true
			}
		}
		if !sawMmap {
			t.Errorf("PORT-004 VIOLATION: no real Linux Mmap call found in internal/engine/platform/*_linux.go")
		}
		if !sawLock {
			t.Errorf("PORT-004 VIOLATION: no real Linux Flock/FcntlFlock call found in internal/engine/platform/*_linux.go")
		}
	}
}

// TestMultiArchCrossCompile verifies v0.1.0 multi-arch release targets:
// windows/amd64, windows/arm64, linux/amd64, and linux/arm64 with -tags mygo_nowebview.
func TestMultiArchCrossCompile(t *testing.T) {
	root := repoRoot(t)
	tmpBinDir := t.TempDir()

	targets := []struct {
		goos   string
		goarch string
		pkgs   []string
	}{
		{
			goos:   "windows",
			goarch: "amd64",
			pkgs:   []string{"./cmd/deziromenu", "./cmd/deziromenud", "./cmd/deziromenuctl", "./cmd/deziromenu-extractor", "./cmd/deziromenu-ntfs-helper"},
		},
		{
			goos:   "windows",
			goarch: "arm64",
			pkgs:   []string{"./cmd/deziromenu", "./cmd/deziromenud", "./cmd/deziromenuctl", "./cmd/deziromenu-extractor", "./cmd/deziromenu-ntfs-helper"},
		},
		{
			goos:   "linux",
			goarch: "amd64",
			pkgs:   []string{"./cmd/deziromenud", "./cmd/deziromenuctl", "./cmd/deziromenu-extractor", "./cmd/deziromenu-ntfs-helper"},
		},
		{
			goos:   "linux",
			goarch: "arm64",
			pkgs:   []string{"./cmd/deziromenud", "./cmd/deziromenuctl", "./cmd/deziromenu-extractor", "./cmd/deziromenu-ntfs-helper"},
		},
	}

	for _, tc := range targets {
		tc := tc
		t.Run(tc.goos+"_"+tc.goarch, func(t *testing.T) {
			env := append(os.Environ(), "GOOS="+tc.goos, "GOARCH="+tc.goarch, "CGO_ENABLED=0")
			outSub := filepath.Join(tmpBinDir, tc.goos+"_"+tc.goarch)
			if err := os.MkdirAll(outSub, 0o755); err != nil {
				t.Fatal(err)
			}
			for _, pkg := range tc.pkgs {
				outPath := filepath.Join(outSub, filepath.Base(pkg))
				if tc.goos == "windows" {
					outPath += ".exe"
				}
				cmd := exec.Command("go", "build", "-tags", "mygo_nowebview", "-o", outPath, pkg)
				cmd.Dir = root
				cmd.Env = env
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Errorf("build %s/%s %s failed: %v\n%s", tc.goos, tc.goarch, pkg, err, string(out))
				}
			}
		})
	}
}
