package updater

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/release"
)

// Used before publishing and by the clean Windows upgrade job. Use the same
// pinned trust root, exact workflow and tag checks the application uses.
func TestAttestedRelease(t *testing.T) {
	dir := os.Getenv("DEZIROMENU_VERIFY_DIR")
	if dir == "" {
		t.Skip("set DEZIROMENU_VERIFY_DIR to the downloaded release")
	}
	v := os.Getenv("DEZIROMENU_VERIFY_VERSION")
	if _, err := release.Parse(v); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "deziromenu-"+v+".sigstore.json"))
	if err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		if filepath.Base(name) != name || strings.ContainsAny(name, "/:\\") {
			t.Fatal(name)
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	verify := func(name, expected string) {
		sum := sha256.Sum256(read(name))
		hexsum := hex.EncodeToString(sum[:])
		if expected != "" && !strings.EqualFold(hexsum, expected) {
			t.Fatal(name, "digest mismatch")
		}
		if err := verifyProvenance(b, v, name, hexsum); err != nil {
			t.Fatal(name, err)
		}
		t.Log("verified", name)
	}
	verify("SHA256SUMS.txt", "")
	lines := strings.Split(strings.TrimSpace(string(read("SHA256SUMS.txt"))), "\n")
	seen := map[string]bool{}
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) != 2 || len(fields[0]) != 64 || seen[fields[1]] {
			t.Fatal("malformed checksum file")
		}
		name := fields[1]
		seen[name] = true
		if os.Getenv("DEZIROMENU_VERIFY_SUBSET") == "1" {
			if _, err := os.Stat(filepath.Join(dir, name)); os.IsNotExist(err) {
				continue
			}
		}
		verify(name, fields[0])
	}
	name := "deziromenu-" + v + "-windows-amd64-setup.exe"
	if !seen[name] || len(seen) != 8 {
		t.Fatal("distribution is incomplete")
	}
	sum := sha256.Sum256(read(name))
	digest := hex.EncodeToString(sum[:])
	if verifyProvenance(b, v, "wrong.exe", digest) == nil || verifyProvenance(b, "0.0.0", name, digest) == nil || verifyProvenance(b, v, name, strings.Repeat("0", 64)) == nil {
		t.Fatal("accepted mismatched identity")
	}
}
