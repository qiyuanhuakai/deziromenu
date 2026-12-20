//go:build linux

package platform

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// WalkDirectory enumerates opts.Root iteratively using os.ReadDir and non-following lstat
// with cooperative background pacing and mount-boundary device IDs.
func WalkDirectory(ctx context.Context, opts WalkOptions, fn func(ent WalkEntry, err error) error) error {
	root := filepath.Clean(opts.Root)
	rootStat, rerr := StatFile(root)
	if rerr != nil {
		return fn(WalkEntry{Path: root, ParentPath: filepath.Dir(root), Name: filepath.Base(root), IsDir: true}, rerr)
	}
	rootDev := opts.RootDeviceID
	if rootDev == 0 {
		rootDev = rootStat.DeviceID
	}

	rootEntry := WalkEntry{
		Path:               root,
		ParentPath:         filepath.Dir(root),
		Name:               filepath.Base(root),
		SizeBytes:          rootStat.SizeBytes,
		SizeKnown:          rootStat.SizeKnown,
		ModTimeUnixNano:    rootStat.ModTimeUnixNano,
		ChangeTimeUnixNano: rootStat.ChangeTimeUnixNano,
		IsDir:              rootStat.IsDir && !rootStat.IsSymlink,
		IsSymlink:          rootStat.IsSymlink,
		DeviceID:           rootDev,
		ObjectID:           rootStat.ObjectID,
		IdentityStable:     rootStat.IdentityStable,
	}
	if err := fn(rootEntry, nil); err != nil {
		if err == ErrSkipDir {
			return nil
		}
		return err
	}
	if !rootStat.IsDir || rootStat.IsSymlink {
		return nil
	}

	warmup := opts.YieldWarmup
	if warmup <= 0 {
		warmup = 2048
	}
	yieldEvery := opts.YieldEvery
	yieldSleep := opts.YieldSleep

	var paceTimer *time.Timer
	defer func() {
		if paceTimer != nil {
			paceTimer.Stop()
		}
	}()

	visited := 1
	stack := make([]string, 1, 64)
	stack[0] = root
	var subdirs []string

	for len(stack) > 0 {
		if ctx != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		dir := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		entries, rerr := os.ReadDir(dir)
		if rerr != nil {
			if cbErr := fn(WalkEntry{Path: dir, ParentPath: filepath.Dir(dir), Name: filepath.Base(dir), IsDir: true}, rerr); cbErr != nil && cbErr != ErrSkipDir {
				return cbErr
			}
			continue
		}

		subdirs = subdirs[:0]
		for _, de := range entries {
			if ctx != nil && visited&255 == 0 && ctx.Err() != nil {
				return ctx.Err()
			}
			name := de.Name()
			childPath := joinUnixPath(dir, name)
			// Reuse the path needed by the consumer. DirEntry.Info rebuilds
			// the same string and allocates an os.FileInfo for every file.
			var st unix.Stat_t
			if ierr := unix.Lstat(childPath, &st); ierr != nil {
				err := &os.PathError{Op: "lstat", Path: childPath, Err: ierr}
				if cbErr := fn(WalkEntry{Path: childPath, ParentPath: dir, Name: name, IsDir: de.IsDir()}, err); cbErr != nil && cbErr != ErrSkipDir {
					return cbErr
				}
				continue
			}

			isSymlink := st.Mode&unix.S_IFMT == unix.S_IFLNK
			isDir := st.Mode&unix.S_IFMT == unix.S_IFDIR
			modNano := st.Mtim.Nano()
			ctimeNano := st.Ctim.Nano()
			if ctimeNano == 0 {
				ctimeNano = modNano
			}

			ent := WalkEntry{
				Path:               childPath,
				ParentPath:         dir,
				Name:               name,
				SizeBytes:          st.Size,
				SizeKnown:          !isDir,
				ModTimeUnixNano:    modNano,
				ChangeTimeUnixNano: ctimeNano,
				IsDir:              isDir,
				IsSymlink:          isSymlink,
				DeviceID:           uint64(st.Dev),
				ObjectID:           uint64(st.Ino),
				IdentityStable:     st.Ino != 0,
			}
			cbErr := fn(ent, nil)
			if cbErr == ErrSkipDir {
				// Skip descending into this directory.
			} else if cbErr != nil {
				return cbErr
			} else if isDir && !isSymlink {
				subdirs = append(subdirs, childPath)
			}

			visited++
			if yieldEvery > 0 && yieldSleep > 0 && visited > warmup && visited%yieldEvery == 0 {
				if paceTimer == nil {
					paceTimer = time.NewTimer(yieldSleep)
				} else {
					paceTimer.Reset(yieldSleep)
				}
				if ctx != nil {
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-paceTimer.C:
					}
				} else {
					<-paceTimer.C
				}
			}
		}

		for i := len(subdirs) - 1; i >= 0; i-- {
			stack = append(stack, subdirs[i])
		}
	}
	return nil
}

func joinUnixPath(dir, name string) string {
	if strings.HasSuffix(dir, "/") {
		return dir + name
	}
	return dir + "/" + name
}
