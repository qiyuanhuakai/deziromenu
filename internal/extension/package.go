package extension

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

// Package exists in memory only while reviewing/installing or invoking.
// No arbitrary archive names are materialized on the host filesystem.
type Package struct {
	Manifest Manifest
	Digest   string
	files    map[string][]byte
	source   string
	dev      bool
	project  bool
}

func (p *Package) Job(handler string) worker.Job {
	m := p.Manifest
	j := worker.Job{Plugin: m.ID, Revision: p.Digest, Handler: handler, Code: p.files[m.Entry], Modules: map[string][]byte{}}
	for k, b := range p.files {
		if k != m.Entry && path.Ext(k) == ".lua" {
			j.Modules[k] = b
		}
	}
	return j
}
func (p *Package) Validate(ctx context.Context, s *worker.Supervisor) error {
	if p == nil || p.Digest == "" || s == nil {
		return ErrPackage
	}
	_, err := s.Run(ctx, "validate", p.Job(""), nil)
	return err
}
func Script(m Manifest, code []byte) (*Package, error) {
	if !strings.HasPrefix(m.ID, "script.") || len(m.Commands) != 1 || m.Entry != "main.lua" || len(m.All()) != 1 {
		return nil, ErrManifest
	}
	if err := m.scriptFilters(string(code)); err != nil {
		return nil, err
	}
	b, err := m.Bytes()
	if err != nil {
		return nil, err
	}
	return assemble(map[string][]byte{"plugin.toml": b, "main.lua": code})
}
func Load(ctx context.Context, src string, dev bool) (*Package, error) {
	if !filepath.IsAbs(src) || !utf8.ValidString(src) {
		return nil, ErrPackage
	}
	st, err := platform.StatFile(src)
	if err != nil || st.IsOffline || st.IsSymlink || !st.IsDir && !st.Mode.IsRegular() {
		return nil, ErrPackage
	}
	var p *Package
	if st.IsDir {
		p, err = directory(ctx, src)
	} else {
		if dev || !strings.EqualFold(filepath.Ext(src), ".dzplugin") || st.SizeBytes > MaxPackage+1<<20 {
			return nil, ErrPackage
		}
		f, e := os.Open(src)
		if e != nil {
			return nil, ErrPackage
		}
		defer f.Close()
		b, e := io.ReadAll(io.LimitReader(f, MaxPackage+(1<<20)+1))
		if e != nil || int64(len(b)) != st.SizeBytes {
			return nil, ErrPackage
		}
		p, err = unpack(ctx, b)
	}
	if err != nil {
		return nil, err
	}
	p.source, p.dev = src, dev
	return p, nil
}

func checkPath(s string) bool {
	if !fs.ValidPath(s) || s == "." || len(s) > 240 || strings.ContainsAny(s, "\\:\x00<>\"|?*") || strings.Count(s, "/") > 10 {
		return false
	}
	for _, part := range strings.Split(s, "/") {
		if !filepath.IsLocal(part) || strings.Trim(part, " .") != part || strings.HasPrefix(part, ".") || len(part) > 128 {
			return false
		}
		for _, r := range part {
			if r < 32 || r == 127 {
				return false
			}
		}
		base, _, _ := strings.Cut(strings.ToUpper(part), ".")
		switch base {
		case "CON", "AUX", "NUL", "PRN", "CONIN$", "CONOUT$":
			return false
		}
		if len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '0' && base[3] <= '9' {
			return false
		}
	}
	return true
}

type inventory struct {
	entries    int
	total, lua int64
	names      map[string]string
	explicit   map[string]bool
	files      map[string][]byte
}

func newInventory() *inventory {
	return &inventory{names: map[string]string{}, explicit: map[string]bool{}, files: map[string][]byte{}}
}
func (v *inventory) add(ctx context.Context, name string, dir bool, size int64, open func() (io.ReadCloser, error)) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	v.entries++
	if v.entries > MaxEntries || size < 0 || size > MaxPackage-v.total || !checkPath(name) {
		return ErrPackage
	}
	key := strings.ToLower(name)
	if v.explicit[key] {
		return ErrPackage
	}
	v.explicit[key] = true
	for parent := path.Dir(name); parent != "."; parent = path.Dir(parent) {
		k := strings.ToLower(parent)
		if existing := v.names[k]; existing != "" && existing != parent+"/" {
			return ErrPackage
		}
		v.names[k] = parent + "/"
	}
	if dir {
		if size != 0 || v.names[key] != "" && v.names[key] != name+"/" {
			return ErrPackage
		}
		v.names[key] = name + "/"
		return nil
	}
	if v.names[key] != "" {
		return ErrPackage
	}
	v.names[key] = name
	switch path.Ext(name) {
	case ".toml":
		if name != "plugin.toml" || size > MaxManifest {
			return ErrPackage
		}
	case ".lua":
		if !modulePath.MatchString(name) || size == 0 || size > MaxSource || size > MaxLua-v.lua {
			return ErrPackage
		}
		v.lua += size
	case ".png", ".svg":
		if size == 0 || size > 512<<10 {
			return ErrPackage
		}
	case ".txt", ".md":
		if size > 128<<10 {
			return ErrPackage
		}
	case "":
		if name != "LICENSE" || size > 128<<10 {
			return ErrPackage
		}
	default:
		return ErrPackage
	}
	v.total += size
	f, err := open()
	if err != nil {
		return ErrPackage
	}
	b, err := io.ReadAll(io.LimitReader(f, size+1))
	_ = f.Close()
	if err != nil || int64(len(b)) != size {
		return ErrPackage
	}
	if path.Ext(name) == ".png" {
		if !bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) {
			return ErrPackage
		}
	} else if !utf8.Valid(b) || bytes.ContainsAny(b, "\x00\x1b") {
		return ErrPackage
	}
	v.files[name] = b
	return nil
}

func directory(ctx context.Context, src string) (*Package, error) {
	root, err := os.OpenRoot(src)
	if err != nil {
		return nil, ErrPackage
	}
	defer root.Close()
	v := newInventory()
	// Read one entry at a time. WalkDir would allocate the full contents of
	// each directory before the entry limit could take effect.
	var visit func(string) error
	visit = func(dir string) error {
		d, e := root.Open(filepath.FromSlash(dir))
		if e != nil {
			return ErrPackage
		}
		defer d.Close()
		for {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			list, e := d.ReadDir(1)
			if e == io.EOF {
				return nil
			}
			if e != nil || len(list) != 1 {
				return ErrPackage
			}
			entry := list[0]
			name := path.Join(dir, entry.Name())
			native := filepath.FromSlash(name)
			if !checkPath(name) {
				return ErrPackage
			}
			id, e := platform.StatFile(filepath.Join(src, native))
			if e != nil || id.IsOffline || id.IsSymlink {
				return ErrPackage
			}
			info, e := root.Lstat(native)
			if e != nil || !info.IsDir() && !info.Mode().IsRegular() {
				return ErrPackage
			}
			if info.IsDir() {
				if e = v.add(ctx, name, true, 0, nil); e != nil {
					return e
				}
				if e = visit(name); e != nil {
					return e
				}
				continue
			}
			e = v.add(ctx, name, false, info.Size(), func() (io.ReadCloser, error) {
				f, err := root.Open(native)
				if err != nil {
					return nil, err
				}
				opened, err := f.Stat()
				if err != nil || !os.SameFile(info, opened) {
					_ = f.Close()
					return nil, ErrPackage
				}
				return f, nil
			})
			if e != nil {
				return e
			}
		}
	}
	if err = visit("."); err != nil {
		return nil, err
	}
	return assemble(v.files)
}
func unpack(ctx context.Context, b []byte) (*Package, error) {
	if len(b) > MaxPackage+1<<20 {
		return nil, ErrPackage
	}
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil || len(z.File) > MaxEntries {
		return nil, ErrPackage
	}
	v := newInventory()
	for _, f := range z.File {
		mode := f.Mode()
		if f.NonUTF8 || !mode.IsRegular() && !mode.IsDir() || f.Flags&1 != 0 || f.UncompressedSize64 > MaxPackage || f.CompressedSize64 > uint64(len(b)) || f.UncompressedSize64 > 200*max(1, f.CompressedSize64) {
			return nil, ErrPackage
		}
		name := f.Name
		if mode.IsDir() {
			name = strings.TrimSuffix(name, "/")
		}
		if err = v.add(ctx, name, mode.IsDir(), int64(f.UncompressedSize64), f.Open); err != nil {
			return nil, err
		}
	}
	return assemble(v.files)
}
func sortedKeys(files map[string][]byte) []string {
	keys := make([]string, 0, len(files))
	for k := range files {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
func assemble(files map[string][]byte) (*Package, error) {
	m, err := ParseManifest(files["plugin.toml"])
	if err != nil {
		return nil, err
	}
	if files[m.Entry] == nil {
		return nil, ErrPackage
	}
	validIcon := func(name string) bool {
		return name == "" || slices.Contains([]string{"symbol:command", "symbol:search", "symbol:apps", "symbol:text", "symbol:copy", "symbol:file", "symbol:settings", "symbol:calculator"}, name) || files[name] != nil && (path.Ext(name) == ".png" || path.Ext(name) == ".svg")
	}
	if !validIcon(m.Icon) {
		return nil, ErrManifest
	}
	for _, cmd := range m.All() {
		if !validIcon(cmd.Icon) {
			return nil, ErrManifest
		}
	}
	h := sha256.New()
	n, total := 0, 0
	for _, name := range sortedKeys(files) {
		b := files[name]
		if path.Ext(name) == ".lua" {
			n++
			total += len(b)
			if n > 65 || total > MaxLua || len(b) == 0 || len(b) > MaxSource || !utf8.Valid(b) || bytes.ContainsAny(b, "\x00\x1b") {
				return nil, command.ErrLimit
			}
		}
		for _, data := range [][]byte{[]byte(name), b} {
			_, _ = h.Write(binary.BigEndian.AppendUint64(nil, uint64(len(data))))
			_, _ = h.Write(data)
		}
	}
	return &Package{Manifest: m, Digest: hex.EncodeToString(h.Sum(nil)), files: files}, nil
}

func (p *Package) archive() ([]byte, error) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, name := range sortedKeys(p.files) {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			return nil, err
		}
		if _, err = w.Write(p.files[name]); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}
