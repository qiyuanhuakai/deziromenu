package linux

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// terminalCandidate defines how to invoke a Linux terminal emulator with a structured argv
// directly (ZERO shell string interpolation, Spec APP-002).
type terminalCandidate struct {
	Name      string
	ExecFlags []string // Flags preceding the target executable + args
}

var defaultTerminalCandidates = []terminalCandidate{
	{Name: "xdg-terminal-exec", ExecFlags: nil},
	{Name: "x-terminal-emulator", ExecFlags: []string{"-e"}},
	{Name: "gnome-terminal", ExecFlags: []string{"--"}},
	{Name: "konsole", ExecFlags: []string{"-e"}},
	{Name: "xfce4-terminal", ExecFlags: []string{"-x"}},
	{Name: "kitty", ExecFlags: []string{"--"}},
	{Name: "alacritty", ExecFlags: []string{"-e"}},
	{Name: "wezterm", ExecFlags: []string{"start", "--"}},
	{Name: "foot", ExecFlags: []string{"--"}},
	{Name: "xterm", ExecFlags: []string{"-e"}},
}

// DefaultTerminalLauncher implements desktop.TerminalLauncher for Linux manual executables
// with requires_terminal=true (Spec APP-002).
type DefaultTerminalLauncher struct {
	LookPath func(file string) (string, error)
}

// NewTerminalLauncher creates a DefaultTerminalLauncher using exec.LookPath.
func NewTerminalLauncher() *DefaultTerminalLauncher {
	return &DefaultTerminalLauncher{LookPath: exec.LookPath}
}

func (t *DefaultTerminalLauncher) lookPath(name string) (string, error) {
	fn := t.LookPath
	if fn == nil {
		fn = exec.LookPath
	}
	return fn(name)
}

// Detect finds the first available terminal emulator and its structured exec flags.
func (t *DefaultTerminalLauncher) Detect() (binPath string, candidate terminalCandidate, ok bool) {
	for _, cand := range defaultTerminalCandidates {
		if p, err := t.lookPath(cand.Name); err == nil && p != "" {
			return p, cand, true
		}
	}
	return "", terminalCandidate{}, false
}

// Available reports whether any supported Linux terminal emulator is installed.
func (t *DefaultTerminalLauncher) Available() bool {
	_, _, ok := t.Detect()
	return ok
}

// PreferredTerminal returns the detected terminal emulator name (or empty string if none).
func (t *DefaultTerminalLauncher) PreferredTerminal() string {
	_, cand, ok := t.Detect()
	if !ok {
		return ""
	}
	return cand.Name
}

// BuildCommand builds the exact (binary, argv) for launching execRef inside a detected terminal
// without any shell concatenation or quoting issues (Spec APP-002).
func (t *DefaultTerminalLauncher) BuildCommand(execRef model.ExecutableRef) (string, []string, error) {
	if strings.TrimSpace(execRef.Path) == "" {
		return "", nil, model.NewError(model.ErrTargetMissing, "executable path is empty")
	}
	binPath, cand, ok := t.Detect()
	if !ok {
		return "", nil, model.NewError(model.ErrActionUnsupported,
			"no supported terminal emulator found (install xdg-terminal-exec, gnome-terminal, konsole, xfce4-terminal, kitty, alacritty, or xterm)")
	}

	var argv []string
	// Pass working directory explicitly for terminals that support it cleanly; cmd.Dir is also set.
	if execRef.CWD != "" {
		switch filepath.Base(cand.Name) {
		case "gnome-terminal":
			argv = append(argv, "--working-directory="+execRef.CWD)
		case "konsole":
			argv = append(argv, "--workdir", execRef.CWD)
		case "xfce4-terminal":
			argv = append(argv, "--working-directory="+execRef.CWD)
		case "kitty":
			argv = append(argv, "--directory", execRef.CWD)
		case "alacritty":
			argv = append(argv, "--working-directory", execRef.CWD)
		case "foot":
			argv = append(argv, "--working-directory", execRef.CWD)
		}
	}

	argv = append(argv, cand.ExecFlags...)
	argv = append(argv, execRef.Path)
	argv = append(argv, execRef.Args...)
	return binPath, argv, nil
}

// LaunchInTerminal starts execRef inside the detected Linux terminal emulator.
func (t *DefaultTerminalLauncher) LaunchInTerminal(ctx context.Context, execRef model.ExecutableRef) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	binPath, argv, err := t.BuildCommand(execRef)
	if err != nil {
		return err
	}
	cmd := exec.Command(binPath, argv...)
	if execRef.CWD != "" {
		cmd.Dir = execRef.CWD
	}
	if err := startAndReap(ctx, cmd); err != nil {
		return model.NewError(model.ErrLaunchFailed, fmt.Sprintf("launch terminal %q: %v", binPath, err))
	}
	return nil
}

// A successfully launched application must outlive the launch request. Reap
// its exit status without blocking the UI or keeping a zombie until logout.
func startAndReap(ctx context.Context, cmd *exec.Cmd) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}
