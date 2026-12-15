package persistence

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// PathOptions configures OS-specific directory resolution (injectable for deterministic cross-OS tests).
type PathOptions struct {
	OS          string
	PortableDir string
	Env         func(string) string
	HomeDir     string
	Username    string
	UID         int
}

// Paths holds all resolved user-private directories and well-known file paths (Spec §14.2).
type Paths struct {
	ConfigDir        string
	StateDir         string
	EngineStateDir   string
	IndexCacheDir    string
	IconCacheDir     string
	RuntimeDir       string
	TempDir          string
	ConfigFile       string
	AppsStateFile    string
	HistoryStateFile string
	IPCAddress       string
	// PortableID is an opaque Windows namespace shared by the GUI and
	// its private NTFS controller. Overriding IPCAddress must not change it.
	PortableID       string
	InstanceLockFile string
	EngineLockFile   string
}

// ResolvePaths computes DeziroMenu storage paths for Windows (%LOCALAPPDATA%\DeziroMenu)
// and Linux (XDG Base Directory spec under deziro-menu) per Spec §14.2.
func ResolvePaths(opts PathOptions) (Paths, error) {
	goos := opts.OS
	if goos == "" {
		goos = runtime.GOOS
	}
	getenv := opts.Env
	if getenv == nil {
		getenv = os.Getenv
	}
	home := opts.HomeDir
	if home == "" {
		if h, err := os.UserHomeDir(); err == nil {
			home = h
		}
	}

	var p Paths
	if opts.PortableDir != "" {
		base := filepath.Clean(opts.PortableDir)
		if goos == runtime.GOOS {
			full, err := filepath.Abs(base)
			if err != nil {
				return Paths{}, err
			}
			base = full
		}
		p.ConfigDir = filepath.Join(base, "config")
		p.StateDir = filepath.Join(base, "state")
		p.EngineStateDir = filepath.Join(base, "engine-state")
		p.IndexCacheDir = filepath.Join(base, "index")
		p.IconCacheDir = filepath.Join(base, "icons")
		p.TempDir = filepath.Join(base, "tmp")
		if goos == "windows" {
			p.RuntimeDir = filepath.Join(base, "run")
			// Isolate each portable profile, including its sources and MCP approvals.
			key := sha256.Sum256([]byte(strings.ToLower(base)))
			p.PortableID = fmt.Sprintf("%x", key[:10])
			p.IPCAddress = windowsPipeName(opts.Username, getenv) + "-" + p.PortableID
		} else {
			p.RuntimeDir = filepath.Join(base, "run")
			p.IPCAddress = filepath.Join(p.RuntimeDir, "deziromenud.sock")
		}
		fillDerivedFiles(&p)
		return p, nil
	}

	switch goos {
	case "windows":
		localAppData := strings.TrimSpace(getenv("LOCALAPPDATA"))
		if localAppData == "" {
			if home == "" {
				return Paths{}, fmt.Errorf("cannot resolve Windows LOCALAPPDATA or home directory")
			}
			localAppData = filepath.Join(home, "AppData", "Local")
		}
		base := filepath.Join(localAppData, model.WindowsDataDirName)
		p.ConfigDir = filepath.Join(base, "config")
		p.StateDir = filepath.Join(base, "state")
		p.EngineStateDir = filepath.Join(base, "engine-state")
		p.IndexCacheDir = filepath.Join(base, "index")
		p.IconCacheDir = filepath.Join(base, "icons")
		p.RuntimeDir = filepath.Join(base, "run")
		p.TempDir = filepath.Join(base, "tmp")
		p.IPCAddress = windowsPipeName(opts.Username, getenv)

	default:
		// Linux / XDG Base Directory Specification (Spec §14.2).
		if home == "" {
			return Paths{}, fmt.Errorf("cannot resolve user home directory for XDG paths")
		}
		xdgConfig := strings.TrimSpace(getenv("XDG_CONFIG_HOME"))
		if xdgConfig == "" {
			xdgConfig = filepath.Join(home, ".config")
		}
		xdgState := strings.TrimSpace(getenv("XDG_STATE_HOME"))
		if xdgState == "" {
			xdgState = filepath.Join(home, ".local", "state")
		}
		xdgCache := strings.TrimSpace(getenv("XDG_CACHE_HOME"))
		if xdgCache == "" {
			xdgCache = filepath.Join(home, ".cache")
		}
		xdgRuntime := strings.TrimSpace(getenv("XDG_RUNTIME_DIR"))

		p.ConfigDir = filepath.Join(xdgConfig, model.LinuxXDGDirName)
		p.StateDir = filepath.Join(xdgState, model.LinuxXDGDirName)
		p.EngineStateDir = filepath.Join(p.StateDir, "engine")
		p.IndexCacheDir = filepath.Join(xdgCache, model.LinuxXDGDirName, "index")
		p.IconCacheDir = filepath.Join(xdgCache, model.LinuxXDGDirName, "icons")
		p.TempDir = filepath.Join(xdgCache, model.LinuxXDGDirName, "tmp")

		if xdgRuntime != "" {
			p.RuntimeDir = filepath.Join(xdgRuntime, model.LinuxXDGDirName)
		} else {
			// Safe user-private fallback inside user state directory (0700).
			// NEVER fall back to a world-writable shared /tmp fixed socket (Spec §14.2).
			p.RuntimeDir = filepath.Join(p.StateDir, "run")
		}
		p.IPCAddress = filepath.Join(p.RuntimeDir, "deziromenud.sock")
	}

	fillDerivedFiles(&p)
	return p, nil
}

func fillDerivedFiles(p *Paths) {
	p.ConfigFile = filepath.Join(p.ConfigDir, "config.toml")
	p.AppsStateFile = filepath.Join(p.StateDir, "apps_state.json")
	p.HistoryStateFile = filepath.Join(p.StateDir, "history_state.json")
	p.InstanceLockFile = filepath.Join(p.RuntimeDir, "deziromenu.lock")
	p.EngineLockFile = filepath.Join(p.RuntimeDir, "deziromenud.lock")
}

func windowsPipeName(username string, getenv func(string) string) string {
	u := strings.TrimSpace(username)
	if u == "" {
		u = strings.TrimSpace(getenv("USERNAME"))
	}
	if u == "" {
		u = "user"
	}
	// Sanitize to safe pipe characters.
	var sb strings.Builder
	for _, r := range u {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			sb.WriteRune(r)
		} else {
			sb.WriteByte('_')
		}
	}
	return `\\.\pipe\DeziroMenu-v1-` + sb.String()
}

// EnsurePrivateDir creates dir with 0700 permissions and validates that it is not a symlink
// and has no group/other permissions on Unix platforms.
func EnsurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create private dir %q: %w", dir, err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("stat private dir %q: %w", dir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("private dir %q must not be a symlink", dir)
	}
	if !info.IsDir() {
		return fmt.Errorf("private path %q is not a directory", dir)
	}
	if runtime.GOOS != "windows" {
		if info.Mode().Perm()&0o077 != 0 {
			if err := os.Chmod(dir, 0o700); err != nil {
				return fmt.Errorf("restrict permissions on private dir %q: %w", dir, err)
			}
		}
	}
	return nil
}

// EnsureAllDirs creates all user-private directories defined in Paths.
func (p Paths) EnsureAllDirs() error {
	for _, d := range []string{
		p.ConfigDir,
		p.StateDir,
		p.EngineStateDir,
		p.IndexCacheDir,
		p.IconCacheDir,
		p.RuntimeDir,
		p.TempDir,
	} {
		if d == "" {
			continue
		}
		if err := EnsurePrivateDir(d); err != nil {
			return err
		}
	}
	return nil
}
