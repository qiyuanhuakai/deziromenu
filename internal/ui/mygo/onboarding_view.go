package mygoui

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
)

// renderOnboardingView renders the flat, zero-nesting first-run Setup Wizard (Spec §3.2) using uikit controls.
func (l *LauncherUI) renderOnboardingView(c *ui.Context, uk uikit.Kit, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()

	ui.ScrollView().Key("onboarding-scroll").
		Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0)).
		Children(func() {
			ui.Column().Style(
				style.Width(style.Percent(100)),
				style.Padding(16, 24),
				style.Gap(12),
			).Children(func() {
				// Step 1: Launchpad & Search Ready
				uk.SettingsSectionCard(c, "1. "+loc.T("onboarding.step1.title"), nil, func() {
					ui.Text(loc.T("onboarding.step1.desc")).Style(style.TextColor(palette.TextMuted), style.FontSize(12))
				})

				// Step 2: Filename Search Locations
				uk.SettingsSectionCard(c, "2. "+loc.T("onboarding.step2.title"), nil, func() {
					ui.Text(loc.T("onboarding.step2.desc")).Style(style.TextColor(palette.TextMuted), style.FontSize(12))
					ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(10), style.Padding(6, 0)).Children(func() {
						selected := *l.onboardingRoots.Get()
						for _, sr := range vm.SuggestedRoots {
							sr := sr
							checked := slices.Contains(selected, sr.NativePath)
							sig := ui.NewSignal(checked)
							first := true
							ui.Watch(sig.Get, func(next, _ bool) {
								if first {
									first = false
									return
								}
								cur := slices.Clone(*l.onboardingRoots.Peek())
								if next && !slices.Contains(cur, sr.NativePath) {
									cur = append(cur, sr.NativePath)
								} else if !next {
									cur = removeSliceItem(cur, sr.NativePath)
								}
								l.onboardingRoots.Set(&cur)
							})
							renderThemedCheckbox(c, sig, sr.Label)
						}
					})
					uk.CompactSettingsAction(c, "+ "+loc.T("settings.indexing.add_source"), false).OnClick(func() {
						l.pickDirectory(loc.T("settings.indexing.add_source"), func(p string) {
							cur := slices.Clone(*l.onboardingRoots.Peek())
							if !slices.Contains(cur, p) {
								cur = append(cur, p)
								l.onboardingRoots.Set(&cur)
							}
						})
					})
				})

				// Step 3: Optional Content Search & Formats
				uk.SettingsSectionCard(c, "3. "+loc.T("onboarding.step3.title"), nil, func() {
					ui.Text(loc.T("onboarding.step3.desc")).Style(style.TextColor(palette.TextMuted), style.FontSize(12))
					ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(10), style.Padding(6, 0)).Children(func() {
						curFmts := *l.onboardingFmts.Get()
						for _, fmtName := range []string{"txt", "md", "pdf", "docx", "xlsx", "pptx", "code"} {
							fmtName := fmtName
							sig := ui.NewSignal(slices.Contains(curFmts, fmtName))
							first := true
							ui.Watch(sig.Get, func(next, _ bool) {
								if first {
									first = false
									return
								}
								list := slices.Clone(*l.onboardingFmts.Peek())
								if next && !slices.Contains(list, fmtName) {
									list = append(list, fmtName)
								} else if !next {
									list = removeSliceItem(list, fmtName)
								}
								l.onboardingFmts.Set(&list)
							})
							renderThemedCheckbox(c, sig, strings.ToUpper(fmtName))
						}
					})
				})

				// Step 4: Dual Gesture Hotkeys Status
				uk.SettingsSectionCard(c, "4. "+loc.T("onboarding.step4.title"), nil, func() {
					uk.SettingsField(c, uikit.SettingsFieldOptions{}).Children(func() {
						uk.SettingsFieldLabel(c, loc.T("settings.hotkey.search"), "", FormatHotkeyBindingLoc(loc, vm.SearchHotkey))
						uk.SettingsStatusBadge(c, HotkeyStateLabelLoc(loc, vm.SearchHotkeyStatus.State), vm.SearchHotkeyStatus.State == "active")
					})
					uk.SettingsField(c, uikit.SettingsFieldOptions{Last: true}).Children(func() {
						uk.SettingsFieldLabel(c, loc.T("settings.hotkey.launchpad"), "", FormatHotkeyBindingLoc(loc, vm.LaunchpadHotkey))
						uk.SettingsStatusBadge(c, HotkeyStateLabelLoc(loc, vm.LaunchpadHotkeyStatus.State), vm.LaunchpadHotkeyStatus.State == "active")
					})
				})

				// Bottom CTA actions
				ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.End), style.Gap(8), style.Padding(6, 0)).Children(func() {
					uk.Button(c, uikit.ButtonOptions{Label: loc.T("onboarding.skip")}).OnClick(func() {
						l.core.Dispatch(appcore.Action{
							Type:       appcore.ActionCompleteOnboarding,
							Onboarding: &appcore.OnboardingInput{},
						})
					})
					uk.Button(c, uikit.ButtonOptions{Label: loc.T("onboarding.finish"), Primary: true}).OnClick(func() {
						roots := slices.Clone(*l.onboardingRoots.Peek())
						cRoots := slices.Clone(*l.onboardingCRoots.Peek())
						fmts := slices.Clone(*l.onboardingFmts.Peek())
						l.core.Dispatch(appcore.Action{
							Type: appcore.ActionCompleteOnboarding,
							Onboarding: &appcore.OnboardingInput{
								NameRoots:           roots,
								ContentRoots:        cRoots,
								ContentFormatGroups: fmts,
							},
						})
					})
				})
			})
		})
	_ = kit
	_ = mat
	_ = sem
}
