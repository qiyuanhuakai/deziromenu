package appcore

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

const (
	ActionLibrary ActionType = "library"
	ModalLibrary  ModalKind  = "library"
)

type LibrarySheet struct {
	BodySearch    *library.BodySearch   `json:"-"`
	Bookmarks     *library.BookmarkPlan `json:"-"`
	Preview, Body string                `json:"-"`
	SlotFields    []command.Arg         `json:"-"`
	BodyLoaded    bool
	OpenPinned    bool
	fromResults   bool
	Input         map[string]any `json:"-"`
	Page          string
	Entry         library.Entry
	original      model.SearchItem
	Error         string
}
type libraryReply struct {
	bookmarks *library.BookmarkPlan
	review    bool
	catalog   *library.Catalog
	entry     library.Entry
	sheet     *LibrarySheet
}

func (c *Core) loadLibraryLocked() {
	c.vm.Library, _ = library.Load(c.opts.Paths.StateDir)
}
func (c *Core) addExamplesLocked() bool {
	if !c.opts.SeedExamples || c.opts.ElevatedHost || c.vm.LibraryBusy || c.vm.Library == nil || c.vm.Library.ReadOnly {
		return false
	}
	c.opts.SeedExamples = false
	var reserved []string
	for _, i := range c.vm.Extensions.Items {
		for _, d := range i.Manifest.All() {
			reserved = append(reserved, d.Aliases...)
		}
	}
	loc := c.vm.ActiveLocale
	title := func(key string) string { return i18n.T(loc, key) }
	group := title("guide.examples")
	text := title("guide.sampleText")
	entries := []library.Mutation{
		{Entry: library.Entry{Kind: library.Quicklink, Title: title("guide.nameLink"), Group: group, Enabled: true, Aliases: []string{"wiki"}, Template: "https://en.wikipedia.org/w/index.php?search={query}"}},
		{Entry: library.Entry{Kind: library.Snippet, Title: title("guide.nameSnippet"), Group: group, Enabled: true, Aliases: []string{"hi"}}, Body: &text},
		{Entry: library.Entry{Kind: library.Favorite, Title: title("nav.diagnostics"), Group: group, Enabled: true, Aliases: []string{"diag"}, Target: "core.diagnostics", Identity: "1"}},
	}
	next, err := c.vm.Library.AddExamples(context.Background(), c.opts.Paths.StateDir, entries, reserved)
	if err != nil || next == c.vm.Library {
		return false
	}
	c.vm.Library = next
	return true
}

func (c *Core) libraryCommands() []command.Descriptor {
	var out []command.Descriptor
	if c.vm.Library == nil {
		return nil
	}
	for _, e := range c.vm.Library.Entries {
		if !e.Enabled {
			continue
		}
		label := i18n.T(c.vm.ActiveLocale, "lib."+e.Kind)
		d := command.Descriptor{ID: e.ID, Title: e.Title, Subtitle: label, Kind: command.Action, Source: "library", Expose: []string{command.UI, command.CLI}, Revision: e.Revision, Pinned: e.Pinned, Aliases: slices.Clone(e.Aliases), Keywords: []string{label}}
		d.Private = e.Private()
		d.Args = slices.Clone(e.Args)
		switch e.Kind {
		case library.Quicklink:
			d.Icon = "symbol:link"
			switch e.IconRef {
			case "command", "search", "apps", "text", "file", "settings", "copy":
				d.Icon = "symbol:" + e.IconRef
			}
		case library.Snippet:
			d.Icon = "symbol:text"
		default:
			d.Icon = e.IconRef
		}
		if e.Group != "" {
			d.Keywords = append(d.Keywords, e.Group)
			d.Subtitle += " · " + e.Group
		}
		if e.Description != "" {
			d.Subtitle += " · " + e.Description
		}
		if strings.HasPrefix(e.Template, "http://") {
			d.Subtitle += " · HTTP"
		}
		out = append(out, d)
	}
	return out
}

func (c *Core) showLibraryLocked(page string, e library.Entry, errKey string) {
	c.clearTemplateLocked()
	if page == "list" {
		if c.vm.ActiveView != ViewLibrary {
			c.leaveSearchLocked()
			c.vm.Launchpad.OpenFolderID = ""
		}
		c.vm.ActiveView, c.vm.Modal = ViewLibrary, ModalNone
	} else {
		c.vm.Modal = ModalLibrary
	}
	c.vm.LibrarySheet = &LibrarySheet{Page: page, Entry: e, Error: errKey}
}

// Both the primary page and a dialog can own an asynchronous request.
// The original sheet identity must still match when it completes.
func (vm *ViewModel) ownsLibrarySheet(s *LibrarySheet) bool {
	if s == nil || s != vm.LibrarySheet {
		return false
	}
	if s.Page == "list" {
		return vm.ActiveView == ViewLibrary && vm.Modal == ModalNone
	}
	return vm.Modal == ModalLibrary
}

func sourceKeys(vm *ViewModel, scope model.SearchScope) []string {
	if scope == model.ScopeApps {
		return nil
	}
	var out []string
	for _, s := range vm.Sources {
		if scope == model.ScopeContent && !s.ContentPolicy.Enabled || scope != model.ScopeContent && !s.NamePolicy.Enabled {
			continue
		}
		out = append(out, fmt.Sprintf("%s/%d/%d/%s", s.SourceID, s.Incarnation, s.PolicyRevision, s.NativeRoot))
	}
	slices.Sort(out)
	return out
}
func (c *Core) savePresetLocked() error {
	vm := &c.vm
	p := library.Preset{Query: vm.RawQuery, Scope: vm.Scope, Directory: vm.Directory, Sort: vm.Sort, IncludePath: vm.IncludePathMatch, Fuzzy: vm.EnableFuzzy, Filters: vm.FilterChips, Sources: sourceKeys(vm, vm.Scope)}
	if vm.CommandMode || vm.QueryError != nil || p.Validate(c.opts.Now()) != nil || vm.Directory != "" && vm.DirectoryState != LocationReady {
		return command.ErrInvalid
	}
	title := strings.TrimSpace(vm.RawQuery)
	if title == "" || len(title) > 320 || strings.ContainsAny(title, "\r\n") {
		title = i18n.T(vm.ActiveLocale, "lib.search")
	}
	c.showLibraryLocked("edit", library.Entry{Kind: library.Search, Title: title, Preset: &p, Enabled: true}, "")
	vm.LibrarySheet.fromResults = true
	return nil
}
func (c *Core) restorePresetLocked(e library.Entry) error {
	p := e.Preset
	if p == nil || p.Validate(c.opts.Now()) != nil || p.Scope == model.ScopeAll && c.registry.Load().Route(p.Query).Command {
		return command.ErrInvalid
	}
	if !slices.Equal(p.Sources, sourceKeys(&c.vm, p.Scope)) || !c.vm.BackendConnected && (len(p.Sources) > 0 || p.Scope == model.ScopeFiles || p.Scope == model.ScopeContent) {
		return command.ErrStale
	}
	vm := &c.vm
	vm.Surface, vm.ActiveView, vm.Modal = model.SurfaceSearch, ViewLauncher, ModalNone
	vm.LibrarySheet = nil
	vm.Scope, vm.ScopeSubtitle = p.Scope, c.scopeSubtitleLocked(p.Scope)
	vm.FilterChips, vm.Sort, vm.RawQuery = sanitizeFilterChips(model.QueryFilters{}, p.Filters, p.Scope), p.Sort, p.Query
	if !vm.Sort.ValidFor(p.Scope) {
		vm.Sort = model.SortRelevance
	}
	vm.IncludePathMatch, vm.EnableFuzzy = p.IncludePath, p.Fuzzy
	c.setDirectoryLocked(p.Directory)
	c.userMovedSelect = false
	c.recomputeQueryLocked()
	return nil
}

// FavoriteForResult uses the same target matching for the result star
// and its editor. Distinct file and folder targets stay independent.
func (vm *ViewModel) FavoriteForResult(item model.SearchItem) (library.Entry, bool) {
	if vm.Library == nil {
		return library.Entry{}, false
	}
	kind, path := library.File, ""
	switch item.Kind {
	case model.ItemKindCommand:
		if item.Provider == "library" {
			return vm.Library.Find(item.TargetRef.OpaqueTargetID)
		}
		kind, path = library.Favorite, item.TargetRef.OpaqueTargetID
	default:
		if item.Kind == model.ItemKindFolder {
			kind = library.Folder
		}
		path = itemPath(item)
	}
	if path != "" {
		for i := range vm.Library.Entries {
			e := &vm.Library.Entries[i]
			if e.Kind == kind && e.Target == path {
				return *e, true
			}
		}
	}
	return library.Entry{}, false
}

func (c *Core) libraryActionLocked(a Action) (err error) {
	defer func() {
		if err != nil {
			msg := "lib.invalid"
			if errors.Is(err, command.ErrStale) {
				msg = "lib.changed"
			}
			if errors.Is(err, library.ErrUnavailable) {
				msg = "lib.readonly"
			}
			c.setToastLocked("warning", i18n.T(c.vm.ActiveLocale, msg))
		}
	}()
	vm := &c.vm
	entry := a.Entry
	if entry.ID != "" {
		cur, ok := vm.Library.Find(entry.ID)
		if !ok || cur.Revision != entry.Revision {
			return command.ErrStale
		}
		entry = cur
	}
	switch a.LibraryOp {
	case "list", "", "pinned":
		c.showLibraryLocked("list", library.Entry{}, "")
		vm.LibrarySheet.OpenPinned = a.LibraryOp == "pinned"
		return nil
	case "search_bodies":
		return c.searchSnippetBodiesLocked(a)
	case "review_bookmarks", "import_bookmarks":
		return c.bookmarksLocked(a)
	case "new_link", "new_snippet":
		kind := library.Quicklink
		if a.LibraryOp == "new_snippet" {
			kind = library.Snippet
		}
		c.showLibraryLocked("edit", library.Entry{Kind: kind, Enabled: true}, "")
		return nil
	case "expand", "copy", "visit", "reveal", "back", "paste", "body", "slots":
		return c.templateActionLocked(a, entry)
	case "duplicate":
		if entry.ID == "" || entry.Kind != library.Quicklink && entry.Kind != library.Snippet {
			return command.ErrUnsupported
		}
		if entry.Kind == library.Snippet {
			s := vm.LibrarySheet
			if vm.LibraryBusy || vm.TemplateBusy || vm.Library.ReadOnly || vm.Modal != ModalLibrary || s == nil || s.Page != "edit" || !s.BodyLoaded || s.Entry.ID != entry.ID || s.Entry.Revision != entry.Revision {
				return command.ErrDenied
			}
			// Copy the edited draft only after the original body was opened.
			// Keep private text private and allocate a fresh body on save.
			entry = library.Entry{Kind: library.Snippet, Enabled: true,
				Title: a.Entry.Title, Group: a.Entry.Group, Args: slices.Clone(a.Entry.Args),
				Sensitive: entry.Private() || a.Entry.Sensitive}
			if err := entry.PrepareTemplate(a.Body); err != nil {
				return err
			}
		}
		entry.ID, entry.Revision = "", ""
		entry.Pinned = false
		entry.RecordHistory = false
		entry.Aliases = nil
		c.showLibraryLocked("edit", entry, "")
		if entry.Kind == library.Snippet {
			vm.LibrarySheet.Body, vm.LibrarySheet.BodyLoaded = a.Body, true
		}
		return nil
	case "save_query":
		return c.savePresetLocked()
	case "favorite":
		item, ok := c.findItemByResultIDLocked(a.ResultID)
		if !ok {
			return command.ErrStale
		}
		entry = library.Entry{Title: item.DisplayName, Enabled: true}
		if item.Kind == model.ItemKindCommand {
			d, ok := c.Descriptor(item.TargetRef.OpaqueTargetID)
			if !ok || item.ResultID != "command:"+d.ID+":"+d.Revision {
				return command.ErrStale
			}
			if d.Source == "library" {
				entry, _ = vm.Library.Find(d.ID)
			} else {
				entry.Kind, entry.Target, entry.Identity = library.Favorite, d.ID, d.Revision
			}
		} else {
			entry.Target = itemPath(item)
			if entry.Target == "" || item.Stale || item.Offline || item.Unavailable {
				return command.ErrInvalid
			}
			entry.Kind = library.File
			if item.Kind == model.ItemKindFolder {
				entry.Kind = library.Folder
			}
		}
		if saved, ok := vm.FavoriteForResult(item); ok {
			entry = saved
		}
		c.showLibraryLocked("edit", entry, "")
		vm.LibrarySheet.fromResults = true
		if entry.Kind == library.Snippet && !entry.Private() {
			return c.templateActionLocked(Action{LibraryOp: "body"}, entry)
		}
		if entry.ID == "" && entry.Kind != library.Favorite {
			c.vm.LibrarySheet.original = item
		}
		return nil
	case "edit", "confirm":
		if entry.ID == "" {
			return command.ErrInvalid
		}
		c.showLibraryLocked(a.LibraryOp, entry, "")
		if a.LibraryOp == "edit" && entry.Kind == library.Snippet && !entry.Private() {
			return c.templateActionLocked(Action{LibraryOp: "body"}, entry)
		}
		return nil
	case "run":
		if entry.ID == "" || !entry.Enabled {
			return command.ErrInvalid
		}
		c.vm.LibrarySheet = nil
		vm.Modal = ModalNone
		return c.runLibraryLocked(entry, command.Request{ID: entry.ID, Revision: entry.Revision, Caller: command.UI})
	case "save", "delete", "pin", "toggle":
	default:
		return command.ErrUnsupported
	}
	if vm.LibraryBusy {
		return command.ErrLimit
	}
	pinFromList := a.LibraryOp == "pin" && vm.ownsLibrarySheet(a.LibraryFrom) && a.LibraryFrom.Page == "list"
	if (!pinFromList && vm.Modal != ModalLibrary) || vm.LibrarySheet == nil || vm.Library == nil || vm.Library.ReadOnly {
		return library.ErrUnavailable
	}
	sheet := vm.LibrarySheet
	if a.LibraryOp == "save" {
		if sheet.Page != "edit" || sheet.Entry.ID != a.Entry.ID || sheet.Entry.Revision != a.Entry.Revision {
			return command.ErrStale
		}
		entry = sheet.Entry
		entry.Title, entry.Aliases, entry.Pinned = a.Entry.Title, slices.Clone(a.Entry.Aliases), a.Entry.Pinned
		if entry.Kind == library.Quicklink || entry.Kind == library.Snippet {
			if entry.Kind == library.Snippet && entry.ID != "" && !sheet.BodyLoaded {
				return command.ErrDenied
			}
			entry.Template = a.Entry.Template
			entry.Group = a.Entry.Group
			entry.Sensitive = a.Entry.Sensitive
			entry.Description = a.Entry.Description
			entry.Args = slices.Clone(a.Entry.Args)
			entry.IconRef = a.Entry.IconRef
			entry.RecordHistory = a.Entry.RecordHistory
		}
		if a.NativeRoot != "" && (entry.Kind == library.File || entry.Kind == library.Folder) {
			entry.Target = filepath.Clean(a.NativeRoot)
			entry.Identity = ""
		}
	} else if a.LibraryOp == "delete" {
		if sheet.Page != "confirm" || entry.ID == "" || entry.ID != sheet.Entry.ID {
			return command.ErrInvalid
		}
	} else if entry.ID == "" {
		return command.ErrInvalid
	} else if a.LibraryOp == "pin" {
		entry.Pinned = !entry.Pinned
	} else {
		entry.Enabled = !entry.Enabled
	}
	mutation := library.Mutation{Entry: entry, Delete: a.LibraryOp == "delete"}
	if entry.Kind == library.Snippet && a.LibraryOp == "save" {
		mutation.Body = &a.Body
	}
	c.saveLibraryLocked(sheet, mutation)
	return nil
}

func fileIdentity(id platform.FileIdentity, path string) string {
	if id.IdentityStable {
		return platform.ComputeOpaqueObjectID("favorites", id, []byte(path), runtime.GOOS != "windows")
	}
	return worker.SourceRevision(id)
}
func fileEntry(e library.Entry) model.SearchItem {
	it := model.SearchItem{Kind: model.ItemKindFile, NativePath: e.Target}
	if e.Kind == library.Folder {
		it.Kind = model.ItemKindFolder
	}
	return it
}
func (c *Core) saveLibraryLocked(sheet *LibrarySheet, m library.Mutation) {
	current := c.vm.Library
	c.vm.LibraryBusy = true
	go func() {
		ctx, cancel := context.WithTimeout(c.loopCtx, 5*time.Second)
		defer cancel()
		r := &libraryReply{sheet: sheet}
		var err error
		e := &m.Entry
		if !m.Delete && (e.Kind == library.File || e.Kind == library.Folder) && e.Identity == "" {
			it := fileEntry(*e)
			if itemPath(sheet.original) == e.Target {
				it = sheet.original
			}
			var id platform.FileIdentity
			_, id, err = verifyLocal(it)
			if err == nil {
				e.Identity = fileIdentity(id, e.Target)
			}
		}
		if err == nil {
			r.catalog, r.entry, err = current.Apply(ctx, c.opts.Paths.StateDir, m)
		}
		c.emitInternal(internalEvent{kind: evLibrary, library: r, err: err})
	}()
}
func (c *Core) bookmarksLocked(a Action) error {
	vm := &c.vm
	sheet := vm.LibrarySheet
	if !vm.ownsLibrarySheet(a.LibraryFrom) {
		return command.ErrStale
	}
	if vm.LibraryBusy {
		return command.ErrLimit
	}
	if vm.Library == nil || vm.Library.ReadOnly {
		return library.ErrUnavailable
	}
	review := a.LibraryOp == "review_bookmarks"
	if review && (sheet.Page != "list" || !filepath.IsAbs(a.ImportPath)) || !review && (sheet.Page != "bookmarks" || sheet.Bookmarks == nil) {
		return command.ErrInvalid
	}
	current := vm.Library
	vm.LibraryBusy = true
	go func() {
		ctx, cancel := context.WithTimeout(c.loopCtx, 5*time.Second)
		defer cancel()
		r := &libraryReply{sheet: sheet, review: review}
		var err error
		if review {
			var data string
			data, err = capfs.ReadBookmarks(ctx, a.ImportPath, capfs.PrivatePaths(c.opts.Paths))
			if err == nil {
				r.bookmarks, err = current.ReviewBookmarks(ctx, data)
			}
		} else {
			r.catalog, err = current.ImportBookmarks(ctx, c.opts.Paths.StateDir, sheet.Bookmarks, a.Enabled)
		}
		c.emitInternal(internalEvent{kind: evLibrary, library: r, err: err})
	}()
	return nil
}

func (c *Core) finishLibraryLocked(ev internalEvent) {
	c.vm.LibraryBusy = false
	r := ev.library
	if r.review {
		// A dismissed or replaced file picker must not open a new modal.
		if !c.vm.ownsLibrarySheet(r.sheet) {
			return
		}
		if ev.err == nil {
			c.vm.Modal = ModalLibrary
			c.vm.LibrarySheet = &LibrarySheet{Page: "bookmarks", Bookmarks: r.bookmarks}
			return
		}
	}
	if ev.err != nil {
		key := "lib.invalid"
		if r.review {
			key = "web.invalid"
		}
		if (r.review || r.sheet.Bookmarks != nil) && errors.Is(ev.err, command.ErrLimit) {
			key = "web.limit"
		}
		if errors.Is(ev.err, library.ErrUnavailable) {
			key = "lib.readonly"
		}
		if c.vm.ownsLibrarySheet(r.sheet) {
			cp := *r.sheet
			cp.Error = key
			c.vm.LibrarySheet = &cp
		}
		c.setToastLocked("warning", i18n.T(c.vm.ActiveLocale, key))
		return
	}
	c.vm.Library = r.catalog
	c.rebuildCommandsLocked()
	if c.vm.CommandMode && !c.registry.Load().Route(c.vm.RawQuery).Command {
		// Editing the active alias must not send its parameters to file search.
		c.vm.RawQuery = "> "
	}
	if c.vm.Modal == ModalLibrary && c.vm.LibrarySheet == r.sheet {
		if r.sheet.fromResults && c.vm.ActiveView == ViewLauncher {
			c.vm.Modal = ModalNone
		} else {
			c.showLibraryLocked("list", library.Entry{}, "")
		}
	}
	// Keep the selection, scroll position and file query. Only local command
	// results and stars need to refresh after saving a favorite.
	if c.vm.ActiveView == ViewLauncher && c.vm.Surface == model.SurfaceSearch && !c.panelHidden {
		if c.vm.CommandMode {
			c.searchCommandsLocked()
		} else if len(c.vm.CommandResults) > 0 {
			c.vm.CommandResults = commandItems(c.uiCommandMatches(c.vm.RawQuery, 3))
			c.rebuildFlatResultsLocked()
		}
	}
	c.setToastLocked("success", i18n.T(c.vm.ActiveLocale, "lib.saved"))
}
func (c *Core) runLibraryLocked(e library.Entry, r command.Request) error {
	switch e.Kind {
	case library.Quicklink, library.Snippet:
		return c.startTemplateLocked(e, r)
	case library.Search:
		err := c.restorePresetLocked(e)
		if err != nil {
			c.showLibraryLocked("edit", e, "lib.source")
		}
		return err
	case library.Favorite:
		d, ok := c.Descriptor(e.Target)
		if !ok || d.Revision != e.Identity || d.Source == "library" || !d.Visible(command.UI) {
			c.showLibraryLocked("edit", e, "lib.changed")
			return command.ErrStale
		}
		req := command.Request{ID: d.ID, Revision: d.Revision, Caller: command.UI}
		if d.Source == "plugin" {
			return c.openPluginLocked(d, req, nil)
		}
		c.beginCommandLocked(req)
		return nil
	case library.File, library.Folder:
		c.beginCommandLocked(r)
		return nil
	}
	return command.ErrInvalid
}
func (c *Core) executeLibrary(ctx context.Context, r command.Request) (command.Outcome, error) {
	if r.Caller != command.UI {
		return command.Outcome{}, command.ErrInteractive
	}
	e, ok := c.latestSnap.Load().Library.Find(r.ID)
	if !ok || e.Revision != r.Revision || !e.Enabled {
		return command.Outcome{}, command.ErrStale
	}
	switch e.Kind {
	case library.File, library.Folder:
		path, id, err := verifyLocal(fileEntry(e))
		if err != nil || fileIdentity(id, path) != e.Identity {
			return command.Outcome{}, command.ErrStale
		}
		if err = ctx.Err(); err != nil {
			return command.Outcome{}, err
		}
		if err = c.desktop.OpenPath(ctx, path, nil); err != nil {
			return command.Outcome{}, command.ErrStale
		}
		return command.Outcome{Type: "executed"}, nil
	}
	return command.Outcome{}, command.ErrInteractive
}
