package extension

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

type TrialInfo struct {
	Duration            time.Duration
	Declared, Requested []string
}

// Trial never enters Manager.Run, the user's grant store, or the desktop
// broker. Target-aware scripts receive synthetic metadata and no file handle.
func (p *Package) Trial(ctx context.Context, s *worker.Supervisor, id string, values map[string]any, language string) (out command.Outcome, info TrialInfo, err error) {
	start := time.Now()
	defer func() { info.Duration = time.Since(start) }()
	if p.source != "" || s == nil {
		return out, info, ErrPackage
	}
	info.Declared = p.Manifest.PermissionNames()
	c, ok := p.Manifest.Command(id)
	if !ok || c.Handler == "" {
		return out, info, command.ErrInvalid
	}
	args, e := command.ValidateArgs(c.Args, values)
	if e != nil {
		return out, info, e
	}
	job := p.Job(c.Handler)
	job.Args = args
	job.Context = map[string]any{"operation": "test", "caller": command.UI, "command_id": id, "scopes": map[string]any{}, "language": language, "action_id": "", "item_id": ""}
	if slices.ContainsFunc(p.Manifest.ResultActions, func(v Command) bool { return v.ID == id }) || slices.ContainsFunc(p.Manifest.Previewers, func(v Command) bool { return v.ID == id }) {
		kind := "file"
		if len(c.Kinds) > 0 {
			kind = c.Kinds[0]
		}
		ext := ".txt"
		if len(c.Extensions) > 0 {
			ext = c.Extensions[0]
		}
		var items []any
		for _, name := range []string{"Example", "示例 2"} {
			item := map[string]any{"kind": kind, "name": name}
			switch kind {
			case "app":
				item["app_id"] = "sample." + name
			case "folder":
				item["path"] = "/demo/" + name
			default:
				item["name"] = name + ext
				item["path"] = "/demo/" + name + ext
			}
			items = append(items, item)
			if !c.AcceptsCount(2) {
				break
			}
		}
		job.Context["selected"] = items[0]
		job.Context["selection"] = items
	}
	var mu sync.Mutex
	var requested []string
	result, err := s.Run(ctx, "execute", job, func(_ context.Context, call worker.Call) (any, error) {
		mu.Lock()
		defer mu.Unlock()
		if command.ValidLabel(call.Capability, 64) && !slices.Contains(requested, call.Capability) {
			requested = append(requested, call.Capability)
		}
		return nil, command.ErrDenied
	})
	mu.Lock()
	info.Requested = slices.Clone(requested)
	mu.Unlock()
	return result.Outcome, info, err
}
