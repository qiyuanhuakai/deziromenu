package mygoui

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/theme"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

// renderSettingsView implements Spec §3.4 with EXACTLY 4 setting groups:
// (1) 搜索位置与索引, (2) 启动与快捷键, (3) 外观与交互, (4) 历史与数据.
func (l *LauncherUI) renderSettingsView(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	activeGroup := l.settingsTab.Get()

	groups := []struct {
		id    string
		label string
	}{
		{"sources", "1. 搜索位置与索引"},
		{"startup", "2. 启动与快捷键"},
		{"appearance", "3. 外观与交互"},
		{"history", "4. 历史与数据"},
	}

	ui.Column().Key("settings-view").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Padding(14),
			style.Gap(10),
		).Children(func() {
		// Top bar
		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
			kit.Button(c, controls.ButtonOptions{Label: "← 返回启动台"}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewLauncher})
			})
			ui.Text("设置").Style(
				style.TextColor(palette.Text),
				style.FontSize(float32(tokens.FontSize+3)),
				style.FontWeight(style.Weight(700)),
				style.Grow(1),
			)
			kit.Button(c, controls.ButtonOptions{Label: "诊断信息"}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionRefreshDiagnostics})
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewDiagnostics})
			})
		})

		// Exactly 4 group tabs (Spec §3.4)
		ui.Row().Role(ui.RoleTabList).Label("设置分组").FocusGroup(ui.Horizontal).
			Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
			for _, g := range groups {
				g := g
				active := activeGroup == g.id
				l.renderChipButton(c, palette, sem, tokens, "set-tab-"+g.id, g.label, active, func() {
					l.settingsTab.Set(g.id)
				})
			}
		})

		// Group content panel
		ui.ScrollView().Style(
			style.Grow(1),
			style.Width(style.Percent(100)),
			style.MinHeight(0),
			style.Background(palette.Surface),
			style.BorderWidth(1),
			style.BorderColor(palette.Border),
			style.Radius(float32(tokens.Radius)),
		).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Padding(14), style.Gap(12)).Children(func() {
				switch activeGroup {
				case "startup":
					l.renderSettingsStartup(c, kit, tokens, sem, vm)
				case "appearance":
					l.renderSettingsAppearance(c, kit, tokens, sem, vm)
				case "history":
					l.renderSettingsHistory(c, kit, tokens, sem, vm)
				default:
					l.renderSettingsSources(c, kit, tokens, sem, vm)
				}
			})
		})

		// Toast bar if any
		if vm.Toast != nil && vm.Toast.Message != "" {
			ui.Text(vm.Toast.Message).Role(ui.RoleStatus).Style(style.TextColor(sem.OkText))
		}
	})
}

// Group 1: 搜索位置与索引
func (l *LauncherUI) renderSettingsSources(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	ui.Text("搜索位置与索引").Style(style.TextColor(palette.Text), style.FontWeight(style.Weight(600)))

	// Backend connection & owner mode banner (Spec §11.1)
	backendDesc := "引擎未连接（应用启动台与设置仍可正常使用）"
	if vm.BackendConnected {
		ownerLabel := "GUI 会话托管"
		if vm.BackendOwnerMode == model.OwnerModeDaemon {
			ownerLabel = "独立用户后台守护进程"
		}
		backendDesc = fmt.Sprintf("索引引擎已连接 · 归属模式：%s · 内容磁盘预算：%s",
			ownerLabel, FormatBytesValue(vm.Config.Indexing.ContentDiskBudgetBytes))
	}
	ui.Row().Style(
		style.Width(style.Percent(100)),
		style.Padding(8, 10),
		style.Radius(6),
		style.Background(sem.SurfaceAlt),
		style.Align(style.Center),
		style.Gap(8),
	).Children(func() {
		ui.Text(backendDesc).Style(style.TextColor(palette.TextMuted), style.Grow(1), style.Wrap(true))
		if vm.BackendConnected && vm.BackendOwnerMode == model.OwnerModeDaemon {
			kit.Button(c, controls.ButtonOptions{Label: "停止独立后台"}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionStopDaemon})
			})
		}
	})

	// IDX-005: Windows NTFS Privileged Helper status & first-build difference disclosure
	ui.Column().Key("ntfs-helper-card").
		Style(
			style.Width(style.Percent(100)),
			style.Padding(10),
			style.Radius(6),
			style.Background(sem.SurfaceAlt),
			style.BorderWidth(1),
			style.BorderColor(palette.Border),
			style.Gap(6),
		).Children(func() {
		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Text("索引扫描模式与 NTFS 加速状态（IDX-005）").Style(
				style.TextColor(palette.Text),
				style.FontWeight(style.Weight(600)),
			)
			helperTag := "普通目录扫描"
			tagBg, tagFg := sem.BadgeBg, palette.TextMuted
			if vm.NTFSHelper != nil && vm.NTFSHelper.Available && vm.NTFSHelper.Running {
				helperTag = "NTFS 助手就绪"
				tagBg, tagFg = sem.OkBg, sem.OkText
			}
			l.renderTag(palette, sem, tokens, helperTag, tagBg, tagFg)
		})
		ui.Text("助手状态：" + NTFSHelperStatusText(vm.NTFSHelper)).
			Style(style.TextColor(palette.Text), style.FontSize(12), style.Wrap(true))
		ui.Text("模式差异说明：普通目录扫描模式以当前普通用户权限递归扫描目录，首次全量构建耗时较长；Windows 可选 NTFS 特权加速模式仅通过 deziromenu-ntfs-helper.exe 读取已授权目录的 MFT/USN 元数据以显著缩短首次构建时间，不读取文件内容也不提权整个 GUI。当助手未安装、未提权或目标非 NTFS 卷时会自动回退到普通目录扫描模式。").
			Style(style.TextColor(palette.TextMuted), style.FontSize(11), style.Wrap(true))

		if runtime.GOOS == "windows" {
			ui.Row().Style(style.Wrap(true), style.Align(style.Center), style.Gap(6)).Children(func() {
				ui.Text("新建源默认模式：").Style(style.TextColor(palette.TextMuted), style.FontSize(12))
				for _, opt := range []struct {
					mode  model.SourceMode
					label string
				}{
					{model.SourceModeDirectoryWalk, "普通目录扫描模式"},
					{model.SourceModeAuto, "自动选择"},
					{model.SourceModeNTFSAccelerated, "NTFS 特权加速模式"},
				} {
					opt := opt
					active := vm.Config.Indexing.DefaultMode == opt.mode
					l.renderChipButton(c, palette, sem, tokens, "def-mode-"+string(opt.mode), opt.label, active, func() {
						m := opt.mode
						l.core.Dispatch(appcore.Action{
							Type:       appcore.ActionSetDefaultIndexMode,
							SourceMode: &m,
						})
					})
				}
			})
		}
	})

	// Action row
	ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
		kit.Button(c, controls.ButtonOptions{Label: "+ 添加搜索目录…", Primary: true}).OnClick(func() {
			if l.hooks.PickDirectory != nil {
				l.runWithNativeDialog(func() {
					if dir, ok := l.hooks.PickDirectory("选择要添加的搜索目录"); ok && dir != "" {
						np := model.NamePolicy{Enabled: true}
						cp := model.DefaultContentPolicy()
						l.core.Dispatch(appcore.Action{
							Type:          appcore.ActionAddSource,
							NativeRoot:    dir,
							DisplayName:   shortBase(dir),
							NamePolicy:    &np,
							ContentPolicy: &cp,
						})
					}
				})
			}
		})
		kit.Button(c, controls.ButtonOptions{Label: "配置内容索引范围"}).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalContentSetup})
		})
		kit.Button(c, controls.ButtonOptions{Label: "暂停全部"}).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionPauseIndex})
		})
		kit.Button(c, controls.ButtonOptions{Label: "恢复全部"}).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionResumeIndex})
		})
		kit.Button(c, controls.ButtonOptions{Label: "删除内容索引数据"}).
			Tooltip("仅清除正文索引缓存，不删除任何用户原文件，也不删除文件名索引").
			OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionClearContentIndex})
			})
	})

	// Sources list with live 11-state IndexStatus
	statusByID := make(map[string]model.IndexStatus, len(vm.IndexStatuses))
	for _, st := range vm.IndexStatuses {
		statusByID[st.SourceID] = st
	}

	if len(vm.Sources) == 0 {
		ui.Text("尚未配置任何文件搜索位置。点击“+ 添加搜索目录…”开始建立文件名索引。").
			Style(style.TextColor(palette.TextMuted))
		return
	}

	for _, src := range vm.Sources {
		src := src
		st := statusByID[src.SourceID]
		modeView := vm.SourceModeFor(src.SourceID)
		stateText := SourceStateLabel(st.State)
		if st.State == "" {
			stateText = SourceStateLabel(model.SourceStateUnconfigured)
		}
		effModeLabel := modeView.EffectiveModeLabel
		if effModeLabel == "" {
			effModeLabel = SourceModeLabel(modeView.EffectiveMode)
		}

		ui.Column().Key("src-card-"+src.SourceID).
			Style(
				style.Width(style.Percent(100)),
				style.Padding(10),
				style.Radius(6),
				style.Background(sem.SurfaceAlt),
				style.BorderWidth(1),
				style.BorderColor(palette.Border),
				style.Gap(6),
			).Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Wrap(true), style.Gap(8)).Children(func() {
				title := src.DisplayName
				if title == "" {
					title = shortBase(src.NativeRoot)
				}
				ui.Text(title).Style(style.TextColor(palette.Text), style.FontWeight(style.Weight(600)))
				l.renderTag(palette, sem, tokens, stateText, sem.BadgeBg, palette.Accent)
				modeBg, modeFg := sem.BadgeBg, palette.TextMuted
				if modeView.EffectiveMode == model.SourceModeNTFSAccelerated {
					modeBg, modeFg = sem.OkBg, sem.OkText
				}
				l.renderTag(palette, sem, tokens, effModeLabel, modeBg, modeFg)
				if src.ContentPolicy.Enabled {
					l.renderTag(palette, sem, tokens, "已启用正文", sem.OkBg, sem.OkText)
				}
				if src.PendingRepair {
					l.renderTag(palette, sem, tokens, "待修复", sem.WarnBg, sem.WarnText)
				}
				ui.Box().Style(style.Grow(1))
			})

			ui.Text(src.NativeRoot).Style(style.TextColor(palette.TextMuted), style.FontSize(12))
			ui.Text(fmt.Sprintf("已扫描 %d · 已索引 %d · 待提取 %d · 跳过 %d · 失败 %d",
				st.Counts.Scanned, st.Counts.Indexed, st.Counts.PendingExtract, st.Counts.Skipped, st.Counts.Failed)).
				Style(style.TextColor(palette.TextMuted), style.FontSize(11))
			if modeView.FallbackActive || modeView.FallbackReason != "" {
				fb := modeView.FallbackReason
				if fb == "" {
					fb = "NTFS 加速不可用，已自动回退为普通目录扫描模式"
				}
				ui.Text("模式回退说明：" + fb).Style(style.TextColor(sem.WarnText), style.FontSize(11), style.Wrap(true))
			}
			if modeView.PerformanceNote != "" {
				ui.Text(modeView.PerformanceNote).Style(style.TextColor(palette.TextMuted), style.FontSize(11), style.Wrap(true))
			}
			if st.Reason != "" {
				ui.Text("说明：" + st.Reason).Style(style.TextColor(sem.WarnText), style.FontSize(11), style.Wrap(true))
			}

			ui.Row().Style(style.Wrap(true), style.Gap(6)).Children(func() {
				// Windows-only optional NTFS acceleration toggle per source (Spec IDX-005)
				if runtime.GOOS == "windows" {
					wantNTFS := src.Mode != model.SourceModeNTFSAccelerated
					ntfsBtnLabel := "启用 NTFS 加速"
					if !wantNTFS {
						ntfsBtnLabel = "切换回普通目录扫描"
					}
					kit.Button(c, controls.ButtonOptions{Label: ntfsBtnLabel}).
						Tooltip("在 Windows NTFS 卷上可选启用 deziromenu-ntfs-helper.exe 元数据加速；不可用时自动回退").
						OnClick(func() {
							nextMode := model.SourceModeDirectoryWalk
							if wantNTFS {
								nextMode = model.SourceModeNTFSAccelerated
							}
							l.core.Dispatch(appcore.Action{
								Type:       appcore.ActionUpdateSource,
								SourceID:   src.SourceID,
								SourceMode: &nextMode,
							})
						})
				}
				// Toggle content indexing for this source
				contentToggleLabel := "启用正文索引"
				if src.ContentPolicy.Enabled {
					contentToggleLabel = "关闭正文索引"
				}
				kit.Button(c, controls.ButtonOptions{Label: contentToggleLabel}).OnClick(func() {
					cp := src.ContentPolicy
					cp.Enabled = !cp.Enabled
					if cp.Enabled && len(cp.FormatGroups) == 0 {
						cp.FormatGroups = []string{"text", "html", "pdf", "ooxml"}
					}
					l.core.Dispatch(appcore.Action{
						Type:          appcore.ActionUpdateSource,
						SourceID:      src.SourceID,
						ContentPolicy: &cp,
					})
				})

				if st.State == model.SourceStatePaused {
					kit.Button(c, controls.ButtonOptions{Label: "恢复"}).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionResumeIndex, SourceID: src.SourceID})
					})
				} else {
					kit.Button(c, controls.ButtonOptions{Label: "暂停"}).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionPauseIndex, SourceID: src.SourceID})
					})
				}

				kit.Button(c, controls.ButtonOptions{Label: "重建文件名"}).OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionRebuildIndex, SourceID: src.SourceID, RebuildScope: "names"})
				})
				if src.ContentPolicy.Enabled {
					kit.Button(c, controls.ButtonOptions{Label: "重建正文"}).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionRebuildIndex, SourceID: src.SourceID, RebuildScope: "content"})
					})
				}
				kit.Button(c, controls.ButtonOptions{Label: "移除源"}).
					Tooltip("仅从索引移除该目录，绝不删除磁盘上的用户文件").
					OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionRemoveSource, SourceID: src.SourceID})
					})
			})
		})
	}
}

// Group 2: 启动与快捷键
func (l *LauncherUI) renderSettingsStartup(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	ui.Text("启动与快捷键").Style(style.TextColor(palette.Text), style.FontWeight(style.Weight(600)))

	// Single-path user login autostart (Spec §17.2)
	autoSig := ui.NewSignal(vm.AutostartEnabled)
	kit.Checkbox(c, autoSig, controls.CheckboxOptions{
		Label: "登录系统时自动启动 DeziroMenu（单路径用户级自启动）",
	})
	autoFirst := true
	ui.Watch(autoSig.Get, func(on, _ bool) {
		if autoFirst {
			autoFirst = false
			return
		}
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetAutostart, Enabled: on})
	})

	ui.Box().Style(style.Width(style.Percent(100)), style.Height(1), style.Background(palette.Border))

	// Global Hotkey Status (all 6 states, Spec §2.3)
	ui.Text("主唤起快捷键").Style(style.TextColor(palette.Text), style.FontWeight(style.Weight(500)))
	ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
		ui.Text("当前状态：").Style(style.TextColor(palette.TextMuted))
		l.renderTag(palette, sem, tokens, HotkeyStateLabel(vm.HotkeyStatus.State), sem.AccentSoft, palette.Accent)
		if vm.HotkeyStatus.Bound != "" {
			ui.Text("已绑定：" + vm.HotkeyStatus.Bound).Style(style.TextColor(palette.Text))
		}
	})
	if vm.HotkeyStatus.Reason != "" {
		ui.Text(vm.HotkeyStatus.Reason).Style(style.TextColor(sem.WarnText), style.Wrap(true))
	}

	// Quick preset shortcuts + custom input
	ui.Row().Style(style.Wrap(true), style.Gap(6)).Children(func() {
		for _, preset := range []string{"Alt+Space", "Ctrl+Space", "Ctrl+Alt+Space", "Alt+Q"} {
			preset := preset
			active := strings.EqualFold(vm.Config.Startup.Hotkey, preset)
			l.renderChipButton(c, palette, sem, tokens, "hk-"+preset, preset, active, func() {
				l.hotkeyDraft.Set(preset)
				l.core.Dispatch(appcore.Action{Type: appcore.ActionUpdateHotkey, Hotkey: preset})
			})
		}
	})

	ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).Children(func() {
		ui.Box().Style(style.Width(220)).Children(func() {
			kit.Field(c, l.hotkeyDraft, controls.FieldOptions{
				Label:       "自定义快捷键",
				Placeholder: "例如 Alt+Space",
			})
		})
		kit.Button(c, controls.ButtonOptions{Label: "应用快捷键", Primary: true}).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionUpdateHotkey, Hotkey: l.hotkeyDraft.Peek()})
		})
	})

	// Wayland / conflict fallback command copy (Spec §2.3)
	ui.Row().Style(
		style.Width(style.Percent(100)),
		style.Padding(8, 10),
		style.Radius(6),
		style.Background(sem.SurfaceAlt),
		style.Align(style.Center),
		style.Gap(8),
	).Children(func() {
		cmd := vm.HotkeyStatus.CustomCommand
		if cmd == "" {
			cmd = "deziromenu --show"
		}
		ui.Text("桌面自定义快捷键命令（Wayland / 冲突回退）：" + cmd).
			Style(style.TextColor(palette.TextMuted), style.Grow(1), style.Wrap(true))
		kit.Button(c, controls.ButtonOptions{Label: "复制命令"}).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionCopyCustomHotkeyCommand})
		})
	})
}

// Group 3: 外观与交互
func (l *LauncherUI) renderSettingsAppearance(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	appCfg := vm.Config.Appearance
	updateApp := func(mutate func(*persistence.AppearanceConfig)) {
		next := appCfg
		mutate(&next)
		l.core.Dispatch(appcore.Action{Type: appcore.ActionUpdateAppearance, Appearance: &next})
	}

	ui.Text("外观与交互").Style(style.TextColor(palette.Text), style.FontWeight(style.Weight(600)))

	// Theme mode: Follow System / Light / Dark
	ui.Text("主题模式（使用 deziro-ui Native 通用主题 token）").Style(style.TextColor(palette.TextMuted))
	ui.Row().Style(style.Gap(8)).Children(func() {
		for _, opt := range []struct{ id, label string }{
			{"system", "跟随系统"},
			{"light", "明亮"},
			{"dark", "深色"},
		} {
			opt := opt
			l.renderChipButton(c, palette, sem, tokens, "th-"+opt.id, opt.label, appCfg.Theme == opt.id, func() {
				updateApp(func(cfg *persistence.AppearanceConfig) { cfg.Theme = opt.id })
			})
		}
	})

	// Density: Comfortable / Compact
	ui.Text("布局密度").Style(style.TextColor(palette.TextMuted))
	ui.Row().Style(style.Gap(8)).Children(func() {
		for _, opt := range []struct{ id, label string }{
			{"comfortable", "舒适"},
			{"compact", "紧凑"},
		} {
			opt := opt
			l.renderChipButton(c, palette, sem, tokens, "den-"+opt.id, opt.label, appCfg.Density == opt.id, func() {
				updateApp(func(cfg *persistence.AppearanceConfig) { cfg.Density = opt.id })
			})
		}
	})

	// Font Scale
	ui.Text("字体缩放").Style(style.TextColor(palette.TextMuted))
	ui.Row().Style(style.Gap(8)).Children(func() {
		for _, sc := range []struct {
			val   float64
			label string
		}{
			{0.9, "90%"},
			{1.0, "100%"},
			{1.1, "110%"},
			{1.25, "125%"},
		} {
			sc := sc
			active := appCfg.FontScale >= sc.val-0.03 && appCfg.FontScale <= sc.val+0.03
			l.renderChipButton(c, palette, sem, tokens, "fs-"+sc.label, sc.label, active, func() {
				updateApp(func(cfg *persistence.AppearanceConfig) { cfg.FontScale = sc.val })
			})
		}
	})

	// Reduced Motion
	rmSig := ui.NewSignal(appCfg.ReducedMotion)
	kit.Checkbox(c, rmSig, controls.CheckboxOptions{
		Label: "减少动画（关闭界面过渡动画）",
	})
	rmFirst := true
	ui.Watch(rmSig.Get, func(on, _ bool) {
		if rmFirst {
			rmFirst = false
			return
		}
		updateApp(func(cfg *persistence.AppearanceConfig) { cfg.ReducedMotion = on })
	})

	// Blur / solid fallback note
	blurNote := "当前桌面不支持窗口实时模糊，已自动启用实色背景（Spec §9.3）。"
	if vm.Capabilities.Desktop != nil && vm.Capabilities.Desktop.BlurAvailable {
		blurNote = "当前桌面支持半透明材质；如开启系统降低透明度，将自动回退为实色背景。"
	}
	ui.Text(blurNote).Style(style.TextColor(palette.TextMuted), style.FontSize(12), style.Wrap(true))
}

// Group 4: 历史与数据
func (l *LauncherUI) renderSettingsHistory(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	ui.Text("历史与数据").Style(style.TextColor(palette.Text), style.FontWeight(style.Weight(600)))

	// History recording toggle
	histSig := ui.NewSignal(vm.Config.History.Enabled)
	kit.Checkbox(c, histSig, controls.CheckboxOptions{
		Label: "记录已执行动作对应的搜索历史（上限 200 条 / 30 天，不保存正文摘要）",
	})
	histFirst := true
	ui.Watch(histSig.Get, func(on, _ bool) {
		if histFirst {
			histFirst = false
			return
		}
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetHistoryEnabled, Enabled: on})
	})

	// Incognito toggle
	incSig := ui.NewSignal(vm.Incognito)
	kit.Checkbox(c, incSig, controls.CheckboxOptions{
		Label: "本次会话临时隐身模式（不记录、退出后不补写）",
	})
	incFirst := true
	ui.Watch(incSig.Get, func(on, _ bool) {
		if incFirst {
			incFirst = false
			return
		}
		l.core.Dispatch(appcore.Action{Type: appcore.ActionSetIncognito, Enabled: on})
	})

	// Clear History + separate Reset Usage Ranking checkbox (Spec HIS-002)
	ui.Column().Style(
		style.Width(style.Percent(100)),
		style.Padding(10),
		style.Radius(6),
		style.Background(sem.SurfaceAlt),
		style.Gap(8),
	).Children(func() {
		kit.Checkbox(c, l.resetRankingChk, controls.CheckboxOptions{
			Label: "清除历史时同时重置使用频率排序",
		})
		ui.Row().Style(style.Gap(8)).Children(func() {
			kit.Button(c, controls.ButtonOptions{Label: "清除搜索历史"}).
				Tooltip("不删除源文件、索引、固定应用或手动应用").
				OnClick(func() {
					l.core.Dispatch(appcore.Action{
						Type:              appcore.ActionClearHistory,
						ResetUsageRanking: l.resetRankingChk.Peek(),
					})
				})
			kit.Button(c, controls.ButtonOptions{Label: "仅重置使用排序"}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionResetUsageRanking})
			})
		})
	})

	ui.Box().Style(style.Width(style.Percent(100)), style.Height(1), style.Background(palette.Border))

	// Restore hidden system apps + Import/Export config (Spec §3.4, §14.3)
	ui.Row().Style(style.Wrap(true), style.Gap(8)).Children(func() {
		kit.Button(c, controls.ButtonOptions{
			Label: fmt.Sprintf("恢复已隐藏应用 (%d)", len(vm.HiddenApps)),
		}).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalHiddenApps})
		})

		kit.Button(c, controls.ButtonOptions{Label: "导出配置…"}).
			Tooltip("导出手动应用、分类、覆盖与搜索策略（不含搜索历史与正文）").
			OnClick(func() {
				if l.hooks.SaveFile != nil {
					l.runWithNativeDialog(func() {
						if path, ok := l.hooks.SaveFile("导出 DeziroMenu 配置", "deziromenu-config.json"); ok && path != "" {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionExportConfig, ExportPath: path})
						}
					})
				}
			})

		kit.Button(c, controls.ButtonOptions{Label: "导入配置…"}).
			Tooltip("跨系统无法解析的目标将标记为“待修复”，不自动改写路径").
			OnClick(func() {
				if l.hooks.PickFile != nil {
					l.runWithNativeDialog(func() {
						if path, ok := l.hooks.PickFile("导入 DeziroMenu 配置"); ok && path != "" {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionImportConfig, ImportPath: path})
						}
					})
				}
			})
	})
	_ = tokens
}
