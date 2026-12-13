//go:build linux

package platform

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// Linux filesystem magic numbers for virtual/pseudo and network filesystems.
const (
	fsMagicProc       = 0x9fa0
	fsMagicSysfs      = 0x62656572
	fsMagicDevTmpfs   = 0x01021994 // tmpfs; distinguished by path prefix /dev
	fsMagicDebugfs    = 0x64626720
	fsMagicTracefs    = 0x74726163
	fsMagicSecurityfs = 0x73636673
	fsMagicCgroup     = 0x27e0eb
	fsMagicCgroup2    = 0x63677270
	fsMagicDevpts     = 0x1cd1
	fsMagicNFS        = 0x6969
	fsMagicSMB        = 0x517b
	fsMagicCIFS       = 0xff534d42
	fsMagicSMB2       = 0xfe534d42
	fsMagicExt4       = 0xef53
	fsMagicBtrfs      = 0x9123683e
	fsMagicXFS        = 0x58465342
	fsMagicZFS        = 0x2fc12fc1
	fsMagicMSDOS      = 0x4d44
	fsMagicNTFS       = 0x5346544e
)

// StatFile inspects path using unix.Lstat without following symlinks and preserves raw path semantics (PORT-002).
func StatFile(path string) (FileIdentity, error) {
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return FileIdentity{}, err
	}

	ft := st.Mode & unix.S_IFMT
	isDir := ft == unix.S_IFDIR
	isSymlink := ft == unix.S_IFLNK

	var mode os.FileMode
	mode = os.FileMode(st.Mode & 0o777)
	if isDir {
		mode |= os.ModeDir
	}
	if isSymlink {
		mode |= os.ModeSymlink
	}

	return FileIdentity{
		VolumeID:           fmt.Sprintf("dev:%d", st.Dev),
		DeviceID:           uint64(st.Dev),
		ObjectID:           uint64(st.Ino),
		IdentityStable:     st.Ino != 0,
		SizeBytes:          st.Size,
		SizeKnown:          !isDir,
		ModTimeUnixNano:    st.Mtim.Nano(),
		ChangeTimeUnixNano: st.Ctim.Nano(),
		IsDir:              isDir,
		IsSymlink:          isSymlink,
		IsOffline:          false,
		Mode:               mode,
	}, nil
}

// ProbeFilesystem inspects the Linux mount hosting root via unix.Statfs and /proc/self/mountinfo.
func ProbeFilesystem(root string) (model.FilesystemIdentity, error) {
	abs := NormalizeRootPath(root)
	var st unix.Stat_t
	if err := unix.Lstat(abs, &st); err != nil {
		return model.FilesystemIdentity{}, err
	}
	var sfs unix.Statfs_t
	if err := unix.Statfs(abs, &sfs); err != nil {
		return model.FilesystemIdentity{}, err
	}

	fsType, network, caseSensitive := classifyLinuxFS(int64(sfs.Type))
	mountPoint := findLinuxMountPoint(abs)
	return model.FilesystemIdentity{
		VolumeID:      fmt.Sprintf("dev:%d", st.Dev),
		FSType:        fsType,
		CaseSensitive: caseSensitive,
		Network:       network,
		MountPoint:    mountPoint,
	}, nil
}

func classifyLinuxFS(magic int64) (fsType string, network bool, caseSensitive bool) {
	caseSensitive = true
	switch magic {
	case fsMagicExt4:
		return "ext4", false, true
	case fsMagicBtrfs:
		return "btrfs", false, true
	case fsMagicXFS:
		return "xfs", false, true
	case fsMagicZFS:
		return "zfs", false, true
	case fsMagicDevTmpfs:
		return "tmpfs", false, true
	case fsMagicMSDOS:
		return "vfat", false, false
	case fsMagicNTFS:
		return "ntfs", false, false
	case fsMagicNFS:
		return "nfs", true, true
	case fsMagicSMB, fsMagicCIFS, fsMagicSMB2:
		return "smb", true, false
	default:
		return fmt.Sprintf("linux-0x%x", magic), false, true
	}
}

func findLinuxMountPoint(absPath string) string {
	f, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return "/"
	}
	defer f.Close()

	best := "/"
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 5 {
			continue
		}
		mp := strings.ReplaceAll(fields[4], `\040`, " ")
		if PathUnderRoot(absPath, mp, true) && len(mp) > len(best) {
			best = mp
		}
	}
	return best
}

// IsVirtualOrExcludedMount reports whether path is inside Linux virtual/kernel filesystems (/proc, /sys, /dev, cgroup, debugfs, etc.).
func IsVirtualOrExcludedMount(path string) bool {
	clean := filepath.Clean(path)
	for _, prefix := range []string{"/proc", "/sys", "/dev"} {
		if clean == prefix || strings.HasPrefix(clean, prefix+"/") {
			return true
		}
	}
	var sfs unix.Statfs_t
	if err := unix.Statfs(clean, &sfs); err == nil {
		switch int64(sfs.Type) {
		case fsMagicProc, fsMagicSysfs, fsMagicDebugfs, fsMagicTracefs,
			fsMagicSecurityfs, fsMagicCgroup, fsMagicCgroup2, fsMagicDevpts:
			return true
		}
	}
	return false
}

// SameFilesystem reports whether two POSIX device IDs are on the same mounted filesystem (Spec IDX-001).
func SameFilesystem(rootDev, entryDev uint64) bool {
	return rootDev == entryDev
}

// CheckDiskSpace returns available and total bytes on the filesystem containing dir.
func CheckDiskSpace(dir string) (freeBytes uint64, totalBytes uint64, err error) {
	var sfs unix.Statfs_t
	if err := unix.Statfs(dir, &sfs); err != nil {
		return 0, 0, err
	}
	bsize := uint64(sfs.Bsize)
	return sfs.Bavail * bsize, sfs.Blocks * bsize, nil
}

// ProcessMemoryStats reads /proc/self/smaps_rollup and /proc/self/fd for real PSS, Private memory, and FD count (Spec §15.1).
func ProcessMemoryStats() ProcessStats {
	var stats ProcessStats
	var usage unix.Rusage
	if unix.Getrusage(unix.RUSAGE_SELF, &usage) == nil {
		stats.CPUTimeMS = uint64(usage.Utime.Nano()+usage.Stime.Nano()) / 1000000
	}
	if f, err := os.Open("/proc/self/smaps_rollup"); err == nil {
		defer f.Close()
		var privClean, privDirty, pss, rss uint64
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := scanner.Text()
			switch {
			case strings.HasPrefix(line, "Pss:"):
				pss = parseProcKB(line)
			case strings.HasPrefix(line, "Rss:"):
				rss = parseProcKB(line)
			case strings.HasPrefix(line, "Private_Clean:"):
				privClean = parseProcKB(line)
			case strings.HasPrefix(line, "Private_Dirty:"):
				privDirty = parseProcKB(line)
			}
		}
		stats.PSSBytes = pss
		stats.WorkingSetBytes = rss
		stats.PrivateBytes = privClean + privDirty
	}
	if entries, err := os.ReadDir("/proc/self/fd"); err == nil {
		stats.OpenHandles = len(entries)
	}
	return stats
}

func parseProcKB(line string) uint64 {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0
	}
	v, err := strconv.ParseUint(fields[1], 10, 64)
	if err != nil {
		return 0
	}
	return v * 1024
}

// InotifyMaxUserWatches reads /proc/sys/fs/inotify/max_user_watches (read-only; NEVER mutates sysctl, Spec §15.1).
func InotifyMaxUserWatches() int {
	b, err := os.ReadFile("/proc/sys/fs/inotify/max_user_watches")
	if err != nil {
		return 0
	}
	v, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return 0
	}
	return v
}

// WatcherBackendName returns the platform watcher backend identifier.
func WatcherBackendName() string {
	return "inotify"
}
