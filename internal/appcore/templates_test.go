package appcore

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
	"github.com/qiyuanhuakai/deziromenu/internal/menuapi"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

type fakeText struct {
	*mockDesktop
	reads, writes, opens atomic.Int32
	content              atomic.Value
	private              atomic.Bool
}

func (p *fakeText) ReadPlainText(context.Context, int) (string, error) {
	p.reads.Add(1)
	return "clipboard-secret", nil
}
func (p *fakeText) WritePlainText(ctx context.Context, value string, private bool) error {
	p.content.Store(value)
	p.private.Store(private)
	p.writes.Add(1)
	return ctx.Err()
}
func (p *fakeText) OpenWeb(ctx context.Context, s string) error {
	p.content.Store(s)
	p.opens.Add(1)
	return ctx.Err()
}

func TestTemplateInteractionsAndPrivacy(t *testing.T) {
	dir := t.TempDir()
	paths := persistence.Paths{StateDir: dir, ConfigFile: filepath.Join(dir, "config.toml"), AppsStateFile: filepath.Join(dir, "apps.json"), HistoryStateFile: filepath.Join(dir, "history.json")}
	d := &fakeText{mockDesktop: newMockDesktop()}
	c, err := New(CoreOptions{Desktop: d, Paths: paths, DisableReconnectLoop: true})
	if err != nil {
		t.Fatal(err)
	}
	c.Start(t.Context())
	defer c.Close()
	do := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(err)
		}
	}
	do(Action{Type: ActionOpenSearch})
	lib := func(op string, e library.Entry) { t.Helper(); do(Action{Type: ActionLibrary, LibraryOp: op, Entry: e}) }
	lib("new_snippet", library.Entry{})
	draft := c.Snapshot().LibrarySheet.Entry
	draft.Title = "private-letter"
	draft.Group = "private-group"
	draft.Aliases = []string{"mail"}
	draft.Sensitive = true
	const body = "body-secret {clipboard} {arg:person} {clipboard}"
	do(Action{Type: ActionLibrary, LibraryOp: "save", Entry: draft, Body: body})
	waitUntil(t, time.Second, func() bool { return len(c.Snapshot().Library.Entries) == 1 })
	e := c.Snapshot().Library.Entries[0]
	do(Action{Type: ActionCloseModal})
	do(Action{Type: ActionSetQuery, Query: "> private-group"})
	if len(c.Snapshot().CommandResults) != 1 {
		t.Fatal("group metadata")
	}
	do(Action{Type: ActionSetQuery, Query: "> body-secret"})
	if len(c.Snapshot().CommandResults) != 0 {
		t.Fatal("body indexed")
	}
	for _, method := range []string{"commands.list", "snippets.list", "favorites.list"} {
		v, err := c.HandleMenu(t.Context(), menuapi.Request{Method: method, Caller: command.CLI, Limit: 50})
		b, _ := json.Marshal(v)
		if err != nil || strings.Contains(string(b), "private-letter") || strings.Contains(string(b), "body-secret") {
			t.Fatal(method, err)
		}
	}
	dump, _ := json.Marshal(c.Snapshot())
	if strings.Contains(string(dump), "body-secret") {
		t.Fatal("query text exposed")
	}
	lib("run", e)
	if d.reads.Load() != 0 {
		t.Fatal("implicit clipboard read")
	}
	if c.DispatchSync(Action{Type: ActionLibrary, LibraryOp: "expand", Entry: e}) == nil || d.reads.Load() != 0 {
		t.Fatal("expanded without arguments")
	}
	do(Action{Type: ActionLibrary, LibraryOp: "expand", Entry: e, Input: map[string]any{"person": "user-secret"}})
	waitUntil(t, time.Second, func() bool { s := c.Snapshot().LibrarySheet; return s != nil && s.Page == "resolved" })
	if c.Snapshot().LibrarySheet.Preview != "" || d.reads.Load() != 1 || d.writes.Load() != 0 {
		t.Fatal("premature disclosure or copy")
	}
	lib("reveal", e)
	expected := c.Snapshot().LibrarySheet.Preview
	if !strings.Contains(expected, "clipboard-secret") {
		t.Fatal("bad expansion")
	}
	b, _ := json.Marshal(c.Snapshot())
	for _, v := range []string{"user-secret", "body-secret", "clipboard-secret"} {
		if strings.Contains(string(b), v) {
			t.Fatal("serialized template content", v, "query matches", strings.Contains(c.Snapshot().RawQuery, v))
		}
	}
	lib("copy", e)
	waitUntil(t, time.Second, func() bool { return !c.Snapshot().TemplateBusy })
	if d.content.Load() != expected || !d.private.Load() || d.reads.Load() != 1 || d.writes.Load() != 1 {
		t.Fatal("copy changed the preview")
	}
	lib("new_link", library.Entry{})
	l := c.Snapshot().LibrarySheet.Entry
	l.Title = "Browser"
	l.Template = "https://example.org/s?q={q}"
	do(Action{Type: ActionLibrary, LibraryOp: "save", Entry: l})
	waitUntil(t, time.Second, func() bool { return len(c.Snapshot().Library.Entries) == 2 })
	link := c.Snapshot().Library.Entries[1]
	lib("run", link)
	do(Action{Type: ActionLibrary, LibraryOp: "expand", Entry: link, Input: map[string]any{"q": "你 & #"}})
	waitUntil(t, time.Second, func() bool { return !c.Snapshot().TemplateBusy })
	if d.opens.Load() != 0 || c.Snapshot().LibrarySheet.Preview != "https://example.org/s?q=%E4%BD%A0+%26+%23" {
		t.Fatal("unexpected URL action")
	}
	lib("visit", link)
	waitUntil(t, time.Second, func() bool { return !c.Snapshot().TemplateBusy })
	if d.opens.Load() != 1 || d.content.Load() != "https://example.org/s?q=%E4%BD%A0+%26+%23" {
		t.Fatal("did not open exact preview")
	}
	lib("run", e)
	do(Action{Type: ActionLibrary, LibraryOp: "expand", Entry: e, Input: map[string]any{"person": "you"}})
	waitUntil(t, time.Second, func() bool { return !c.Snapshot().TemplateBusy })
	seq := c.Snapshot().PanelHideSeq
	lib("paste", e)
	waitUntil(t, time.Second, func() bool { return !c.Snapshot().TemplateBusy })
	if d.writes.Load() != 2 || c.Snapshot().PanelHideSeq != seq {
		t.Fatal("no target should only copy")
	}
	lib("run", e)
	do(Action{Type: ActionPanelHidden})
	if c.Snapshot().LibrarySheet != nil {
		t.Fatal("retained private state")
	}
}

func TestQuicklinkUsageOptIn(t *testing.T) {
	d := &fakeText{mockDesktop: newMockDesktop()}
	root := t.TempDir()
	c, err := New(CoreOptions{Desktop: d, Paths: persistence.Paths{StateDir: root, HistoryStateFile: filepath.Join(root, "history.json")}, DisableReconnectLoop: true})
	if err != nil {
		t.Fatal(err)
	}
	c.Start(t.Context())
	defer c.Close()
	do := func(a Action) {
		t.Helper()
		if err := c.DispatchSync(a); err != nil {
			t.Fatal(a.LibraryOp, err)
		}
		waitUntil(t, 3*time.Second, func() bool { v := c.Snapshot(); return !v.TemplateBusy && !v.LibraryBusy })
	}
	do(Action{Type: ActionOpenSearch})
	do(Action{Type: ActionSetHistoryEnabled, Enabled: true})
	for i := range 3 {
		do(Action{Type: ActionLibrary, LibraryOp: "new_link"})
		e := c.Snapshot().LibrarySheet.Entry
		e.Title = []string{"No stats", "Private", "ZZZ Recent"}[i]
		e.IconRef = "search"
		e.RecordHistory = i != 0
		e.Sensitive = i == 1
		e.Template = "https://example.org/?q={q}"
		do(Action{Type: ActionLibrary, LibraryOp: "save", Entry: e})
		e = c.Snapshot().Library.Entries[i]
		if e.RecordHistory != (i == 2) {
			t.Fatal("privacy setting ignored", e)
		}
		do(Action{Type: ActionLibrary, LibraryOp: "run", Entry: e})
		do(Action{Type: ActionLibrary, LibraryOp: "expand", Entry: e, Input: map[string]any{"q": "sensitive-value"}})
		if len(c.history.Snapshot(nil).RankingStats) != 0 {
			t.Fatal("recorded disabled, private, or unsubmitted link")
		}
		do(Action{Type: ActionLibrary, LibraryOp: "visit", Entry: e})
	}
	v := c.Snapshot()
	link := v.Library.Entries[2]
	stat := c.history.Snapshot(nil)
	b, _ := json.Marshal(stat)
	if len(stat.RankingStats) != 1 || stat.RankingStats["quicklink:"+link.ID].UseCount != 1 || strings.Contains(string(b), "example.org") || strings.Contains(string(b), "sensitive-value") || strings.Contains(string(b), link.Title) {
		t.Fatal("unexpected quicklink history", stat)
	}
	do(Action{Type: ActionSetQuery, Query: "> "})
	results := c.Snapshot().CommandResults
	if len(results) < 1 || results[0].DisplayName != link.Title || results[0].IconRef != "symbol:search" {
		t.Fatal("did not rank opted in link", results)
	}
	do(Action{Type: ActionSetIncognito, Enabled: true})
	do(Action{Type: ActionLibrary, LibraryOp: "run", Entry: link})
	do(Action{Type: ActionLibrary, LibraryOp: "expand", Entry: link, Input: map[string]any{"q": "sensitive-value"}})
	do(Action{Type: ActionLibrary, LibraryOp: "visit", Entry: link})
	if c.history.Snapshot(nil).RankingStats["quicklink:"+link.ID].UseCount != 1 {
		t.Fatal("private session recorded")
	}
}

func TestPrivateSlotConsentAndIndependentCopy(t *testing.T) {
	dir := t.TempDir()
	d := &fakeText{mockDesktop: newMockDesktop()}
	c, err := New(CoreOptions{Desktop: d, Paths: persistence.Paths{StateDir: dir, ConfigFile: filepath.Join(dir, "config.toml"), AppsStateFile: filepath.Join(dir, "apps.json"), HistoryStateFile: filepath.Join(dir, "history.json")}, DisableReconnectLoop: true})
	if err != nil {
		t.Fatal(err)
	}
	c.Start(t.Context())
	defer c.Close()
	op := func(name string, e library.Entry, body string) {
		t.Helper()
		if err := c.DispatchSync(Action{Type: ActionLibrary, LibraryOp: name, Entry: e, Body: body}); err != nil {
			t.Fatal(name, err)
		}
		waitUntil(t, time.Second, func() bool { v := c.Snapshot(); return !v.LibraryBusy && !v.TemplateBusy })
	}
	op("new_snippet", library.Entry{}, "")
	draft := c.Snapshot().LibrarySheet.Entry
	draft.Title = "Private slots"
	draft.Aliases = []string{"secretSlots"}
	draft.Pinned = true
	draft.Sensitive = true
	const body = "${1:private-body} ${2|private-choice,other|} ${CLIPBOARD}$0!"
	op("save", draft, body)
	e := c.Snapshot().Library.Entries[0]
	op("run", e, "")
	checkPrivate := func() {
		t.Helper()
		data, err := json.Marshal(c.Snapshot())
		if err != nil || strings.Contains(string(data), "private-body") || strings.Contains(string(data), "private-choice") || strings.Contains(string(data), "clipboard-secret") {
			t.Fatal("leaked metadata", err)
		}
	}
	if s := c.Snapshot().LibrarySheet; s.Page != "invoke" || len(s.SlotFields) != 0 || d.reads.Load() != 0 {
		t.Fatal("loaded on open")
	}
	if err := c.DispatchSync(Action{Type: ActionLibrary, LibraryOp: "expand", Entry: e}); err == nil {
		t.Fatal("missing consent")
	}
	op("slots", e, "")
	if s := c.Snapshot().LibrarySheet; len(s.SlotFields) != 2 || s.SlotFields[0].Default != "private-body" || d.reads.Load() != 0 {
		t.Fatal("invalid form")
	}
	checkPrivate()
	op("expand", e, "")
	if s := c.Snapshot().LibrarySheet; s.Preview != "" || s.Page != "resolved" || d.reads.Load() != 1 {
		t.Fatal("early preview")
	}
	op("reveal", e, "")
	if c.Snapshot().LibrarySheet.Preview != "private-body private-choice clipboard-secret!" {
		t.Fatal("resolution")
	}
	checkPrivate()
	op("edit", e, "")
	if err := c.DispatchSync(Action{Type: ActionLibrary, LibraryOp: "duplicate", Entry: e, Body: body}); err == nil {
		t.Fatal("copy without opening")
	}
	op("body", e, "")
	const copyBody = "${1:changed} $1"
	op("duplicate", e, copyBody)
	s := c.Snapshot().LibrarySheet
	if !s.BodyLoaded || s.Body != copyBody || s.Entry.ID != "" || s.Entry.BodyRef != "" || s.Entry.Pinned || !s.Entry.Private() || len(s.Entry.Aliases) != 0 {
		t.Fatal("invalid copy")
	}
	copyDraft := s.Entry
	copyDraft.Title = "Independent"
	op("save", copyDraft, s.Body)
	entries := c.Snapshot().Library.Entries
	if len(entries) != 2 || entries[0].BodyRef == entries[1].BodyRef {
		t.Fatal("overwrote original")
	}
	for i, want := range []string{body, copyBody} {
		got, err := library.ReadBody(dir, entries[i])
		if err != nil || got != want {
			t.Fatal(i, err)
		}
	}
	op("run", entries[1], "")
	if err := c.DispatchSync(Action{Type: ActionPanelHidden}); err != nil || c.Snapshot().LibrarySheet != nil {
		t.Fatal("hidden form retained", err)
	}
}
