package mygoui

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/theme"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
)

// renderOnboardingView implements the Spec §3.2 First-Run Setup Wizard.
// Never asks for threads, trigram, mmap, or Go GC; makes app catalog immediately usable.
func (l *LauncherUI) renderOnboardingView(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	selectedRoots := *l.onboardingRoots.Get()
	selectedCRoots := *l.onboardingCRoots.Get()
	selectedFmts := *l.onboardingFmts.Get()

	ui.Column().Key("onboarding-view").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Padding(16),
			style.Gap(12),
		).Children(func() {
		// Header
		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(10)).Children(func() {
			ui.Column().Style(style.Grow(1), style.Gap(3)).Children(func() {
				ui.Text("欢迎使用 DeziroMenu").Style(
					style.TextColor(palette.Text),
					style.FontSize(float32(tokens.FontSize+5)),
					style.FontWeight(style.Weight(700)),
				)
				ui.Text("本地原生启动台与文件名/正文检索 · 无需管理员权限 · 零 WebView").Style(
					style.TextColor(palette.TextMuted),
				)
			})
			kit.Button(c, controls.ButtonOptions{Label: "跳过并立即进入启动台"}).OnClick(func() {
				l.core.Dispatch(appcore.Action{
					Type:       appcore.ActionCompleteOnboarding,
					Onboarding: &appcore.OnboardingInput{},
				})
			})
		})

		ui.ScrollView().Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(12)).Children(func() {
				// Step 1: Immediate App Catalog availability (§3.2.1)
				l.renderSetupCard(c, palette, sem, tokens, "1. 应用启动台已立即可用",
					fmt.Sprintf("已发现 %d 个系统应用（不依赖文件索引完成）。进入主面板即可按名称、别名或拼音启动。", len(vm.CatalogApps)),
					func() {
						if len(vm.CatalogApps) > 0 {
							ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
								preview := min(len(vm.CatalogApps), 6)
								for i := 0; i < preview; i++ {
									app := vm.CatalogApps[i]
									l.renderChipButton(c, palette, sem, tokens, "ob-app-"+app.Entry.AppID, app.Entry.DisplayName, false, func() {
										l.core.Dispatch(appcore.Action{
											Type:       appcore.ActionInvokeItem,
											ResultID:   app.SearchItem.ResultID,
											ItemAction: "launch",
										})
									})
								}
							})
						}
					})

				// Step 2: Filename Search Locations (§3.2.2)
				l.renderSetupCard(c, palette, sem, tokens, "2. 选择文件名搜索位置",
					"仅索引你明确勾选的本地目录，不会在后台静默扩大范围。当前使用普通用户目录扫描模式。",
					func() {
						ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
							for _, sr := range vm.SuggestedRoots {
								sr := sr
								checked := slices.Contains(selectedRoots, sr.NativePath)
								sig := ui.NewSignal(checked)
								kit.Checkbox(c, sig, controls.CheckboxOptions{
									Label: fmt.Sprintf("%s  (%s)", sr.Label, sr.NativePath),
								})
								first := true
								ui.Watch(sig.Get, func(on, _ bool) {
									if first {
										first = false
										return
									}
									cur := append([]string(nil), (*l.onboardingRoots.Peek())...)
									if on && !slices.Contains(cur, sr.NativePath) {
										cur = append(cur, sr.NativePath)
									} else if !on {
										cur = removeSliceItem(cur, sr.NativePath)
									}
									l.onboardingRoots.Set(&cur)
								})
							}

							// Any custom picked folders not in SuggestedRoots
							for _, p := range selectedRoots {
								p := p
								isSuggested := false
								for _, sr := range vm.SuggestedRoots {
									if sr.NativePath == p {
										isSuggested = true
										break
									}
								}
								if !isSuggested {
									ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
										ui.Text("自定义目录: " + p).Style(style.TextColor(palette.Text), style.Grow(1))
										kit.Button(c, controls.ButtonOptions{Label: "移除"}).OnClick(func() {
											next := removeSliceItem(*l.onboardingRoots.Peek(), p)
											l.onboardingRoots.Set(&next)
										})
									})
								}
							}

							if l.hooks.PickDirectory != nil {
								kit.Button(c, controls.ButtonOptions{Label: "+ 添加其他本地文件夹…"}).OnClick(func() {
									l.runWithNativeDialog(func() {
										if dir, ok := l.hooks.PickDirectory("选择文件名搜索目录"); ok && dir != "" {
											l.postUI(func() {
												cur := append([]string(nil), (*l.onboardingRoots.Peek())...)
												if !slices.Contains(cur, dir) {
													cur = append(cur, dir)
													l.onboardingRoots.Set(&cur)
												}
											})
										}
									})
								})
							}
						})
					})

				// Step 3: Optional Content Search Locations & Format Groups (§3.2.3)
				l.renderSetupCard(c, palette, sem, tokens, "3. 内容搜索范围与格式组（可选）",
					"正文索引与文件名索引独立，可随时在设置中开启或清理。为节省内存，仅在显式勾选的目录内提取正文。",
					func() {
						ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
							ui.Row().Style(style.Wrap(true), style.Gap(6)).Children(func() {
								for _, fg := range []struct {
									id, label string
								}{
									{"text", "纯文本 / Markdown / 代码"},
									{"html", "HTML / HTM"},
									{"pdf", "PDF（文字层）"},
									{"ooxml", "DOCX / XLSX / PPTX"},
								} {
									fg := fg
									active := slices.Contains(selectedFmts, fg.id)
									l.renderChipButton(c, palette, sem, tokens, "ob-fmt-"+fg.id, fg.label, active, func() {
										cur := append([]string(nil), (*l.onboardingFmts.Peek())...)
										if active {
											cur = removeSliceItem(cur, fg.id)
										} else {
											cur = append(cur, fg.id)
										}
										l.onboardingFmts.Set(&cur)
									})
								}
							})

							// Let user opt-in any selected filename root for content indexing
							if len(selectedRoots) > 0 {
								ui.Text("选择同时启用正文索引的目录（可不选）：").Style(style.TextColor(palette.TextMuted))
								ui.Row().Style(style.Wrap(true), style.Gap(6)).Children(func() {
									for _, root := range selectedRoots {
										root := root
										active := slices.Contains(selectedCRoots, root)
										l.renderChipButton(c, palette, sem, tokens, "ob-cr-"+root, shortBase(root), active, func() {
											cur := append([]string(nil), (*l.onboardingCRoots.Peek())...)
											if active {
												cur = removeSliceItem(cur, root)
											} else {
												cur = append(cur, root)
											}
											l.onboardingCRoots.Set(&cur)
										})
									}
								})
							}
						})
					})

				// Step 4: Global Hotkey Status (§3.2.4, §2.3)
				l.renderSetupCard(c, palette, sem, tokens, "4. 全局唤起快捷键",
					fmt.Sprintf("首选组合键：%s · 当前状态：%s", vm.HotkeyStatus.Requested, HotkeyStateLabel(vm.HotkeyStatus.State)),
					func() {
						if vm.HotkeyStatus.Reason != "" {
							ui.Text(vm.HotkeyStatus.Reason).Style(style.TextColor(sem.WarnText), style.Wrap(true))
						}
						if vm.HotkeyStatus.CustomCommand != "" {
							ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
								ui.Text("系统自定义快捷键命令：" + vm.HotkeyStatus.CustomCommand).
									Style(style.TextColor(palette.TextMuted), style.Grow(1))
								kit.Button(c, controls.ButtonOptions{Label: "复制命令"}).OnClick(func() {
									l.core.Dispatch(appcore.Action{Type: appcore.ActionCopyCustomHotkeyCommand})
								})
							})
						}
					})
			})
		})

		// Footer CTA
		ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Gap(8)).Children(func() {
			kit.Button(c, controls.ButtonOptions{
				Label:   "完成设置并开始后台索引",
				Primary: true,
			}).OnClick(func() {
				l.core.Dispatch(appcore.Action{
					Type: appcore.ActionCompleteOnboarding,
					Onboarding: &appcore.OnboardingInput{
						NameRoots:           append([]string(nil), (*l.onboardingRoots.Peek())...),
						ContentRoots:        append([]string(nil), (*l.onboardingCRoots.Peek())...),
						ContentFormatGroups: append([]string(nil), (*l.onboardingFmts.Peek())...),
						Hotkey:              vm.Config.Startup.Hotkey,
					},
				})
			})
		})
	})
}

func (l *LauncherUI) renderSetupCard(c *ui.Context, palette *ui.Theme, sem SemanticColors, tokens theme.Tokens, title, desc string, body func()) {
	ui.Column().Role(ui.RoleArticle).
		Style(
			style.Width(style.Percent(100)),
			style.Padding(12),
			style.Radius(float32(tokens.Radius)),
			style.Background(palette.Surface),
			style.BorderWidth(1),
			style.BorderColor(palette.Border),
			style.Gap(8),
		).Children(func() {
		ui.Text(title).Style(style.TextColor(palette.Text), style.FontWeight(style.Weight(600)))
		if desc != "" {
			ui.Text(desc).Style(style.TextColor(palette.TextMuted), style.Wrap(true))
		}
		if body != nil {
			body()
		}
	})
	_ = c
	_ = sem
}
