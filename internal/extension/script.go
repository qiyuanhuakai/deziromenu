package extension

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/command"
	"github.com/qiyuanhuakai/deziromenu/internal/worker"
)

const ExampleCode = `local menu = require("deziromenu")

function run(args)
    return menu.result.detail{
        title = "DeziroMenu",
        text = args.text or ""
    }
end`

func NewScript() Manifest {
	return Manifest{ID: "script." + uuid.NewString(), Name: "Lua", Version: "1.0.0", API: APIVersion, Runtime: "moelua", Entry: "main.lua", Commands: []Command{
		{ID: "run", Title: "Lua", Handler: "run", Kind: command.Action, Args: []command.Arg{{Name: "text", Type: "text"}}},
	}}
}
func scriptPath(path string) bool {
	return filepath.IsAbs(path) && strings.EqualFold(filepath.Ext(path), ".lua") &&
		!strings.Contains(strings.TrimPrefix(path, filepath.VolumeName(path)), ":")
}

// ExportSource writes an independent user-selected draft. Do not overwrite
// existing scripts, launch a file association or export any saved grants.
func ExportSource(path, source string) error {
	if !scriptPath(path) || source == "" || !command.ValidText(source, MaxSource) {
		return ErrPackage
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return ErrPackage
	}
	_, err = io.WriteString(f, source)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return ErrPackage
	}
	return nil
}

func ImportSource(path string) (string, error) {
	if !scriptPath(path) {
		return "", ErrPackage
	}
	initial, e := os.Lstat(path)
	if e != nil || !initial.Mode().IsRegular() || initial.Size() > MaxSource {
		return "", ErrPackage
	}
	f, e := os.Open(path)
	if e != nil {
		return "", ErrPackage
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !os.SameFile(initial, st) {
		return "", command.ErrStale
	}
	b, e := io.ReadAll(io.LimitReader(f, MaxSource+1))
	if e != nil || len(b) == 0 || !command.ValidText(string(b), MaxSource) {
		return "", ErrPackage
	}
	text := strings.TrimPrefix(string(b), "\ufeff")
	if len(text) == 0 {
		return "", ErrPackage
	}
	return text, nil
}

// Test is intentionally independent of installed permissions. No preview,
// check or test can spend a saved grant or trigger a desktop action.
func (p *Package) Test(ctx context.Context, s *worker.Supervisor, values map[string]any) (command.Outcome, error) {
	if len(p.Manifest.Commands) != 1 || p.source != "" || s == nil {
		return command.Outcome{}, ErrPackage
	}
	c := p.Manifest.Commands[0]
	args, e := command.ValidateArgs(c.Args, values)
	if e != nil {
		return command.Outcome{}, e
	}
	job := p.Job(c.Handler)
	job.Args = args
	job.Context = map[string]any{"operation": "test", "caller": command.UI, "command_id": c.ID, "scopes": map[string]any{}}
	result, err := s.Run(ctx, "execute", job, nil)
	return result.Outcome, err
}
