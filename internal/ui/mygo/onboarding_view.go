package mygoui

import (
	"fmt"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
)

// renderOnboardingView implements the Spec §3.2 First-Run Setup Wizard using deziro-ui controls & i18n.
func (l *LauncherUI) renderOnboardingView(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	selectedRoots := *l.onboardingRoots.Get()
	selectedCRoots := *l.onboardingCRoots.Get()
	selectedFmts := *l.onboardingFmts.Get()

	ui.Column().Key("onboarding-view").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Padding(18),
			style.Gap(12),
		).Children(func() {
		// Header
		ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(12)).Children(func() {
			if l.logoBitmap != nil {
				ui.Image(l.logoBitmap).Style(style.Width(44), style.Height(44), style.Shrink(0))
			}
			ui.Column().Style(style.Grow(1), style.Gap(3)).Children(func() {
				ui.Text(loc.T("onboarding.title")).Style(
					style.TextColor(palette.Text),
					style.FontSize(float32(mat.Tokens.FontSize+5)),
					style.FontWeight(style.Weight(700)),
				)
				ui.Text(loc.T("app.tagline")).Style(style.TextColor(palette.TextMuted))
			})
			kit.Button(c, controls.ButtonOptions{Label: loc.T("onboarding.skip")}).OnClick(func() {
				l.core.Dispatch(appcore.Action{
					Type:       appcore.ActionCompleteOnboarding,
					Onboarding: &appcore.OnboardingInput{},
				})
			})
		})

		ui.ScrollView().Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(12)).Children(func() {
				// Step 1: Launchpad & Apps immediately ready
				l.renderSetupCard(c, palette, sem, mat, loc.T("onboarding.step1.title"), loc.T("onboarding.step1.desc"), func() {
					if len(vm.CatalogApps) > 0 {
						ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
							preview := min(len(vm.CatalogApps), 6)
							for i := 0; i < preview; i++ {
								app := vm.CatalogApps[i]
								l.renderChipButton(c, kit, palette, sem, mat, "ob-app-"+app.Entry.AppID, app.Entry.DisplayName, false, func() {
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

				// Step 2: Filename Search Locations
				l.renderSetupCard(c, palette, sem, mat, loc.T("onboarding.step2.title"), loc.T("onboarding.step2.desc"), func() {
					ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
						for _, sr := range vm.SuggestedRoots {
							sr := sr
							checked := slices.Contains(selectedRoots, sr.NativePath)
							sig := ui.NewSignal(checked)
							kit.Checkbox(c, sig, controls.CheckboxOptions{
								Label: fmt.Sprintf("%s (%s)", sr.Label, sr.NativePath),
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
						if l.hooks.PickDirectory != nil {
							kit.Button(c, controls.ButtonOptions{Label: "+ " + loc.T("settings.indexing.add_source")}).OnClick(func() {
								l.runWithNativeDialog(func() {
									if dir, ok := l.hooks.PickDirectory(loc.T("settings.indexing.add_source")); ok && dir != "" {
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

				// Step 3: Optional Content Search Locations
				l.renderSetupCard(c, palette, sem, mat, loc.T("onboarding.step3.title"), loc.T("onboarding.step3.desc"), func() {
					ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
						ui.Row().Style(style.Wrap(true), style.Gap(6)).Children(func() {
							for _, fg := range []string{"text", "html", "pdf", "ooxml"} {
								fg := fg
								active := slices.Contains(selectedFmts, fg)
								l.renderChipButton(c, kit, palette, sem, mat, "ob-fmt-"+fg, fg, active, func() {
									cur := append([]string(nil), (*l.onboardingFmts.Peek())...)
									if active {
										cur = removeSliceItem(cur, fg)
									} else {
										cur = append(cur, fg)
									}
									l.onboardingFmts.Set(&cur)
								})
							}
						})
						if len(selectedRoots) > 0 {
							ui.Row().Style(style.Wrap(true), style.Gap(6)).Children(func() {
								for _, root := range selectedRoots {
									root := root
									active := slices.Contains(selectedCRoots, root)
									l.renderChipButton(c, kit, palette, sem, mat, "ob-cr-"+root, shortBase(root), active, func() {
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

				// Step 4: Dual Gesture Hotkeys (Double Ctrl / Double Alt)
				hkDesc := fmt.Sprintf("%s: %s (%s) · %s: %s (%s)",
					loc.T("surface.search"), FormatHotkeyBindingLoc(loc, vm.SearchHotkey), HotkeyStateLabelLoc(loc, vm.SearchHotkeyStatus.State),
					loc.T("surface.launchpad"), FormatHotkeyBindingLoc(loc, vm.LaunchpadHotkey), HotkeyStateLabelLoc(loc, vm.LaunchpadHotkeyStatus.State),
				)
				l.renderSetupCard(c, palette, sem, mat, loc.T("onboarding.step4.title"), hkDesc, nil)
			})
		})

		// Footer CTA
		ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Gap(8)).Children(func() {
			kit.Button(c, controls.ButtonOptions{
				Label:   loc.T("onboarding.finish"),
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

func (l *LauncherUI) renderSetupCard(c *ui.Context, palette *ui.Theme, sem SemanticColors, mat MaterialSpec, title, desc string, body func()) {
	card := ui.Column().Role(ui.RoleArticle).
		Style(
			style.Width(style.Percent(100)),
			style.Padding(12, 14),
			style.Gap(8),
		)
	mat.ApplyCardSurface(card, false, palette.Accent, sem.AccentSoft, false)
	card.Children(func() {
		ui.Text(title).Style(style.TextColor(palette.Text), style.FontWeight(style.Weight(600)))
		if desc != "" {
			ui.Text(desc).Style(style.TextColor(palette.TextMuted), style.Wrap(true))
		}
		if body != nil {
			body()
		}
	})
	_ = c
}
