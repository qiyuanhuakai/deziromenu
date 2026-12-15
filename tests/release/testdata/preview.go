//go:build linux

// Copied into the verified source archive of the previous release. The old
// implementation writes the fixture and verifies it after the new menu exits.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/library"
	"github.com/qiyuanhuakai/deziromenu/internal/mcppolicy"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

func must(e error) {
	if e != nil {
		panic(e)
	}
}

func assert(b bool, msg string) {
	if !b {
		panic(msg)
	}
}

func main() {
	assert(len(os.Args) == 3 && (os.Args[1] == "seed" || os.Args[1] == "read"), "expected seed|read and a profile path")
	assert(os.Getenv("PREV") == model.AppVersion, "wrong previous source")
	ctx := context.Background()
	root := os.Args[2]
	_, e := os.Stat("/.dockerenv")
	assert(e == nil && os.Getuid() == 1050 && strings.HasPrefix(root, "/tmp/dzm-user-") && root == filepath.Join(os.Getenv("HOME"), "data"), "fixture requires isolated container")
	state := filepath.Join(root, "state")
	if os.Args[1] == "seed" {
		must(os.MkdirAll(state, 0700))
	}
	cat, e := library.Load(state)
	must(e)
	w := worker.New("/usr/bin/deziromenu-worker")
	defer w.Close()
	m := extension.Open(state, nil, w)
	if os.Args[1] == "seed" {
		var link library.Entry
		cat, link, e = cat.Apply(ctx, state, library.Mutation{Entry: library.Entry{Kind: library.Quicklink, Title: "Release-link", Template: "https://example.invalid/fixture-URL", Enabled: true, Pinned: true}})
		must(e)
		for _, sensitive := range []bool{false, true} {
			title := "Release-snippet"
			if sensitive {
				title = "PRIVATE-SNIP-MARK"
			}
			body := "TEST-ONLY-BODY-" + title + "-中文"
			cat, _, e = cat.Apply(ctx, state, library.Mutation{Body: &body, Entry: library.Entry{Kind: library.Snippet, Title: title, Enabled: true, Sensitive: sensitive}})
			must(e)
		}
		p, e := extension.Load(ctx, "/usr/share/doc/deziromenu/docs/plugin-sdk/examples/greetings", false)
		must(e)
		must(m.Install(ctx, p, ""))
		x, ok := m.Snapshot().Find("example.greetings")
		assert(ok, "installed")
		must(m.Change(ctx, extension.Change{ID: "example.greetings", Operation: "enable", Revision: x.Revision}))
		policy := mcppolicy.Default()
		policy.Limit = 7
		policy.Items = []mcppolicy.Item{{ID: link.ID, Revision: link.Revision, Category: mcppolicy.Links}}
		_, e = mcppolicy.Save(state, mcppolicy.Load(state), policy)
		must(e)
	}
	assert(len(cat.Entries) == 3 && !cat.ReadOnly, "unexpected catalog")
	priv := 0
	for _, entry := range cat.Entries {
		if entry.Kind == library.Snippet {
			body, e := library.ReadBody(state, entry)
			must(e)
			assert(body == "TEST-ONLY-BODY-"+entry.Title+"-中文", "body changed")
			if entry.Sensitive {
				priv++
			}
		}
	}
	assert(priv == 1, "private count")
	policy := mcppolicy.Load(state)
	assert(policy.Active() && !policy.Apps && !policy.AllowStart && len(policy.Roots) == 0 && len(policy.Items) == 1 && policy.Items[0].Category == mcppolicy.Links && !policy.Items[0].Execute && policy.Limit == 7, "access widened")
	link, ok := cat.Find(policy.Items[0].ID)
	assert(ok && link.Pinned && link.Enabled && link.Kind == library.Quicklink && link.Template == "https://example.invalid/fixture-URL" && link.Title == "Release-link" && link.Revision == policy.Items[0].Revision, "link grant changed")
	x, ok := m.Snapshot().Find("example.greetings")
	assert(ok && x.Enabled && len(x.Grants) == 0 && !x.Dev, "plugin state lost")
	fmt.Println("PASS", os.Args[1], model.AppVersion, "pinned link, two snippet bodies, enabled plugin, no grants, one read-only MCP item")
}
