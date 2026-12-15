// Package capfs validates user-approved read scopes for extensions and MCP.
// A path string alone confers no authority. All opens are relative to a
// revalidated directory handle. Links and ambiguous physical objects fail shut.
package capfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
)

type Scope struct {
	Root      string `json:"root"`
	Identity  string `json:"identity"`
	Directory bool   `json:"directory"`
}
type Info struct {
	Name      string `json:"name"`
	Path      string `json:"path"`
	Directory bool   `json:"directory"`
	Size      int64  `json:"size"`
	ID        string `json:"-"`
}

var denied = command.ErrDenied

func local(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !utf8.ValidString(path) || strings.ContainsRune(path, 0) || len(path) > 32768 {
		return false
	}
	if runtime.GOOS == "windows" {
		if len(path) < 3 || len(filepath.VolumeName(path)) != 2 || strings.Contains(path[2:], ":") {
			return false
		}
		for _, piece := range strings.Split(path[3:], `\`) {
			if strings.TrimRight(piece, ". ") != piece {
				return false
			}
		}
	}
	return true
}
func identity(id platform.FileIdentity) string {
	return fmt.Sprintf("%x-%x-%t", id.DeviceID, id.ObjectID, id.IsDir)
}
func safeStat(name string) (platform.FileIdentity, error) {
	info, err := os.Lstat(name)
	if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
		return platform.FileIdentity{}, denied
	}
	id, e := platform.StatFile(name)
	if e != nil || id.IsOffline || id.IsSymlink || !id.IdentityStable || !id.IsDir && !id.Mode.IsRegular() {
		return id, denied
	}
	return id, nil
}
func below(name, root string) bool {
	if root == "" {
		return false
	}
	rel, err := filepath.Rel(root, name)
	return err == nil && (rel == "." || filepath.IsLocal(rel))
}

func Capture(path string, protected []string) (Scope, error) {
	return capture(path, protected, false)
}

// OpenGit is only for the host's fixed git --version adapter. Git for
// Windows installs multiple hard links to the same executable. The
// caller pins its SHA-256 separately. Never use this exception for reads.
func OpenGit(name string, protected []string) (Scope, *os.File, error) {
	expected := "git"
	if runtime.GOOS == "windows" {
		expected = "git.exe"
	}
	if filepath.Base(name) != expected {
		return Scope{}, nil, denied
	}
	scope, e := capture(name, protected, true)
	if e != nil || scope.Directory {
		return Scope{}, nil, denied
	}
	f, _, e := scope.openChecked(name, protected, true)
	return scope, f, e
}

func capture(path string, protected []string, tool bool) (Scope, error) {
	if !local(path) || platform.IsVirtualOrExcludedMount(path) {
		return Scope{}, denied
	}
	for _, b := range protected {
		if below(path, b) {
			return Scope{}, denied
		}
	}
	var id platform.FileIdentity
	for p := path; ; {
		st, err := safeStat(p)
		if err != nil {
			return Scope{}, denied
		}
		if p == path {
			id = st
		}
		up := filepath.Dir(p)
		if up == p {
			break
		}
		p = up
	}
	s := Scope{Root: path, Directory: id.IsDir, Identity: identity(id)}
	if tool {
		return s, nil
	}
	if _, err := s.Check(path, protected); err != nil {
		return Scope{}, err
	}
	return s, nil
}

func (s Scope) open(name string, protected []string) (*os.File, Info, error) {
	return s.openChecked(name, protected, false)
}
func (s Scope) openChecked(name string, protected []string, tool bool) (*os.File, Info, error) {
	var zero Info
	if !local(s.Root) || s.Identity == "" || !local(name) || s.Directory && !below(name, s.Root) || !s.Directory && name != s.Root {
		return nil, zero, denied
	}
	for _, b := range protected {
		if below(name, b) {
			return nil, zero, denied
		}
	}
	if platform.IsVirtualOrExcludedMount(name) {
		return nil, zero, denied
	}
	base := s.Root
	if !s.Directory {
		base = filepath.Dir(base)
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, zero, denied
	}
	defer root.Close()
	rootID, err := safeStat(s.Root)
	if err != nil || identity(rootID) != s.Identity || s.Directory != rootID.IsDir {
		return nil, zero, denied
	}
	parent, e := os.Lstat(base)
	if e != nil || !parent.IsDir() {
		return nil, zero, denied
	}
	actual, e := root.Stat(".")
	if e != nil || !os.SameFile(parent, actual) {
		return nil, zero, denied
	}
	rel, err := filepath.Rel(base, name)
	if err != nil || rel != "." && !filepath.IsLocal(rel) {
		return nil, zero, denied
	}
	for p := name; p != base; {
		id, e := safeStat(p)
		if e != nil || id.DeviceID != rootID.DeviceID {
			return nil, zero, denied
		}
		up := filepath.Dir(p)
		if up == p {
			return nil, zero, denied
		}
		p = up
	}
	id, err := safeStat(name)
	if err != nil {
		return nil, zero, denied
	}
	if !s.Directory && identity(id) != s.Identity {
		return nil, zero, denied
	}
	f, err := root.OpenFile(rel, readFlags, 0)
	if err != nil {
		return nil, zero, denied
	}
	opened, e := f.Stat()
	check, er := os.Lstat(name)
	if e != nil || er != nil || !os.SameFile(opened, check) || !opened.IsDir() && !opened.Mode().IsRegular() || !opened.IsDir() && !tool && !singleLink(f) {
		_ = f.Close()
		return nil, zero, denied
	}
	post, err := safeStat(name)
	if err != nil || identity(post) != identity(id) || !sameObject(f, id) || !canonical(f, name, protected) {
		_ = f.Close()
		return nil, zero, denied
	}
	return f, Info{Name: filepath.Base(name), Path: name, Directory: opened.IsDir(), Size: opened.Size(), ID: identity(id)}, nil
}

func (s Scope) Check(name string, protected []string) (Info, error) {
	f, meta, err := s.open(name, protected)
	if f != nil {
		_ = f.Close()
	}
	return meta, err
}
func (s Scope) Read(ctx context.Context, name string, limit int64, protected []string) (string, bool, error) {
	if limit <= 0 || limit > 64<<10 {
		return "", false, command.ErrLimit
	}
	return s.read(ctx, name, limit, protected)
}

// ReadBookmarks opens exactly the one HTML export selected in the menu.
// This higher cap is unavailable to plugin and MCP scope reads.
func ReadBookmarks(ctx context.Context, name string, protected []string) (string, error) {
	ext := strings.ToLower(filepath.Ext(name))
	if ext != ".html" && ext != ".htm" {
		return "", command.ErrUnsupported
	}
	scope, err := Capture(name, protected)
	if err != nil || scope.Directory {
		return "", denied
	}
	data, truncated, err := scope.read(ctx, scope.Root, 8<<20, protected)
	if err != nil {
		return "", err
	}
	if truncated {
		return "", command.ErrLimit
	}
	return data, nil
}

func (s Scope) read(ctx context.Context, name string, limit int64, protected []string) (string, bool, error) {
	if ctx.Err() != nil {
		return "", false, ctx.Err()
	}
	f, meta, err := s.open(name, protected)
	if err != nil {
		return "", false, denied
	}
	defer f.Close()
	if meta.Directory {
		return "", false, denied
	}
	before, err := f.Stat()
	if err != nil {
		return "", false, denied
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return "", false, denied
	}
	after, err := f.Stat()
	current, e := s.Check(name, protected)
	if err != nil || e != nil || meta.ID != current.ID || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || !singleLink(f) {
		return "", false, command.ErrStale
	}
	if ctx.Err() != nil {
		return "", false, ctx.Err()
	}
	truncated := int64(len(b)) > limit
	if truncated {
		b = b[:limit]
		// Discard only an incomplete UTF-8 suffix at the read boundary.
		end := len(b) - 1
		for end > 0 && len(b)-end < utf8.UTFMax && !utf8.RuneStart(b[end]) {
			end--
		}
		if !utf8.FullRune(b[end:]) {
			b = b[:end]
		}
	}
	if !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
		return "", false, command.ErrUnsupported
	}
	return string(b), truncated, nil
}
func (s Scope) List(ctx context.Context, name string, limit int, protected []string) ([]Info, bool, error) {
	if limit <= 0 || limit > 50 {
		return nil, false, command.ErrLimit
	}
	f, meta, e := s.open(name, protected)
	if e != nil {
		return nil, false, denied
	}
	defer f.Close()
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	if !meta.Directory {
		return nil, false, denied
	}
	entries, err := f.ReadDir(limit + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, denied
	}
	out := []Info{}
	for _, entry := range entries[:min(len(entries), limit)] {
		if ctx.Err() != nil {
			return nil, false, ctx.Err()
		}
		if m, e := s.Check(filepath.Join(name, entry.Name()), protected); e == nil {
			out = append(out, m)
		}
	}
	if check, e := s.Check(name, protected); e != nil || check.ID != meta.ID {
		return nil, false, command.ErrStale
	}
	return out, len(entries) > limit, nil
}
