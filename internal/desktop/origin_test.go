package desktop

import (
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

func TestClassifyAppOriginManualWindowsAndWSL(t *testing.T) {
	cases := []struct {
		name  string
		entry model.AppEntry
		want  model.AppOrigin
	}{
		{
			name: "manual windows exe",
			entry: model.AppEntry{
				AppID:       "manual:win1",
				SourceKind:  model.AppSourceManual,
				DisplayName: "My Portable Tool",
				LaunchTarget: model.LaunchTarget{
					Kind:       model.LaunchTargetExecutable,
					Executable: &model.ExecutableRef{Path: `C:\Tools\mytool.exe`},
				},
			},
			want: model.AppOriginWindows,
		},
		{
			name: "manual wslg exe",
			entry: model.AppEntry{
				AppID:       "manual:wsl1",
				SourceKind:  model.AppSourceManual,
				DisplayName: "Gedit",
				LaunchTarget: model.LaunchTarget{
					Kind:       model.LaunchTargetExecutable,
					Executable: &model.ExecutableRef{Path: `C:\Windows\System32\wslg.exe`, Args: []string{"-d", "Ubuntu", "gedit"}},
				},
			},
			want: model.AppOriginWSL,
		},
		{
			name: "manual wsl unc path",
			entry: model.AppEntry{
				AppID:       "manual:wsl2",
				SourceKind:  model.AppSourceManual,
				DisplayName: "WSL Script",
				LaunchTarget: model.LaunchTarget{
					Kind:       model.LaunchTargetExecutable,
					Executable: &model.ExecutableRef{Path: `\\wsl.localhost\Ubuntu-24.04\usr\bin\mytool`},
				},
			},
			want: model.AppOriginWSL,
		},
		{
			name: "legacy manual origin normalized to windows",
			entry: model.AppEntry{
				AppID:       "manual:legacy",
				SourceKind:  model.AppSourceManual,
				Origin:      model.AppOriginManual,
				DisplayName: "Legacy Portable",
				LaunchTarget: model.LaunchTarget{
					Kind:       model.LaunchTargetExecutable,
					Executable: &model.ExecutableRef{Path: `D:\Apps\tool.exe`},
				},
			},
			want: model.AppOriginWindows,
		},
	}

	for _, tc := range cases {
		if got := ClassifyAppOrigin(tc.entry); got != tc.want {
			t.Fatalf("%s: ClassifyAppOrigin() = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestWSLClassificationUsesLaunchTargetOnly(t *testing.T) {
	r := &model.ExecutableRef{Path: `C:\Apps\viewer.exe`, CWD: `\\wsl$\Ubuntu\home`, Args: []string{"--help", "wsl.exe", "--distro-id"}}
	app := model.AppEntry{SourceKind: model.AppSourceManual, Origin: model.AppOriginWSL, DisplayName: "WSL.exe documentation", LaunchTarget: model.LaunchTarget{Kind: model.LaunchTargetExecutable, Executable: r}}
	if got := ClassifyAppOrigin(app); got != model.AppOriginWindows {
		t.Fatal(got)
	}
	r.Path = `C:\Windows\System32\wsl.exe`
	if got := ClassifyAppOrigin(app); got != model.AppOriginWSL {
		t.Fatal(got)
	}
}
