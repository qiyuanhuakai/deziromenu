package appcore

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/capfs"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

const (
	ActionExtension ActionType = "extension"
	ModalExtensions ModalKind  = "extensions"
)

// ExtensionSheet is a host-owned immutable page. Only the foreground command
// retains arguments and navigation state. It is excluded from serialization.
type ExtensionSheet struct {
	selectionOp    *selectionOperation
	AccessChoices  []AccessChoice
	Confirm        command.Choice
	pending        *ExtensionAction
	ID, Page       string
	ProjectPath    string
	Plugin         extension.Installed
	Descriptor     command.Descriptor
	Code           string
	SourceVersion  uint64
	Sources        *extension.Sources
	Trial          *extension.TrialInfo
	Args           map[string]any
	Result         command.Outcome
	Error, Note    string
	parent         *ExtensionSheet
	targets        []model.SearchItem
	targetVersions []string
	rename         *capfs.RenamePlan
}
type ExtensionAction struct {
	copyOnce                  bool
	Files                     map[string]string
	Access                    AccessChange
	Conflicts                 map[string]bool
	Session, Revision         string
	Development               bool
	Op, Sheet, ID, Code, Path string
	Manifest                  extension.Manifest
	Change                    extension.Change
	Args                      map[string]any
	ItemID, ActionID          string
	ItemIDs                   []string
}
type extensionReply struct {
	seq       uint64
	next      *ExtensionSheet
	note      string
	renameJob bool
	receipt   *capfs.RenamePlan
}
type extensionJob func(context.Context) (*ExtensionSheet, error)

func (s *ExtensionSheet) ParentID() string {
	if s != nil && s.parent != nil {
		return s.parent.ID
	}
	return ""
}

func (s *ExtensionSheet) TargetCount() int { return len(s.targets) }

func (s *ExtensionSheet) CanGoBack() bool { return s != nil && s.parent != nil }

func (c *Core) loadExtensionsLocked() {
	state := c.opts.Paths.StateDir
	if c.opts.ElevatedHost {
		state = ""
	}
	c.extensions = extension.Open(state, capfs.PrivatePaths(c.opts.Paths), c.workers)
	c.vm.Extensions = c.extensions.Snapshot()
	c.vm.FilterBar = c.vm.Extensions.FilterBar()
}
func (c *Core) cancelExtensionLocked() {
	c.extSeq++
	if c.extCancel != nil {
		c.extCancel()
		c.extCancel = nil
	}
	c.vm.ExtensionBusy = false
}
func (c *Core) closeExtensionsLocked() {
	c.cancelExtensionLocked()
	c.vm.ExtensionSheet = nil
	if c.vm.Modal == ModalExtensions {
		c.vm.Modal = ModalNone
	}
}
func (c *Core) showExtensionLocked(s *ExtensionSheet) {
	c.cancelExtensionLocked()
	c.vm.Modal = ModalExtensions
	if s.Page == "manage" || s.Page == "permissions" {
		if current, ok := c.extensions.Snapshot().Find(s.Plugin.Manifest.ID); ok {
			next := *s
			next.Plugin = current
			s = &next
		} else {
			s = &ExtensionSheet{Page: "list"}
		}
	}
	if s.ID == "" {
		s.ID = uuid.NewString()
	}
	if s.parent != nil && s.parent.ID == "" {
		p := *s.parent
		p.ID = uuid.NewString()
		s.parent = &p
	}
	c.vm.ExtensionSheet = s
}
func (c *Core) extensionJobLocked(run extensionJob) {
	c.cancelExtensionLocked()
	seq := c.extSeq
	ctx, cancel := context.WithTimeout(c.loopCtx, 8*time.Second)
	c.extCancel = cancel
	c.vm.ExtensionBusy = true
	go func() {
		defer cancel()
		next, e := run(ctx)
		c.emitInternal(internalEvent{kind: evExtension, extension: &extensionReply{seq: seq, next: next}, err: e})
	}()
}
func extensionError(e error) string {
	if e == nil {
		return ""
	}
	if errors.Is(e, context.DeadlineExceeded) {
		return "TIMEOUT"
	}
	if errors.Is(e, context.Canceled) {
		return "CANCELLED"
	}
	for _, s := range []string{"PROJECT_UNAVAILABLE", "COPY_EXISTS", "BAD_IMAGE", "TOOL_UNAVAILABLE", "MCP_POLICY_UNAVAILABLE", "PERMISSION_REQUIRED", "BUDGET_EXCEEDED", "INVALID_PACKAGE", "INVALID_MANIFEST", "EXTENSIONS_READ_ONLY", "UNSUPPORTED", "INVALID_ARGUMENT", "REQUIRES_INTERACTION", "TARGET_CHANGED", "LUA_SYNTAX", "LUA_ERROR", "LUA_HANDLER_MISSING", "WORKER_UNAVAILABLE", "INDEX_UNAVAILABLE", "LUA_RUNTIME", "PLUGIN_API_MISMATCH"} {
		if strings.HasPrefix(e.Error(), s) {
			if s == "LUA_SYNTAX" || s == "LUA_ERROR" || s == "INVALID_ARGUMENT" || s == "REQUIRES_INTERACTION" {
				return string([]rune(e.Error())[:min(len([]rune(e.Error())), 512)])
			}
			return s
		}
	}
	return "ERROR"
}
func (c *Core) finishExtensionLocked(r *extensionReply, err error) bool {
	fresh := c.extensions.Snapshot()
	previous := c.vm.Extensions
	changed := previous != fresh
	revised := !previous.SameRevisions(fresh)
	c.vm.Extensions = fresh
	if revised {
		if notify := c.opts.OnCommandShortcuts; notify != nil {
			old, now := previous.Shortcuts(), fresh.Shortcuts()
			if !slices.Equal(old, now) {
				notify(now)
			}
		}
		c.vm.FilterBar = fresh.FilterBar()
		c.rebuildCommandsLocked()
		if c.vm.Surface == model.SurfaceSearch && !c.panelHidden && c.vm.RawQuery != "" {
			c.recomputeQueryLocked()
		}
	}
	if c.access != nil && c.vm.Access != c.access.Snapshot() {
		changed = true
		c.vm.Access = c.access.Snapshot()
	}
	if r != nil && r.renameJob {
		// Retain a receipt even when the window was hidden mid-operation.
		c.renameBusy = false
		if r.next != nil && (r.receipt != nil || r.next.rename.Undo() || r.next.rename.Moved() > 0) {
			c.lastRename = r.receipt
			c.vm.CanUndoRename = r.receipt != nil
		}
		if r.next != nil && r.next.rename.Moved() > 0 && !c.panelHidden && c.vm.Surface == model.SurfaceSearch {
			c.recomputeQueryLocked()
		}
		changed = true
	}
	if c.vm.ExtensionSheet == nil || c.vm.Modal != ModalExtensions {
		return changed
	}
	// A revocation can arrive after the worker's final check but before
	// the queued reply. Never render its result or leave the old actions
	// enabled. Undo/rename reports belong to the host and survive revocation.
	page := c.vm.ExtensionSheet
	if page.Page == "confirm_action" && page.parent != nil {
		page = page.parent
	}
	if page.Descriptor.ID != "" && page.Page != "shortcut" && !(r != nil && r.renameJob && r.seq == c.extSeq && r.next != nil) {
		if i, _, ok := fresh.Lookup(page.Descriptor.ID); !ok || i.Revision != page.Descriptor.Revision {
			next := managePage(c.extensions, page.Plugin.Manifest.ID, "")
			next.Error = extensionError(command.ErrStale)
			c.showExtensionLocked(next)
			return true
		}
	}
	if r == nil || r.seq != c.extSeq {
		return changed
	}
	c.cancelExtensionLocked()
	if err != nil {
		s := *c.vm.ExtensionSheet
		s.Error = extensionError(err)
		if s.Page == "edit" || s.Page == "workspace" {
			s.Trial = nil
			s.Result = command.Outcome{}
		}
		// The approval page uses Note as the bound capability for retry.
		if s.Page != "approve" {
			s.Note = ""
		}
		if revised && s.Plugin.Manifest.ID != "" {
			if i, ok := fresh.Find(s.Plugin.Manifest.ID); ok {
				s = ExtensionSheet{Page: "manage", Plugin: i, Error: s.Error}
			}
		}
		c.showExtensionLocked(&s)
		return true
	}
	if r.next == nil {
		c.closeExtensionsLocked()
		return true
	}
	c.showExtensionLocked(r.next)
	return true
}
func editor(man extension.Manifest, code string) *ExtensionSheet {
	return &ExtensionSheet{Page: "edit", Code: code, Plugin: extension.Installed{Version: extension.Version{Manifest: man, User: true}}}
}
func (c *Core) extensionActionLocked(a ExtensionAction) error {
	s := c.vm.ExtensionSheet
	if a.Op == "shortcut_status" {
		c.vm.ShortcutConflicts = a.Conflicts
		return nil
	}
	if a.Sheet != "" && (s == nil || s.ID != a.Sheet) {
		return command.ErrStale
	}
	if a.Op == "back" {
		if s != nil && s.parent != nil {
			c.showExtensionLocked(s.parent)
		} else {
			c.closeExtensionsLocked()
		}
		return nil
	}
	if a.Op == "cancel" {
		if s != nil && s.Page == "rename_preview" && c.renameBusy && c.extCancel != nil {
			c.extCancel()
			return nil
		}
		c.cancelExtensionLocked()
		if s != nil && (s.Page == "invoke" || s.Page == "result" || s.Page == "query" || s.Page == "edit" || s.Page == "workspace") {
			copy := *s
			copy.Trial = nil
			copy.Note = "ext.cancelled"
			copy.Error = ""
			c.vm.ExtensionSheet = &copy
		}
		return nil
	}
	if a.Op == "query" {
		if s == nil || a.Sheet == "" || s.Page != "query" || c.vm.Modal != ModalExtensions {
			return command.ErrDenied
		}
		c.scheduleQueryLocked(s, a.Args)
		return nil
	}
	if c.vm.ExtensionBusy {
		return command.ErrLimit
	}
	mgr := c.extensions
	if c.opts.ElevatedHost {
		c.showExtensionLocked(&ExtensionSheet{Page: "privileged"})
		return command.ErrDenied
	}
	switch a.Op {
	case "builtins", "guide", "templates":
		page := &ExtensionSheet{Page: a.Op}
		if s != nil && a.Sheet != "" && (s.Page == "list" || s.Page == "guide") && s.Page != a.Op {
			page.parent = s
		}
		c.showExtensionLocked(page)
		return nil
	case "access":
		c.showExtensionLocked(&ExtensionSheet{Page: "access", AccessChoices: c.accessChoicesLocked()})
		return nil
	case "access_change":
		if a.Sheet == "" {
			return command.ErrDenied
		}
		return c.changeAccessLocked(s, a.Access)
	case "hotkey":
		if c.vm.Modal != ModalNone || c.panelHidden || !c.vm.PanelVisible {
			return command.ErrDenied
		}
		i, cmd, ok := mgr.Snapshot().Lookup(a.ID)
		if !ok || a.Code == "" || i.Combo(a.ID) != a.Code {
			return command.ErrStale
		}
		d := i.Descriptor(cmd)
		return c.openPluginLocked(d, command.Request{ID: d.ID, Revision: i.Revision, Caller: command.UI}, nil)
	case "context":
		return c.openResultActionLocked(a)
	case "", "list":
		c.showExtensionLocked(&ExtensionSheet{Page: "list"})
		return nil
	case "new":
		m, src, err := extension.ScriptTemplate(a.ID)
		if err != nil {
			return err
		}
		if a.ID != "" {
			m.Name = i18n.T(c.vm.ActiveLocale, "script.template."+a.ID)
			m.Commands[0].Title = m.Name
		}
		n := editor(m, src)
		n.parent = &ExtensionSheet{Page: "list"}
		if s != nil && (s.Page == "guide" || s.Page == "templates") {
			n.parent = s
		}
		c.showExtensionLocked(n)
		return nil
	case "import":
		if s == nil || s.Page != "list" {
			return command.ErrDenied
		}
		c.extensionJobLocked(func(ctx context.Context) (*ExtensionSheet, error) {
			source, e := extension.ImportSource(a.Path)
			if e != nil {
				return nil, e
			}
			n := editor(extension.NewScript(), source)
			n.parent = s
			return n, nil
		})
		return nil
	case "manage":
		i, ok := mgr.Snapshot().Find(a.ID)
		if !ok {
			return command.ErrStale
		}
		parent := &ExtensionSheet{Page: "list"}
		if s != nil && s.Page == "builtins" {
			parent = s
		}
		c.showExtensionLocked(&ExtensionSheet{Page: "manage", Plugin: i, parent: parent})
		return nil
	}
	if a.Op == "inspect_builtin" && s == nil && a.Sheet == "" && c.vm.ActiveView == ViewSettings && c.vm.Modal == ModalNone {
		c.showExtensionLocked(&ExtensionSheet{Page: "builtins"})
		s = c.vm.ExtensionSheet
		a.Sheet = s.ID
	}
	if s == nil || c.vm.Modal != ModalExtensions || a.Sheet == "" {
		return command.ErrDenied
	}
	i := s.Plugin
	switch a.Op {
	case "undo_rename":
		return c.reviewUndoLocked(s)
	case "apply_selection":
		return c.applySelectionLocked(s)
	case "apply_rename":
		return c.applyRenameLocked(s)
	case "create_project":
		if s.Page != "guide" {
			return command.ErrDenied
		}
		c.extensionJobLocked(func(ctx context.Context) (*ExtensionSheet, error) {
			path, err := extension.CreateStarter(ctx, a.Path)
			if err != nil {
				return nil, err
			}
			return &ExtensionSheet{Page: "project", ProjectPath: path, parent: s}, nil
		})
	case "inspect", "inspect_builtin":
		if a.Op == "inspect_builtin" {
			if s.Page != "builtins" {
				return command.ErrDenied
			}
		} else if s.Page != "list" && s.Page != "project" && (s.Page != "manage" || i.User) {
			return command.ErrDenied
		}
		c.extensionJobLocked(func(ctx context.Context) (*ExtensionSheet, error) {
			var v extension.Version
			var e error
			switch {
			case a.Op == "inspect_builtin":
				v, e = extension.InspectBuiltin(ctx, a.ID, c.workers)
			case s.Page == "project":
				v, e = extension.Inspect(ctx, s.ProjectPath, false, c.workers)
			default:
				v, e = extension.Inspect(ctx, a.Path, a.Development, c.workers)
			}
			if e != nil {
				return nil, e
			}
			if s.Page == "manage" && i.Manifest.ID != v.Manifest.ID {
				return nil, command.ErrStale
			}
			next := extension.Installed{Version: v}
			if old, ok := mgr.Snapshot().Find(v.Manifest.ID); ok {
				if old.User || s.Page == "manage" && i.Revision != old.Revision {
					return nil, command.ErrStale
				}
				next.Revision = old.Revision
				next.Previous = &old.Version
			}
			return &ExtensionSheet{Page: "review", Plugin: next, parent: s}, nil
		})
	case "accept_package":
		if s.Page != "review" || i.User {
			return command.ErrDenied
		}
		c.extensionJobLocked(func(ctx context.Context) (*ExtensionSheet, error) {
			if e := mgr.Accept(ctx, i.Version, i.Revision); e != nil {
				return nil, e
			}
			return managePage(mgr, i.Manifest.ID, "ext.saved"), nil
		})
	case "source", "copy_source":
		return c.openSourceLocked(s, a.Op == "copy_source")
	case "project_check", "project_test", "project_save":
		return c.editProjectLocked(s, a)
	case "edit":
		if s.Page != "manage" || !i.User {
			return command.ErrDenied
		}
		if i.Project {
			return c.openSourceLocked(s, false)
		}
		c.extensionJobLocked(func(ctx context.Context) (*ExtensionSheet, error) {
			src, e := mgr.ReadScript(ctx, i)
			if e != nil {
				return nil, e
			}
			return &ExtensionSheet{Page: "edit", Plugin: i, Code: src, parent: s}, nil
		})
	case "export_source", "load_source":
		if s.Page != "edit" || !i.User {
			return command.ErrDenied
		}
		c.extensionJobLocked(func(ctx context.Context) (*ExtensionSheet, error) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			next := *s
			next.Error = ""
			next.Trial = nil
			next.Result = command.Outcome{}
			if a.Op == "export_source" {
				next.Note = "ext.written"
				if extension.ExportSource(a.Path, a.Code) != nil {
					next.Note = "ext.writeFailed"
				}
			} else {
				code, err := extension.ImportSource(a.Path)
				if err != nil {
					next.Note = "ext.loadFailed"
				} else {
					next.Code = code
					next.SourceVersion++
					next.Note = "ext.loaded"
				}
			}
			return &next, nil
		})
	case "check", "test", "save":
		if s.Page != "edit" || !i.User || i.Project || i.Manifest.ID != a.Manifest.ID {
			return command.ErrDenied
		}
		lang := string(c.vm.ActiveLocale)
		c.extensionJobLocked(func(ctx context.Context) (*ExtensionSheet, error) {
			p, e := extension.Script(a.Manifest, []byte(a.Code))
			if e != nil {
				return nil, e
			}
			result := *s
			result.Error = ""
			result.Note = ""
			result.Result = command.Outcome{}
			result.Trial = nil
			switch a.Op {
			case "check":
				if e = p.Validate(ctx, c.workers); e == nil {
					result.Note = "ext.valid"
				}
			case "test":
				result.runTrial(ctx, c, p, p.Manifest.Commands[0].ID, a.Args, lang)
			case "save":
				if e = mgr.Install(ctx, p, i.Revision); e == nil {
					return managePage(mgr, i.Manifest.ID, "ext.saved"), nil
				}
			}
			return &result, e
		})
	case "shortcut":
		if s.Page != "manage" || !i.Enabled {
			return command.ErrDenied
		}
		d, ok := c.Descriptor(a.ID)
		if !ok || d.Revision != i.Revision || !d.Visible(command.UI) {
			return command.ErrStale
		}
		c.showExtensionLocked(&ExtensionSheet{Page: "shortcut", Plugin: i, Descriptor: d, parent: s})
	case "remove_prompt", "permissions", "settings", "approve":
		if s.Page != "manage" && s.Page != "permissions" {
			return command.ErrDenied
		}
		next := &ExtensionSheet{Page: a.Op, Plugin: i, parent: s}
		if a.Op == "approve" {
			if slices.ContainsFunc(i.Manifest.Permissions, func(p extension.Permission) bool {
				return p.Scope == "selection" && p.Capability == a.Change.Capability
			}) || !slices.Contains(i.Manifest.PermissionNames(), a.Change.Capability) {
				return command.ErrDenied
			}
			next.Note = a.Change.Capability
		}
		c.showExtensionLocked(next)
	case "change":
		ch := a.Change
		ch.ID = i.Manifest.ID
		ch.Revision = i.Revision
		switch ch.Operation {
		case "enable", "disable", "rollback", "revoke":
			if s.Page != "manage" && s.Page != "permissions" {
				return command.ErrDenied
			}
		case "shortcut":
			if s.Page != "shortcut" {
				return command.ErrDenied
			}
			ch.Shortcut.ID = s.Descriptor.ID
			combo := extension.NormalizeCombo(ch.Shortcut.Combo)
			keys := []model.HotkeyBinding{c.vm.SearchHotkey, c.vm.LaunchpadHotkey}
			if c.vm.TaskbarResident && !c.config.Startup.DisableFloatingHotkey {
				keys = append(keys, c.config.Startup.FloatingHotkey)
			}
			for _, key := range keys {
				if combo != "" && key.Trigger == model.HotkeyTriggerCombo && combo == extension.NormalizeCombo(key.Combo) {
					n := *s
					n.Error = "HOTKEY_CONFLICT"
					c.showExtensionLocked(&n)
					return nil
				}
			}
		case "settings":
			if s.Page != "settings" {
				return command.ErrDenied
			}
		case "remove":
			if s.Page != "remove_prompt" {
				return command.ErrDenied
			}
		case "grant":
			if s.Page != "approve" || ch.Capability != s.Note {
				return command.ErrDenied
			}
		default:
			return command.ErrInvalid
		}
		c.extensionJobLocked(func(ctx context.Context) (*ExtensionSheet, error) {
			if e := mgr.Change(ctx, ch); e != nil {
				return nil, e
			}
			if ch.Operation == "remove" {
				return &ExtensionSheet{Page: "list"}, nil
			}
			return managePage(mgr, ch.ID, ""), nil
		})
	case "run":
		if s.Page != "manage" {
			return command.ErrDenied
		}
		d, ok := c.Descriptor(a.ID)
		if !ok || !d.Visible(command.UI) || d.Revision != i.Revision {
			return command.ErrStale
		}
		return c.openPluginLocked(d, command.Request{ID: d.ID, Revision: d.Revision, Caller: command.UI}, s)
	case "submit", "event":
		if s.Page != "invoke" && s.Page != "result" && s.Page != "query" {
			return command.ErrDenied
		}
		if (s.Page == "invoke") != (a.Op == "submit") {
			return command.ErrDenied
		}
		if a.Op == "event" {
			if s.Page == "query" && (a.Session == "" || a.Session != s.Result.Session) {
				return command.ErrStale
			}
			choice, err := extension.Choice(&s.Result, command.Request{Session: s.Result.Session, ItemID: a.ItemID, ActionID: a.ActionID, Caller: command.UI})
			if err != nil {
				return err
			}
			switch choice.Kind {
			case "open.file", "open.url", "open.app", "clipboard.write_text":
				c.showExtensionLocked(&ExtensionSheet{Plugin: s.Plugin, Page: "confirm_action", parent: s, Confirm: choice, pending: &a})
				return nil
			}
		}
		c.startPluginLocked(s, a)
	case "accept_action", "copy_once":
		if s.Page != "confirm_action" || s.parent == nil || s.pending == nil {
			return command.ErrStale
		}
		accepted := *s.pending
		if a.Op == "copy_once" {
			if s.Confirm.Kind != "clipboard.write_text" || !slices.Contains(s.Plugin.Manifest.PermissionNames(), "clipboard.write") || c.panelHidden {
				return command.ErrDenied
			}
			accepted.copyOnce = true
		}
		c.startPluginLocked(s.parent, accepted)
	default:
		return command.ErrUnsupported
	}
	return nil
}
func managePage(mgr *extension.Manager, id, note string) *ExtensionSheet {
	v, ok := mgr.Snapshot().Find(id)
	if !ok {
		return &ExtensionSheet{Page: "list"}
	}
	return &ExtensionSheet{Page: "manage", Plugin: v, Note: note, parent: &ExtensionSheet{Page: "list"}}
}
func (c *Core) openPluginLocked(d command.Descriptor, req command.Request, parent *ExtensionSheet) error {
	i, _, ok := c.extensions.Snapshot().Lookup(d.ID)
	if !ok || i.Revision != d.Revision || !d.Visible(command.UI) {
		return command.ErrStale
	}
	c.cancelCommandLocked()
	s := &ExtensionSheet{Page: "invoke", Plugin: i, Descriptor: d, Args: req.Args, parent: parent}
	if d.Kind == command.Query && len(d.Args) == 1 && d.Args[0].Type == "text" {
		s.Page = "query"
		c.showExtensionLocked(s)
		c.scheduleQueryLocked(s, req.Args)
		return nil
	}
	c.showExtensionLocked(s)
	if len(d.Args) == 0 {
		c.startPluginLocked(s, ExtensionAction{})
	}
	return nil
}
func (c *Core) startPluginLocked(s *ExtensionSheet, a ExtensionAction) {
	loc := string(c.vm.ActiveLocale)
	req := command.Request{ID: s.Descriptor.ID, Revision: s.Plugin.Revision, Caller: command.UI, Args: a.Args}
	inv := extension.Invocation{Request: req, Language: loc, CopyOnce: a.copyOnce}
	if s.Page == "result" || s.Page == "query" {
		inv.Page = &s.Result
		inv.Session = s.Result.Session
		inv.ItemID = a.ItemID
		inv.ActionID = a.ActionID
	}
	c.extensionJobLocked(func(ctx context.Context) (*ExtensionSheet, error) {
		revisions := make([]string, len(s.targets))
		identities := make([]platform.FileIdentity, len(s.targets))
		for n, it := range s.targets {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			var revision string
			if n < len(s.targetVersions) {
				revision = s.targetVersions[n]
			}
			value, next, err := selectedReference(it, revision, &identities[n])
			if err != nil {
				return nil, err
			}
			if n == 0 {
				inv.Selected = value
			}
			inv.Selection = append(inv.Selection, value)
			revisions[n] = next
		}
		out, e := c.runPlugin(ctx, inv)
		if e != nil {
			return nil, e
		}
		if out.Type == "executed" || out.Type == "notification" {
			if out.Type == "notification" {
				out.Type = "text"
			} else if inv.Page != nil {
				done := *s
				done.Note = "ext.done"
				done.Error = ""
				return &done, nil
			} else {
				return &ExtensionSheet{Page: "result", Descriptor: s.Descriptor, Plugin: s.Plugin, Note: "ext.done", parent: s.parent}, nil
			}
		}
		parent := s
		if s.Page == "invoke" && len(s.Descriptor.Args) == 0 {
			parent = s.parent
		}
		depth := 0
		for v := parent; v != nil; v = v.parent {
			depth++
		}
		if depth >= 12 {
			return nil, command.ErrLimit
		}
		if out.Type == "image_copy" || out.Type == "project" {
			return c.planSelection(ctx, s, identities, out, parent)
		}
		if out.Type == "rename" {
			return c.planRenames(ctx, s, identities, revisions, out.Names, parent)
		}
		return &ExtensionSheet{Page: "result", Plugin: s.Plugin, Descriptor: s.Descriptor, Result: out, parent: parent, targets: s.targets, targetVersions: revisions}, nil
	})
}
func (c *Core) externalPlugin(ctx context.Context, d command.Descriptor, r command.Request) (command.Outcome, error) {
	if r.Caller != command.CLI && r.Caller != command.MCP {
		return command.Outcome{}, command.ErrDenied
	}
	r.Revision = d.Revision
	loc := ""
	if snap := c.latestSnap.Load(); snap != nil {
		loc = string(snap.ActiveLocale)
	}
	out, e := c.runPlugin(ctx, extension.Invocation{Request: r, Language: loc})
	if e != nil {
		return command.Outcome{}, e
	}
	if out.Type == "form" || out.Type == "buttons" || out.Type == "actions" {
		return command.Outcome{Type: "requires_interaction"}, nil
	}
	out.Session = ""
	return out, nil
}
