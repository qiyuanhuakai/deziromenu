package capfs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
)

// Proposal binds an untrusted leaf name to a host-selected path and its
// exact pre-invocation metadata. The script cannot supply the path or ID.
type Proposal struct {
	Path, Name string
	Expected   platform.FileIdentity
}

var errRenameBusy = errors.New("file busy")

type RenameRow struct {
	From, Name, Status string
}

type renameItem struct {
	request Proposal
	parent  Scope
	status  string
}

// RenamePlan is immutable. No part of the UI preview is deserialized back
// into the authority to change a file. An undo receipt is session-only.
type RenamePlan struct {
	entries   []renameItem
	protected []string
	undo      bool
}

func (p *RenamePlan) Rows() []RenameRow {
	if p == nil {
		return nil
	}
	rows := make([]RenameRow, len(p.entries))
	for n, e := range p.entries {
		rows[n] = RenameRow{e.request.Path, e.request.Name, e.status}
	}
	return rows
}
func (p *RenamePlan) Ready() int {
	n := 0
	if p != nil {
		for _, e := range p.entries {
			if e.status == "ready" {
				n++
			}
		}
	}
	return n
}
func (p *RenamePlan) Moved() int {
	n := 0
	if p != nil {
		for _, e := range p.entries {
			if e.status == "done" || e.status == "unverified" {
				n++
			}
		}
	}
	return n
}
func (p *RenamePlan) Undo() bool { return p != nil && p.undo }

func validLeaf(s string) bool {
	if s == "" || s == "." || s == ".." || !utf8.ValidString(s) || !filepath.IsLocal(s) || filepath.Base(s) != s ||
		strings.TrimRight(s, " .") != s || strings.ContainsAny(s, "/\\:*?\"<>|") {
		return false
	}
	if strings.IndexFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }) >= 0 {
		return false
	}
	if runtime.GOOS == "windows" {
		return len(utf16.Encode([]rune(s))) <= 255
	}
	return len(s) <= 255
}

func pathKey(path string) string {
	if runtime.GOOS == "windows" {
		return strings.ToUpper(path)
	}
	return path
}

// Validate every row before presenting the plan. An existing name, even a
// different member of this batch or a dangling link, is always a conflict.
// No temporary renames, ordering tricks or overwriting fallbacks.
func PlanRenames(ctx context.Context, proposals []Proposal, protected []string) (*RenamePlan, error) {
	if len(proposals) == 0 || len(proposals) > 200 {
		return nil, denied
	}
	plan := &RenamePlan{entries: make([]renameItem, len(proposals)), protected: slices.Clone(protected)}
	seen, target := map[string]bool{}, map[string]int{}
	for n, r := range proposals {
		if !local(r.Path) || seen[pathKey(r.Path)] {
			return nil, denied
		}
		seen[pathKey(r.Path)] = true
		e := &plan.entries[n]
		e.request = r
		if !validLeaf(r.Name) || !validLeaf(filepath.Base(r.Path)) {
			e.status = "invalid"
			continue
		}
		next := filepath.Join(filepath.Dir(r.Path), r.Name)
		if !local(next) || slices.ContainsFunc(protected, func(p string) bool { return below(next, p) }) {
			e.status = "invalid"
			continue
		}
		if r.Name == filepath.Base(r.Path) {
			e.status = "same"
			continue
		}
		key := pathKey(next)
		if prev, ok := target[key]; ok {
			e.status = "conflict"
			plan.entries[prev].status = "conflict"
			continue
		}
		target[key] = n
	}
	for n := range plan.entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		e := &plan.entries[n]
		if e.status != "" {
			continue
		}
		parent, err := Capture(filepath.Dir(e.request.Path), protected)
		if err != nil || !parent.Directory {
			e.status = "blocked"
			continue
		}
		e.parent = parent
		e.status = e.check(protected)
	}
	return plan, nil
}

func (e renameItem) check(protected []string) string {
	r := e.request
	id, err := safeStat(r.Path)
	if err != nil || id.IsDir || id != r.Expected {
		return "changed"
	}
	if _, err := Capture(r.Path, protected); err != nil {
		return "blocked"
	}
	if p, err := safeStat(e.parent.Root); err != nil || identity(p) != e.parent.Identity {
		return "changed"
	}
	dest := filepath.Join(e.parent.Root, r.Name)
	if _, err = os.Lstat(dest); err == nil {
		return "conflict"
	} else if !errors.Is(err, os.ErrNotExist) {
		return "blocked"
	}
	return "ready"
}

// Recheck returns a new preview for a receipt. It cannot turn rows that
// were excluded from an original confirmation into authorized work.
func (p *RenamePlan) ReviewUndo(ctx context.Context) (*RenamePlan, error) {
	if !p.Undo() {
		return nil, denied
	}
	next := *p
	next.entries = slices.Clone(p.entries)
	for n, e := range p.entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		next.entries[n].status = e.check(p.protected)
	}
	return &next, nil
}

func (e renameItem) move(ctx context.Context, protected []string) string {
	if status := e.check(protected); status != "ready" {
		return status
	}
	dir, _, err := e.parent.open(e.parent.Root, protected)
	if err != nil {
		return "blocked"
	}
	defer dir.Close()
	if ctx.Err() != nil {
		return "cancelled"
	}
	err = renameExclusive(dir, e.request)
	switch {
	case err == nil:
		return "done"
	case errors.Is(err, errRenameBusy):
		return "busy"
	case errors.Is(err, os.ErrExist):
		return "conflict"
	case errors.Is(err, denied) || errors.Is(err, os.ErrNotExist):
		return "changed"
	case errors.Is(err, os.ErrPermission):
		return "blocked"
	default:
		return "failed"
	}
}

// Apply returns the per-file report and a receipt containing only changes
// we can safely reverse. Failed undo rows remain available for retry.
func (p *RenamePlan) Apply(ctx context.Context) (*RenamePlan, *RenamePlan) {
	report := *p
	report.entries = slices.Clone(p.entries)
	undo := &RenamePlan{protected: p.protected, undo: true}
	for n, e := range p.entries {
		r := e.request
		status := e.status
		if status == "ready" {
			if ctx.Err() != nil {
				status = "cancelled"
			} else {
				status = e.move(ctx, p.protected)
			}
		}
		if status == "done" && !p.undo {
			path := filepath.Join(e.parent.Root, r.Name)
			if id, err := safeStat(path); err == nil && identity(id) == identity(r.Expected) && id.SizeBytes == r.Expected.SizeBytes && id.ModTimeUnixNano == r.Expected.ModTimeUnixNano {
				undo.entries = append(undo.entries, renameItem{parent: e.parent, request: Proposal{Path: path, Name: filepath.Base(r.Path), Expected: id}})
			} else {
				status = "unverified"
			}
		} else if status != "done" && p.undo {
			undo.entries = append(undo.entries, e)
		}
		report.entries[n].status = status
	}
	if len(undo.entries) == 0 {
		undo = nil
	}
	return &report, undo
}
