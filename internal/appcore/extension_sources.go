package appcore

import (
	"context"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/extension"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
)

func (c *Core) openSourceLocked(s *ExtensionSheet, copySource bool) error {
	if s.Page != "review" && s.Page != "manage" && !(copySource && s.Page == "source") {
		return command.ErrDenied
	}
	lang := c.vm.ActiveLocale
	c.extensionJobLocked(func(ctx context.Context) (*ExtensionSheet, error) {
		source := s.Sources
		if source == nil {
			var e error
			source, e = c.extensions.Sources(ctx, s.Plugin, s.Page == "review")
			if e != nil {
				return nil, e
			}
		}
		n := &ExtensionSheet{Page: "source", Plugin: s.Plugin, Sources: source, parent: s}
		if copySource {
			fork, man, e := source.Fork(i18n.T(lang, "ext.copySuffix"))
			if e != nil {
				return nil, e
			}
			n.Sources = fork
			n.Plugin = extension.Installed{Version: extension.Version{User: true, Project: true, Manifest: man}}
			n.Note = "ext.copyHint"
		}
		if n.Plugin.Project {
			n.Page = "workspace"
		}
		return n, nil
	})
	return nil
}

func (s *ExtensionSheet) runTrial(ctx context.Context, c *Core, p *extension.Package, id string, values map[string]any, lang string) {
	out, info, err := p.Trial(ctx, c.workers, id, values, lang)
	s.Result = out
	s.Trial = &info
	s.Error = extensionError(err)
	if err == nil {
		s.Note = "ext.tested"
	}
}

func (c *Core) editProjectLocked(s *ExtensionSheet, a ExtensionAction) error {
	i := s.Plugin
	if s.Page != "workspace" || s.Sources == nil || !i.User || !i.Project {
		return command.ErrDenied
	}
	lang := string(c.vm.ActiveLocale)
	c.extensionJobLocked(func(ctx context.Context) (*ExtensionSheet, error) {
		p, e := s.Sources.Build(a.Files)
		if e != nil {
			return nil, e
		}
		if p.Manifest.ID != i.Manifest.ID {
			return nil, command.ErrStale
		}
		next := *s
		next.Error, next.Note, next.Trial, next.Result = "", "", nil, command.Outcome{}
		switch a.Op {
		case "project_check":
			if e = p.Validate(ctx, c.workers); e == nil {
				next.Note = "ext.valid"
			}
		case "project_test":
			next.runTrial(ctx, c, p, a.ID, a.Args, lang)
		case "project_save":
			if e = c.extensions.Install(ctx, p, i.Revision); e == nil {
				return managePage(c.extensions, i.Manifest.ID, "ext.saved"), nil
			}
		}
		return &next, e
	})
	return nil
}
