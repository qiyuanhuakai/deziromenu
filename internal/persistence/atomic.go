package persistence

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// OwnTempPrefix marks temporary files created by DeziroMenu so crash cleanup
// only removes app-owned incomplete files (Spec IDX-003).
const OwnTempPrefix = ".deziromenu-tmp-"

// WriteFileAtomic writes data to a same-directory temp file, calls fsync, closes it,
// and atomically replaces targetPath (Spec §14.2, §17.1).
func WriteFileAtomic(targetPath string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(targetPath)
	if err := EnsurePrivateDir(dir); err != nil {
		return err
	}

	var rnd [8]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return fmt.Errorf("generate temp suffix: %w", err)
	}
	tmpName := fmt.Sprintf("%s%s-%s", OwnTempPrefix, filepath.Base(targetPath), hex.EncodeToString(rnd[:]))
	tmpPath := filepath.Join(dir, tmpName)

	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return fmt.Errorf("open temp file %q: %w", tmpPath, err)
	}

	cleanup := func() {
		_ = os.Remove(tmpPath)
	}

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		cleanup()
		return fmt.Errorf("write temp file %q: %w", tmpPath, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		cleanup()
		return fmt.Errorf("fsync temp file %q: %w", tmpPath, err)
	}
	if err := f.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close temp file %q: %w", tmpPath, err)
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		cleanup()
		return fmt.Errorf("atomic rename %q -> %q: %w", tmpPath, targetPath, err)
	}
	return nil
}

// CleanupOwnTempFiles deletes only orphaned DeziroMenu temporary files in dir.
// Unknown files are never touched (Spec IDX-003).
func CleanupOwnTempFiles(dir string) (int, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	removed := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		if strings.HasPrefix(e.Name(), OwnTempPrefix) {
			if err := os.Remove(filepath.Join(dir, e.Name())); err == nil {
				removed++
			}
		}
	}
	return removed, nil
}
