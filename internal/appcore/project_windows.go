package appcore

import (
	"os"
	"path/filepath"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"golang.org/x/sys/windows"
)

// In particular, never put a selected directory in a command string or
// resolve an executable relative to the project.
func projectExecutable(kind, dir string) (model.ExecutableRef, error) {
	if kind == "terminal" {
		system, e := windows.GetSystemDirectory()
		if e != nil {
			return model.ExecutableRef{}, errNoProjectTool
		}
		return model.ExecutableRef{Path: filepath.Join(system, "cmd.exe"), Args: []string{"/d"}, CWD: dir, RequiresTerminal: true}, nil
	}
	if kind == "editor" {
		for _, root := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs")} {
			if !filepath.IsAbs(root) {
				continue
			}
			for _, location := range []string{`Microsoft VS Code\Code.exe`, `VSCodium\VSCodium.exe`, `Microsoft VS Code Insiders\Code - Insiders.exe`} {
				bin := filepath.Join(root, location)
				if st, e := os.Stat(bin); e == nil && st.Mode().IsRegular() {
					return model.ExecutableRef{Path: bin, Args: []string{"--new-window", dir}, CWD: root, HideTerminal: true}, nil
				}
			}
		}
	}
	return model.ExecutableRef{}, errNoProjectTool
}
