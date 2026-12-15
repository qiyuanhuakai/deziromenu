package mygoui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestPrimaryTabsCommandInputAndLayout(t *testing.T) {
	core := newTestCore(t)
	var changes []bool
	l := NewLauncherUI(core, HostHooks{OnCompactChanged: func(on bool) { changes = append(changes, on) }})
	t.Cleanup(l.Close)
	tt := ui.NewTester(l.Render, 920, 640)
	t.Cleanup(tt.Close)
	for _, a := range []appcore.Action{{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}}, {Type: appcore.ActionOpenSearch}, {Type: appcore.ActionSetScope, Scope: model.ScopeApps}, {Type: appcore.ActionSetQuery, Query: "visual"}} {
		if err := core.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	tr := func(k string) string { return i18n.T(core.Snapshot().ActiveLocale, k) }
	click := func(k string) {
		t.Helper()
		if e := tt.Click(tr(k)); e != nil {
			t.Fatalf("click %s: %v", k, e)
		}
		tt.Frame()
	}
	vm := l.vm.Peek
	wait := func(label string, pred func() bool) { t.Helper(); waitForCond(t, tt, label, pred); tt.Frame() }
	wait("initial search", func() bool { return vm().RawQuery == "visual" })
	click("lib.title")
	wait("non-modal favorites", func() bool {
		return vm().ActiveView == appcore.ViewLibrary && vm().Modal == appcore.ModalNone && vm().LibrarySheet != nil && tt.Focused(tr("lib.filter"))
	})
	click("nav.settings")
	wait("settings", func() bool { return vm().ActiveView == appcore.ViewSettings })
	click("nav.back")
	wait("settings return", func() bool { return vm().ActiveView == appcore.ViewLibrary })
	click("cmd.title")
	wait("commands", func() bool { return vm().CommandPage && vm().CommandMode && tt.Focused(tr("cmd.filter")) })
	tt.Type("core.layout.compact")
	wait("search commands without a prefix", func() bool { return vm().RawQuery == "> core.layout.compact" && len(vm().CommandResults) == 1 })
	click("surface.search")
	wait("restore scope and query", func() bool { return !vm().CommandMode && vm().Scope == model.ScopeApps && vm().RawQuery == "visual" })
	click("surface.launchpad")
	wait("launchpad", func() bool { return vm().Surface == model.SurfaceLaunchpad })
	click("cmd.title")
	wait("command input", func() bool { return vm().CommandPage && tt.Focused(tr("cmd.filter")) })
	tt.Type("core.layout.compact")
	wait("single command", func() bool { return len(vm().CommandResults) == 1 })
	click("lib.add")
	wait("favorite the selected command", func() bool {
		return vm().Modal == appcore.ModalLibrary && vm().LibrarySheet.Entry.Target == "core.layout.compact"
	})
	tt.Key(0, ui.KeyEscape)
	wait("cancel star in place", func() bool {
		return vm().Modal == appcore.ModalNone && vm().CommandPage && vm().ActiveView == appcore.ViewLauncher
	})
	click("lib.add")
	wait("reopen favorite", func() bool { return vm().Modal == appcore.ModalLibrary })
	click("modal.save")
	wait("save star in place", func() bool {
		return vm().Modal == appcore.ModalNone && vm().CommandPage && vm().ActiveView == appcore.ViewLauncher && len(vm().Library.Entries) == 1
	})
	click("context.menu.more")
	wait("favorite in the result menu", func() bool {
		return len(vm().FlatResults) == 1 && l.contextMenuSignal("more:"+vm().FlatResults[0].ResultID).Peek()
	})
	var editCount int
	for _, label := range tt.Texts() {
		if label == tr("lib.edit") {
			editCount++
		}
	}
	if editCount < 2 || tt.HasExactText(tr("lib.add")) {
		t.Fatalf("the star and its menu should both edit the saved command: %v", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	wait("dismiss only the result menu", func() bool {
		return vm().CommandPage && !l.contextMenuSignal("more:"+vm().FlatResults[0].ResultID).Peek()
	})
	click("lib.edit")
	wait("edit existing star", func() bool {
		return vm().Modal == appcore.ModalLibrary && vm().LibrarySheet.Entry.ID == vm().Library.Entries[0].ID
	})
	click("modal.cancel")
	wait("return from favorite", func() bool { return vm().Modal == appcore.ModalNone && vm().CommandPage })
	click("cmd.compact")
	wait("command clicked", func() bool { return vm().CompactCollapsed() && len(changes) > 0 && changes[len(changes)-1] })
	click("cmd.expand")
	wait("expand clicked", func() bool { return vm().CompactExpanded && !changes[len(changes)-1] })
	tt.Key(0, ui.KeyEscape)
	wait("collapse by Esc", func() bool { return vm().CompactCollapsed() })
	tt.Type("a")
	wait("first search letter", func() bool { return vm().RawQuery == "a" && !vm().CompactCollapsed() })
	tt.Type("bc")
	wait("continue unselected", func() bool { return vm().RawQuery == "abc" })
	tt.Key(0, ui.KeyEscape)
	wait("clear query", func() bool { return vm().CompactCollapsed() })
	tt.Type(">")
	wait("type the command prefix", func() bool { return vm().CommandMode && !vm().CompactCollapsed() })
	tt.Type(" core.layout.full")
	wait("type > inside compact", func() bool { return vm().CommandMode && !vm().CompactCollapsed() && len(vm().CommandResults) == 1 })
	tt.Key(0, ui.KeyEnter)
	wait("full panel", func() bool { return !vm().Config.Appearance.CompactSearch && !vm().CommandMode && vm().RawQuery == "" })
}

func TestFavoritesGuidedCreationAndPin(t *testing.T) {
	for _, topic := range []string{"snippet", "link"} {
		t.Run(topic, func(t *testing.T) {
			core := newTestCore(t)
			l := NewLauncherUI(core, HostHooks{})
			t.Cleanup(l.Close)
			tt := ui.NewTester(l.Render, 760, 540)
			t.Cleanup(tt.Close)
			for _, a := range []appcore.Action{{Type: appcore.ActionCompleteOnboarding, Onboarding: &appcore.OnboardingInput{}}, {Type: appcore.ActionOpenSearch}, {Type: appcore.ActionLibrary}} {
				if err := core.DispatchSync(a); err != nil {
					t.Fatal(err)
				}
			}
			tr := func(k string) string { return i18n.T(core.Snapshot().ActiveLocale, k) }
			click := func(k string) {
				t.Helper()
				if e := tt.Click(tr(k)); e != nil {
					t.Fatalf("click %s: %v", k, e)
				}
				tt.Frame()
			}
			vm := l.vm.Peek
			wait := func(label string, pred func() bool) { t.Helper(); waitForCond(t, tt, label, pred); tt.Frame() }
			wait("favorites", func() bool { return vm().ActiveView == appcore.ViewLibrary && l.libraryDraft != nil })
			click("guide.title")
			wait("guide", func() bool { return vm().ExtensionSheet != nil && vm().ExtensionSheet.Page == "guide" })
			kind, key, alias, value := library.Quicklink, "tpl.newLink", "wiki", "Go"
			if topic == "snippet" {
				kind, key, alias, value = library.Snippet, "tpl.newSnippet", "hi", "Ada"
				click("lib.snippet")
			}
			click(key)
			wait("editor", func() bool {
				return vm().Modal == appcore.ModalLibrary && l.libraryDraft != nil && l.libraryDraft.kind == kind
			})
			click("guide.sample")
			if l.libraryDraft.aliases.Peek() != alias {
				t.Fatal("wrong sample")
			}
			click("modal.save")
			wait("saved", func() bool {
				return vm().Modal == appcore.ModalNone && len(vm().Library.Entries) == 1 && l.libraryDraft != nil && l.libraryDraft.page == "list"
			})
			tt.Key(ui.Ctrl, ui.KeyL)
			wait("focus filter", func() bool { return tt.Focused(tr("lib.filter")) })
			tt.Type(alias)
			wait("type into filter", func() bool { return l.libraryDraft.filter.Peek() == alias })
			click("lib.pin")
			wait("pinned", func() bool { return vm().Library.Entries[0].Pinned })
			click("action.edit")
			wait("editor reopened", func() bool { return vm().Modal == appcore.ModalLibrary })
			if kind == library.Snippet {
				wait("snippet loaded", func() bool {
					f := l.libraryDraft
					return f != nil && f.template != nil && f.template.loaded && vm().LibrarySheet.BodyLoaded
				})
				body := l.libraryDraft.template.body
				if body.Peek() == "" || body.Peek() != vm().LibrarySheet.Body {
					t.Fatal("missing saved snippet body")
				}
				body.Set("unsaved text")
				l.applySnapshotOnUI(core.Snapshot())
				tt.Frame()
				if l.libraryDraft.template.body.Peek() != "unsaved text" {
					t.Fatal("snapshot overwrote a local edit")
				}
			}
			click("modal.cancel")
			wait("same filter after closing", func() bool {
				return vm().Modal == appcore.ModalNone && l.libraryDraft != nil && l.libraryDraft.filter.Peek() == alias
			})
			click("surface.launchpad")
			wait("launchpad shortcut bar", func() bool { return vm().Surface == model.SurfaceLaunchpad && vm().ActiveView == appcore.ViewLauncher })
			click("lib.pins")
			wait("all pinned items", func() bool {
				return vm().ActiveView == appcore.ViewLibrary && l.libraryDraft != nil && l.libraryDraft.category.Peek() == "pinned"
			})
			click("cmd.title")
			wait("command field", func() bool { return tt.Focused(tr("cmd.filter")) })
			tt.Type(alias + " " + value)
			wait("one alias result", func() bool { return len(vm().CommandResults) == 1 })
			tt.Key(0, ui.KeyEnter)
			wait("invocation", func() bool { return vm().Modal == appcore.ModalLibrary && vm().LibrarySheet.Page == "invoke" })
			click("tpl.expand")
			wait("resolved example", func() bool {
				return vm().LibrarySheet != nil && vm().LibrarySheet.Page == "resolved" && strings.Contains(vm().LibrarySheet.Preview, value)
			})
		})
	}
}
