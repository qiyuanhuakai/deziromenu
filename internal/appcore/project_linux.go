package appcore

import (
	"os/exec"
	"path/filepath"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func projectExecutable(kind, dir string) (model.ExecutableRef, error) {
	var names []string
	switch kind {
	case "terminal":
		names = []string{"xdg-terminal-exec", "gnome-terminal", "konsole", "xfce4-terminal", "kitty", "alacritty", "wezterm", "foot", "x-terminal-emulator", "xterm"}
	case "editor":
		names = []string{"code", "codium", "code-insiders", "subl"}
	}
	for _, name := range names {
		bin, err := exec.LookPath(name)
		if err != nil || !filepath.IsAbs(bin) {
			continue
		}
		r := model.ExecutableRef{Path: bin, CWD: dir}
		if kind == "editor" {
			r.CWD = filepath.Dir(bin)
			r.Args = []string{"--new-window", dir}
			if name == "subl" {
				r.Args = []string{"-n", dir}
			}
		} else {
			switch name {
			case "gnome-terminal", "xfce4-terminal":
				r.Args = []string{"--working-directory=" + dir}
			case "konsole":
				r.Args = []string{"--workdir", dir}
			case "kitty":
				r.Args = []string{"--directory", dir}
			case "alacritty", "foot":
				r.Args = []string{"--working-directory", dir}
			case "wezterm":
				r.Args = []string{"start", "--cwd", dir}
			}
		}
		return r, nil
	}
	return model.ExecutableRef{}, errNoProjectTool
}
