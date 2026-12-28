package extension

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
)

func TestBuiltinCatalogReviewInstallAndReload(t *testing.T) {
	all, err := Builtins()
	must(t, err)
	if len(all) != len(builtinNames) || len(all) < 3 || all[0].Key != "calculator" || all[1].Key != "text-preview" {
		t.Fatal(len(all))
	}
	ctx := t.Context()
	base := t.TempDir()
	supervisor := buildWorker(t)
	mgr := Open(base, nil, supervisor)
	for _, item := range all {
		t.Run(item.Key, func(t *testing.T) {
			dir, err := filepath.Abs(filepath.Join("../../docs/plugin-sdk/examples", item.Key))
			must(t, err)
			source, err := Load(ctx, dir, false)
			must(t, err)
			v, err := InspectBuiltin(ctx, item.Key, supervisor)
			must(t, err)
			if v.Digest != source.Digest || item.Digest != v.Digest || v.Manifest.ID != item.ID || v.Dev || v.User {
				t.Fatal("mismatched SDK, catalog and review")
			}
			swapped := v
			swapped.Source = builtinPrefix + "text-preview"
			if item.Key == "text-preview" {
				swapped.Source = builtinPrefix + "calculator"
			}
			if err = mgr.Accept(ctx, swapped, ""); !errors.Is(err, command.ErrStale) {
				t.Fatalf("accepted mismatched review: %v", err)
			}
			must(t, mgr.Accept(ctx, v, ""))
		})
	}
	reloaded := Open(base, nil, supervisor).Snapshot()
	if len(reloaded.Items) != len(all) || len(reloaded.Public()) != 0 || reloaded.ReadOnly {
		t.Fatal("unexpected reloaded catalog")
	}
	for _, item := range reloaded.Items {
		if item.Enabled || len(item.Grants) > 0 || item.User || item.Dev {
			t.Fatal("automatic activation or grant")
		}
	}
	for _, key := range []string{"greetings", "projects", "local-text", "git-version", "colors", "lines", "path-convert", "markdown-link", "", ".", "../projects", "local-text/main.lua", "greetings/..", "unknown"} {
		if _, err := InspectBuiltin(ctx, key, supervisor); err == nil {
			t.Errorf("unknown entry %q", key)
		}
	}
}

func TestStarterCreatesIndependentProjects(t *testing.T) {
	parent := t.TempDir()
	dest := filepath.Join(parent, "main.lua")
	must(t, os.WriteFile(dest, []byte("keep"), 0600))
	seen := map[string]bool{}
	for range 2 {
		dir, e := CreateStarter(t.Context(), parent)
		must(t, e)
		p, e := Load(t.Context(), dir, false)
		must(t, e)
		if seen[p.Manifest.ID] || filepath.Dir(dir) != parent || len(p.Manifest.Permissions) > 0 || string(p.files["main.lua"]) != ExampleCode+"\n" {
			t.Fatal("invalid starter")
		}
		seen[p.Manifest.ID] = true
	}
	b, e := os.ReadFile(dest)
	must(t, e)
	if string(b) != "keep" {
		t.Fatal("starter changed a pre-existing file")
	}
	if _, err := CreateStarter(t.Context(), "."); err == nil {
		t.Fatal("relative path")
	}
}
