package mygoui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/controls"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/patterns"
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/uikit"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// renderSearchView renders the flat, zero-nesting Deziro Card-List Search tab inside the unified window:
// SearchField (IME-safe) + 4 Scope tabs + wrapped Filter chips + single-level elevated rows inside
// patterns.VirtualList (keyed by result_id) with crisp custom vector icon buttons and uikit right-click menus!
func (l *LauncherUI) renderSearchView(c *ui.Context, uk uikit.Kit, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()

	ui.Column().Key("search-surface").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Padding(12, 18),
			style.Gap(10),
		).Children(func() {
		// 1. Clean flat Search Input row (NO wrapper card!)
		l.renderSearchInputRow(c, kit, sem, loc, vm)

		// 2. Scope tabs ("综合 · 应用与文件名" | "应用" | "文件" | "内容") + live result counter
		l.renderScopeTabs(c, palette, sem, loc, vm)

		// 3. Compact wrapped filter chips (hidden on ScopeApps)
		if vm.Scope != model.ScopeApps {
			l.renderFilterBar(c, palette, sem, loc, vm)
		}

		// 4. Incompatible filter banner (if any)
		if len(vm.ScopeIncompatible) > 0 {
			l.renderIncompatibleBanner(c, uk, palette, sem, loc, vm.ScopeIncompatible)
		}

		// 5. Non-focus-stealing status banner (indexing progress / offline / degraded)
		if vm.Banner != nil && vm.Banner.Message != "" {
			l.renderStatusBanner(c, uk, palette, sem, loc, *vm.Banner)
		}

		// 6. Main content: Clean Search Empty State OR Single-Level Result List
		ui.Column().Key("search-results-area").
			Style(
				style.Grow(1),
				style.Width(style.Percent(100)),
				style.MinHeight(0),
				style.Overflow(style.Clip),
			).Children(func() {
			if vm.IsEmptyInput {
				l.renderSearchEmptyState(c, uk, mat, sem, loc, vm)
			} else {
				l.renderCardResultsList(c, uk, kit, mat, sem, loc, vm)
			}
		})

		// 7. Subtle bottom keyboard hints + resolved material/hotkey status
		l.renderSearchFooter(palette, sem, mat, loc, vm)
	})
}

func (l *LauncherUI) renderSearchInputRow(c *ui.Context, kit controls.Kit, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	ui.Row().Key("search-input-row").
		Style(
			style.Width(style.Percent(100)),
			style.Align(style.Center),
			style.Gap(8),
			style.Shrink(0),
		).Children(func() {
		ui.Box().Key("search-field-wrap").Style(style.Grow(1), style.MinWidth(0)).Children(func() {
			in := kit.SearchField(c, l.queryText, controls.SearchFieldOptions{
				Label:       loc.T("surface.search"),
				Placeholder: loc.T("search.placeholder"),
				Focus:       l.focusSearch,
				OnEdit: func(composing bool) {
					l.composing.Store(composing)
					if composing || l.syncingQuery {
						return
					}
					next := l.queryText.Peek()
					if next == l.vm.Peek().RawQuery {
						return
					}
					l.core.Dispatch(appcore.Action{
						Type:  appcore.ActionSetQuery,
						Query: next,
					})
				},
				OnKey: l.handleSearchTextKey,
			})
			in.Search()
			l.searchInput = in
		})
	})
	_ = sem
	_ = vm
}

func (l *LauncherUI) renderScopeTabs(c *ui.Context, palette *ui.Theme, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	scopes := AllScopesFor(loc)
	ui.Row().Key("scope-tabs").
		Role(ui.RoleTabList).
		Label(loc.T("surface.search")).
		FocusGroup(ui.Horizontal).
		Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6), style.Shrink(0)).
		Children(func() {
			for _, sm := range scopes {
				sm := sm
				active := vm.Scope == sm.Scope
				lbl := sm.Label
				if sm.Scope == model.ScopeAll {
					// Spec §3.1: ScopeAll MUST explicitly show "应用与文件名" / "Apps & Filenames"
					lbl = sm.Label + " · " + sm.Subtitle
				}
				l.renderFlatPill("scope-"+string(sm.Scope), lbl, active, palette, sem, func() {
					l.core.Dispatch(appcore.Action{
						Type:  appcore.ActionSetScope,
						Scope: sm.Scope,
					})
				})
			}

			ui.Box().Style(style.Grow(1))

			loading := vm.LoadingApps || vm.LoadingFiles || vm.LoadingContent
			if loading {
				ui.Text(loc.T("search.loading")).Role(ui.RoleStatus).Busy(true).Style(
					style.TextColor(palette.Accent),
					style.FontSize(12),
				)
			} else if !vm.IsEmptyInput {
				if cnt := FormatCountLoc(loc, vm.ResultCount); cnt != "" {
					ui.Text(cnt).Role(ui.RoleStatus).Style(
						style.TextColor(palette.TextMuted),
						style.FontSize(12),
					)
				}
			}
		})
	_ = c
}

func (l *LauncherUI) renderFilterBar(c *ui.Context, palette *ui.Theme, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	chips := vm.FilterChips
	typeChips := []model.TypeGroup{
		model.TypeGroupDocument,
		model.TypeGroupCode,
		model.TypeGroupImage,
		model.TypeGroupArchive,
		model.TypeGroupAudio,
		model.TypeGroupVideo,
	}

	ui.Row().Key("filter-bar").
		Role(ui.RoleGroup).
		Label(loc.T("filter.type")).
		Style(
			style.Width(style.Percent(100)),
			style.Wrap(true),
			style.Align(style.Center),
			style.Gap(5),
			style.Shrink(0),
		).Children(func() {
		for _, tg := range typeChips {
			tg := tg
			active := slices.Contains(chips.Types, tg)
			l.renderCompactChip("type-"+string(tg), TypeGroupLabelLoc(loc, tg), active, palette, sem, func() {
				next := cloneFilters(chips)
				if active {
					next.Types = removeSliceItem(next.Types, tg)
				} else {
					next.Types = append(next.Types, tg)
				}
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: next})
			})
		}

		if vm.Scope != model.ScopeContent {
			isFileOnly := slices.Contains(chips.Kinds, model.EntryKindFile)
			isDirOnly := slices.Contains(chips.Kinds, model.EntryKindFolder)
			l.renderCompactChip("kind-file", loc.T("filter.kind.file"), isFileOnly, palette, sem, func() {
				next := cloneFilters(chips)
				if isFileOnly {
					next.Kinds = removeSliceItem(next.Kinds, model.EntryKindFile)
				} else {
					next.Kinds = []model.EntryKindFilter{model.EntryKindFile}
				}
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: next})
			})
			l.renderCompactChip("kind-dir", loc.T("filter.kind.folder"), isDirOnly, palette, sem, func() {
				next := cloneFilters(chips)
				if isDirOnly {
					next.Kinds = removeSliceItem(next.Kinds, model.EntryKindFolder)
				} else {
					next.Kinds = []model.EntryKindFilter{model.EntryKindFolder}
				}
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: next})
			})
		}

		for _, preset := range []struct {
			raw, label string
		}{
			{"today", loc.T("filter.modified.today")},
			{"7d", loc.T("filter.modified.7d")},
			{"30d", loc.T("filter.modified.30d")},
		} {
			preset := preset
			active := len(chips.Modified) > 0 && strings.EqualFold(chips.Modified[0].RawExpr, preset.raw)
			l.renderCompactChip("mod-"+preset.raw, preset.label, active, palette, sem, func() {
				next := cloneFilters(chips)
				if active {
					next.Modified = nil
				} else {
					next.Modified = []model.TimeRangeFilter{{RawExpr: preset.raw}}
				}
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: next})
			})
		}

		sizeActive := len(chips.Sizes) > 0 && chips.Sizes[0].MinBytes != nil && *chips.Sizes[0].MinBytes >= 10*1024*1024
		l.renderCompactChip("size-10m", ">10MiB", sizeActive, palette, sem, func() {
			next := cloneFilters(chips)
			if sizeActive {
				next.Sizes = nil
			} else {
				minB := int64(10 * 1024 * 1024)
				next.Sizes = []model.SizeFilter{{MinBytes: &minB, RawExpr: ">10mb"}}
			}
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: next})
		})

		sortLabel := loc.T("filter.sort") + ": " + SortOrderLabelLoc(loc, vm.Sort)
		l.renderCompactChip("sort-cycle", sortLabel, vm.Sort != "" && vm.Sort != model.SortRelevance, palette, sem, func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetSort, Sort: nextSortOrder(vm.Sort)})
		})

		if !chips.IsEmpty() {
			l.renderCompactChip("clear-filters", loc.T("search.filter.clear"), false, palette, sem, func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: model.QueryFilters{}})
			})
		}
	})
	_ = c
}

func (l *LauncherUI) renderCompactChip(key, label string, active bool, palette *ui.Theme, sem SemanticColors, onClick func()) {
	bg := sem.SurfaceAlt
	fg := palette.TextMuted
	borderCol := sem.Divider
	if active {
		bg = sem.AccentSoft
		fg = palette.Accent
		borderCol = palette.Accent
	}
	ui.ButtonBase().
		Key(key).
		Label(label).
		Checked(active).
		FocusRing(true).
		Style(
			style.Height(23),
			style.Padding(0, 8),
			style.Radius(999),
			style.Background(bg),
			style.BorderWidth(1),
			style.BorderColor(borderCol),
			style.Align(style.Center),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(palette.SurfaceHover)),
		).OnClick(onClick).Children(func() {
		ui.Text(label).Style(style.TextColor(fg), style.FontSize(11)).PassThrough(true)
	})
}

func (l *LauncherUI) renderIncompatibleBanner(c *ui.Context, uk uikit.Kit, palette *ui.Theme, sem SemanticColors, loc i18n.Localizer, incompat []string) {
	ui.Row().Key("incompatible-banner").
		Role(ui.RoleStatus).
		Style(
			style.Width(style.Percent(100)),
			style.Padding(6, 10),
			style.Radius(8),
			style.Background(sem.WarningSoft),
			style.BorderWidth(1),
			style.BorderColor(sem.Warning.Alpha(0.35)),
			style.Align(style.Center),
			style.Gap(8),
			style.Shrink(0),
		).Children(func() {
		ui.Text(strings.Join(incompat, " · ")).Style(
			style.Grow(1),
			style.TextColor(sem.Warning),
			style.FontSize(12),
			style.MaxLines(2),
		)
		uk.CompactSettingsAction(c, loc.T("search.filter.clear"), false).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionClearIncompatibleFilter})
		})
		_ = palette
	})
}

func (l *LauncherUI) renderStatusBanner(c *ui.Context, uk uikit.Kit, palette *ui.Theme, sem SemanticColors, loc i18n.Localizer, banner appcore.BannerMessage) {
	bg := sem.AccentSoft
	fg := palette.Accent
	switch banner.Severity {
	case "warn", "warning":
		bg = sem.WarningSoft
		fg = sem.Warning
	case "error":
		bg = sem.DangerSoft
		fg = sem.Danger
	}
	ui.Row().Key("status-banner").
		Role(ui.RoleStatus).
		Style(
			style.Width(style.Percent(100)),
			style.Padding(6, 10),
			style.Radius(8),
			style.Background(bg),
			style.Align(style.Center),
			style.Gap(8),
			style.Shrink(0),
		).Children(func() {
		ui.Text(banner.Message).Style(
			style.Grow(1),
			style.TextColor(fg),
			style.FontSize(12),
			style.MaxLines(2),
		)
		if banner.ActionLabel != "" {
			uk.CompactSettingsAction(c, banner.ActionLabel, false).OnClick(func() {
				switch banner.ActionKind {
				case model.ActionRetrySource:
					l.core.Dispatch(appcore.Action{Type: appcore.ActionResumeIndex, SourceID: banner.SourceID})
				case model.ActionRemoveSource:
					l.core.Dispatch(appcore.Action{Type: appcore.ActionRemoveSource, SourceID: banner.SourceID})
				default:
					l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
				}
			})
		}
		_ = loc
	})
}

func (l *LauncherUI) renderSearchEmptyState(c *ui.Context, uk uikit.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()

	if vm.Scope == model.ScopeContent {
		l.renderContentEmptyState(c, uk, sem, loc, vm)
		return
	}

	ui.ScrollView().Key("search-empty-scroll").
		Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0)).
		Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(14), style.Padding(6, 2)).Children(func() {
				// Clean hero guidance row (flat, no nested card!)
				ui.Row().Style(
					style.Width(style.Percent(100)),
					style.Padding(12, 14),
					style.Radius(10),
					style.Background(sem.SurfaceAlt),
					style.BorderWidth(1),
					style.BorderColor(sem.Divider),
					style.Align(style.Center),
					style.Gap(12),
				).Children(func() {
					ui.Icon(svgSearch).Style(style.Width(22), style.Height(22), style.TextColor(palette.Accent), style.Shrink(0))
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Text(loc.T("search.empty.title")).Style(
							style.TextColor(palette.Text),
							style.FontSize(14),
							style.FontWeight(style.Weight(600)),
						)
						ui.Text(loc.T("search.empty.subtitle")).Style(
							style.TextColor(palette.TextMuted),
							style.FontSize(12),
						)
					})
					uk.Button(c, uikit.ButtonOptions{
						Label:   loc.T("surface.launchpad"),
						Primary: true,
					}).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpad})
					})
				})

				// Pinned Quick-Launch strip (single-level tiles)
				if len(vm.PinnedApps) > 0 {
					ui.Column().Style(style.Width(style.Percent(100)), style.Gap(8)).Children(func() {
						ui.Text(loc.T("search.empty.pinned")).Style(
							style.TextColor(palette.TextMuted),
							style.FontSize(12),
							style.FontWeight(style.Weight(600)),
						)
						ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8)).Children(func() {
							limit := len(vm.PinnedApps)
							if limit > 8 {
								limit = 8
							}
							for _, app := range vm.PinnedApps[:limit] {
								app := app
								chip := ui.Row().Key("quick-pin-"+app.Entry.AppID).
									Style(
										style.Padding(6, 10),
										style.Align(style.Center),
										style.Gap(8),
										style.Cursor(style.CursorPointer),
									).OnClick(func() {
									l.core.Dispatch(appcore.Action{
										Type:       appcore.ActionInvokeItem,
										ResultID:   app.SearchItem.ResultID,
										ItemAction: model.ActionLaunch,
									})
								})
								mat.ApplySingleLevelSurface(chip, false, palette.Accent, sem.AccentSoft, true)
								chip.Children(func() {
									ui.Box().Style(style.Width(20), style.Height(20), style.Shrink(0)).Children(func() {
										ui.Dynamic(func() {
											_ = l.iconRev.Get()
											if bmp := l.resolveItemIcon(app.SearchItem, 24); bmp != nil {
												ui.Image(bmp).Style(style.Width(20), style.Height(20))
											} else {
												ui.Icon(svgLaunchpad).Style(style.Width(16), style.Height(16), style.TextColor(palette.Accent))
											}
										})
									})
									ui.Text(app.Entry.DisplayName).Style(style.TextColor(palette.Text), style.FontSize(12))
								})
							}
						})
					})
				}

				// Recent search history
				if len(vm.RecentQueries) > 0 {
					ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
						ui.Text(loc.T("search.empty.recent")).Style(
							style.TextColor(palette.TextMuted),
							style.FontSize(12),
							style.FontWeight(style.Weight(600)),
						)
						ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
							for idx, h := range vm.RecentQueries {
								h := h
								l.renderCompactChip(fmt.Sprintf("recent-%d", idx), h.RawQuery, false, palette, sem, func() {
									l.core.Dispatch(appcore.Action{Type: appcore.ActionSetScope, Scope: h.Scope})
									l.core.Dispatch(appcore.Action{Type: appcore.ActionSetQuery, Query: h.RawQuery})
								})
							}
						})
					})
				}
			})
		})
}

func (l *LauncherUI) renderContentEmptyState(c *ui.Context, uk uikit.Kit, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()
	ui.Column().Key("content-empty").
		Style(
			style.Grow(1),
			style.Width(style.Percent(100)),
			style.Justify(style.Center),
			style.Align(style.Center),
			style.Gap(10),
		).Children(func() {
		ui.Icon(svgDocText).Style(style.Width(34), style.Height(34), style.TextColor(palette.Accent))
		if !vm.ContentConfigured {
			ui.Text(loc.T("search.content.unconfigured.title")).Style(
				style.TextColor(palette.Text),
				style.FontSize(15),
				style.FontWeight(style.Weight(600)),
			)
			ui.Text(loc.T("search.content.unconfigured.desc")).Style(
				style.TextColor(palette.TextMuted),
				style.FontSize(12),
			)
			uk.Button(c, uikit.ButtonOptions{
				Label:   loc.T("search.content.unconfigured.cta"),
				Primary: true,
			}).OnClick(func() {
				l.SetSettingsTab("sources")
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
			})
		} else {
			ui.Text(loc.T("search.empty.title")).Style(
				style.TextColor(palette.Text),
				style.FontSize(15),
				style.FontWeight(style.Weight(600)),
			)
			if vm.ContentCoverageSummary != "" {
				ui.Text(vm.ContentCoverageSummary).Style(
					style.TextColor(palette.TextMuted),
					style.FontSize(12),
				)
			}
		}
		_ = sem
	})
}

func (l *LauncherUI) renderCardResultsList(c *ui.Context, uk uikit.Kit, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()
	items := vm.FlatResults

	if len(items) == 0 && !vm.LoadingApps && !vm.LoadingFiles && !vm.LoadingContent {
		ui.Column().Key("no-results").
			Style(
				style.Grow(1),
				style.Width(style.Percent(100)),
				style.Justify(style.Center),
				style.Align(style.Center),
				style.Gap(8),
			).Children(func() {
			ui.Icon(svgSearch).Style(style.Width(32), style.Height(32), style.TextColor(palette.TextMuted.Alpha(0.5)))
			ui.Text(loc.T("search.no_results.title")).Style(
				style.TextColor(palette.Text),
				style.FontSize(14),
				style.FontWeight(style.Weight(600)),
			)
			ui.Text(loc.T("search.no_results.subtitle")).Style(
				style.TextColor(palette.TextMuted),
				style.FontSize(12),
			)
		})
		return
	}

	pinnedSet := make(map[string]bool, len(vm.PinnedApps))
	for _, p := range vm.PinnedApps {
		pinnedSet[p.Entry.AppID] = true
	}

	keys := make([]any, len(items))
	for i, it := range items {
		keys[i] = it.ResultID
	}

	ui.Column().Key("results-card-list").
		Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0), style.Gap(6)).
		Children(func() {
			// Compact section header for ScopeAll app expansion (top 5 + Expand)
			if vm.Scope == model.ScopeAll && vm.AppResultsTotal > 0 {
				ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Padding(0, 4), style.Shrink(0)).Children(func() {
					ui.Text(fmt.Sprintf("%s  %d", loc.T("search.scope.apps"), vm.AppResultsTotal)).Style(
						style.TextColor(palette.TextMuted),
						style.FontSize(12),
						style.FontWeight(style.Weight(600)),
					)
					ui.Box().Style(style.Grow(1))
					if vm.AppResultsTotal > 5 {
						toggleLbl := loc.Tf("search.expand_apps", vm.AppResultsTotal)
						if vm.AppsExpanded {
							toggleLbl = loc.T("search.collapse_apps")
						}
						uk.CompactSettingsAction(c, toggleLbl, false).OnClick(func() {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionToggleExpandApps})
						})
					}
				})
			}

			// Single-level cards inside VirtualList keyed strictly by stable result_id
			patterns.VirtualList(l.listState, patterns.VirtualListOptions{
				Items: func() []any { return keys },
				Label: loc.T("surface.search"),
				Gap:   6,
				Row: func(row ui.ListRow) {
					idx := ui.Untrack(row.Index)
					if idx < 0 || idx >= len(items) {
						return
					}
					item := items[idx]
					selected := item.ResultID == vm.SelectedResultID
					l.renderResultRowCard(c, uk, kit, palette, mat, sem, loc, item, selected, pinnedSet[item.AppID])
				},
			}).Key("results-vlist").
				Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0))

			if vm.HasMore {
				ui.Row().Style(style.Width(style.Percent(100)), style.Justify(style.Center), style.Padding(4, 0), style.Shrink(0)).Children(func() {
					uk.Button(c, uikit.ButtonOptions{
						Label: loc.T("search.load_more"),
					}).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionLoadMore})
					})
				})
			}
		})
}

func (l *LauncherUI) renderResultRowCard(c *ui.Context, uk uikit.Kit, kit controls.Kit, palette *ui.Theme, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, item model.SearchItem, selected bool, isPinned bool) {
	rightClickOpen := l.contextMenuSignal("rc:" + item.ResultID)
	dropOpen := l.contextMenuSignal("res:" + item.ResultID)

	// Single-level row card (zero nested icon-well cards, zero bulky text action buttons!)
	ui.Box().Key("row-wrap-" + item.ResultID).
		Style(style.Width(style.Percent(100)), style.Padding(1, 2)).
		Children(func() {
			rowEl := ui.Column().Key("row-" + item.ResultID).
				Role(ui.RoleListItem).
				Label(item.DisplayName).
				AccessSelected(selected).
				Style(
					style.Width(style.Percent(100)),
					style.Padding(8, 12),
					style.Gap(4),
					style.Cursor(style.CursorPointer),
				).OnClick(func() {
				if selected {
					act := model.ActionOpen
					if item.Kind == model.ItemKindApp {
						act = model.ActionLaunch
					}
					l.core.Dispatch(appcore.Action{
						Type:       appcore.ActionInvokeItem,
						ResultID:   item.ResultID,
						ItemAction: act,
					})
				} else {
					l.core.Dispatch(appcore.Action{
						Type:     appcore.ActionSelectResult,
						ResultID: item.ResultID,
					})
				}
			})
			mat.ApplySingleLevelSurface(rowEl, selected, palette.Accent, sem.AccentSoft, true)

			// Attach authentic deziro-ui right-click context menu!
			uk.AttachContextMenu(c, rowEl, rightClickOpen, func() []uikit.MenuAction {
				return l.buildItemContextActions(loc, item, isPinned)
			})

			rowEl.Children(func() {
				ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(10)).Children(func() {
					// Clean 32px icon directly inside row (no nested border box!)
					ui.Box().Style(style.Width(32), style.Height(32), style.Justify(style.Center), style.Align(style.Center), style.Shrink(0)).Children(func() {
						ui.Dynamic(func() {
							_ = l.iconRev.Get()
							if bmp := l.resolveItemIcon(item, 36); bmp != nil {
								ui.Image(bmp).Style(style.Width(30), style.Height(30))
							} else {
								fallbackSVG := svgFile
								if item.Kind == model.ItemKindApp {
									fallbackSVG = svgLaunchpad
								} else if item.Kind == model.ItemKindFolder {
									fallbackSVG = svgReveal
								} else if item.Kind == model.ItemKindContentHit {
									fallbackSVG = svgDocText
								}
								ui.Icon(fallbackSVG).Style(style.Width(20), style.Height(20), style.TextColor(palette.Accent))
							}
						})
					})

					// Title + subtitle / path / tags
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
							ui.Text(item.DisplayName).Style(
								style.TextColor(palette.Text),
								style.FontSize(float32(mat.Tokens.FontSize)),
								style.FontWeight(style.Weight(600)),
								style.MaxLines(1),
								style.Ellipsis("…"),
							)
							if item.Unavailable || item.Offline {
								l.renderMiniTag(loc.T("status.offline"), sem.DangerSoft, sem.Danger)
							}
							if item.Stale {
								l.renderMiniTag(loc.T("status.stale"), sem.WarningSoft, sem.Warning)
							}
							if item.MatchInfo.ContentTruncated {
								l.renderMiniTag(loc.T("status.truncated"), sem.WarningSoft, sem.Warning)
							}
						})

						sub := item.DisplayPath
						if sub == "" {
							sub = item.NativePath
						}
						if sub != "" {
							ui.Text(sub).Style(
								style.TextColor(palette.TextMuted),
								style.FontSize(11),
								style.MaxLines(1),
								style.Ellipsis("…"),
							)
						}
					})

					// File metadata (size + mtime)
					if item.Kind != model.ItemKindApp {
						var meta []string
						if sz := FormatBytes(item.SizeBytes); sz != "" {
							meta = append(meta, sz)
						}
						if mt := FormatModTime(item.ModTime, time.Now()); mt != "" {
							meta = append(meta, mt)
						}
						if len(meta) > 0 {
							ui.Text(strings.Join(meta, " · ")).Style(
								style.TextColor(palette.TextMuted),
								style.FontSize(11),
								style.Shrink(0),
							)
						}
					}

					// Sleek custom icon buttons on selected row + always-available "More" menu button!
					ui.Row().Style(style.Align(style.Center), style.Gap(2), style.Shrink(0)).Children(func() {
						if selected {
							for _, act := range item.AvailableActions {
								act := act
								icon := actionIconSVG(act, isPinned)
								lbl := ActionLabelLoc(loc, act)
								if act == model.ActionPin && isPinned {
									lbl = loc.T("action.unpin")
								}
								active := act == model.ActionOpen || act == model.ActionLaunch || (act == model.ActionPin && isPinned)
								renderIconBtn("act-"+item.ResultID+"-"+string(act), icon, lbl, 26, palette, sem, active, act == model.ActionHide, false, func() {
									l.dispatchItemAction(item, act, isPinned)
								})
							}
						}
						// Anchored deziro-ui dropdown menu triggered by compact "⋯" button
						choices := make([]controls.MenuChoice, 0, len(item.AvailableActions))
						for _, act := range item.AvailableActions {
							lbl := ActionLabelLoc(loc, act)
							if act == model.ActionPin && isPinned {
								lbl = loc.T("action.unpin")
							}
							choices = append(choices, controls.MenuChoice{
								ID:    string(act),
								Label: lbl,
							})
						}
						if len(choices) > 0 {
							kit.WithCompactControls().Menu(c, dropOpen, "⋯", choices, func(pickedID string) {
								l.dispatchItemAction(item, model.ActionKind(pickedID), isPinned)
							}).Tooltip(loc.T("context.menu.more"))
						}
					})
				})

				// Verified content snippets (max 2, Spec §3.1)
				if len(item.MatchInfo.Snippets) > 0 {
					maxSnip := len(item.MatchInfo.Snippets)
					if maxSnip > 2 {
						maxSnip = 2
					}
					for sIdx := 0; sIdx < maxSnip; sIdx++ {
						sn := item.MatchInfo.Snippets[sIdx]
						ui.Row().Style(
							style.Width(style.Percent(100)),
							style.Padding(3, 6),
							style.Radius(5),
							style.Background(sem.SurfaceAlt),
							style.Align(style.Center),
							style.Gap(8),
						).Children(func() {
							if locBadge := FormatSnippetLocationLoc(loc, sn); locBadge != "" {
								l.renderMiniTag(locBadge, sem.AccentSoft, palette.Accent)
							}
							ui.Text(sn.Text).Style(
								style.Grow(1),
								style.TextColor(palette.TextMuted),
								style.FontSize(11),
								style.MaxLines(2),
								style.Ellipsis("…"),
							)
						})
					}
				}
			})
		})
}

func actionIconSVG(act model.ActionKind, isPinned bool) *ui.SVG {
	switch act {
	case model.ActionOpen, model.ActionLaunch:
		return svgOpen
	case model.ActionReveal:
		return svgReveal
	case model.ActionCopyPath, model.ActionCopyAppID:
		return svgCopy
	case model.ActionPin:
		if isPinned {
			return svgUnpin
		}
		return svgPin
	case model.ActionUnpin:
		return svgUnpin
	case model.ActionHide:
		return svgHide
	case model.ActionEdit:
		return svgEdit
	case model.ActionAddToLauncher:
		return svgAdd
	default:
		return svgOpen
	}
}

func (l *LauncherUI) renderMiniTag(text string, bg, fg style.Color) {
	ui.Box().Style(
		style.Padding(1, 6),
		style.Radius(4),
		style.Background(bg),
		style.Shrink(0),
	).Children(func() {
		ui.Text(text).Style(style.TextColor(fg), style.FontSize(10), style.FontWeight(style.Weight(600)))
	})
}

func (l *LauncherUI) renderSearchFooter(palette *ui.Theme, sem SemanticColors, mat MaterialSpec, loc i18n.Localizer, vm appcore.ViewModel) {
	ui.Row().Key("search-footer").
		Style(
			style.Width(style.Percent(100)),
			style.Padding(6, 4, 0, 4),
			style.BorderWidth(1, 0, 0, 0),
			style.BorderColor(sem.Divider),
			style.Align(style.Center),
			style.Gap(10),
			style.Shrink(0),
		).Children(func() {
		hints := fmt.Sprintf("%s · %s · %s · %s",
			loc.T("shortcut.hint.enter"),
			loc.T("shortcut.hint.reveal"),
			loc.T("shortcut.hint.copy"),
			loc.T("shortcut.hint.esc"),
		)
		ui.Text(hints).Style(style.TextColor(palette.TextMuted), style.FontSize(11))
		ui.Box().Style(style.Grow(1))
		matLabel := loc.T("settings.material." + string(mat.Material))
		if mat.RequestedMat == model.MaterialSystem || mat.RequestedMat == "" {
			matLabel = loc.T("settings.material.system") + " (" + matLabel + ")"
		}
		hk := FormatHotkeyBindingLoc(loc, vm.SearchHotkey)
		ui.Text(matLabel + " · " + hk).Style(style.TextColor(palette.TextMuted), style.FontSize(11))
	})
}

func cloneFilters(in model.QueryFilters) model.QueryFilters {
	out := in
	out.Types = slices.Clone(in.Types)
	out.Extensions = slices.Clone(in.Extensions)
	out.Kinds = slices.Clone(in.Kinds)
	out.InPaths = slices.Clone(in.InPaths)
	out.Sizes = slices.Clone(in.Sizes)
	out.Modified = slices.Clone(in.Modified)
	return out
}

func removeSliceItem[T comparable](in []T, target T) []T {
	out := make([]T, 0, len(in))
	for _, v := range in {
		if v != target {
			out = append(out, v)
		}
	}
	return out
}

func nextSortOrder(cur model.SortOrder) model.SortOrder {
	switch cur {
	case "", model.SortRelevance:
		return model.SortModifiedDesc
	case model.SortModifiedDesc:
		return model.SortSizeDesc
	case model.SortSizeDesc:
		return model.SortNameAsc
	default:
		return model.SortRelevance
	}
}
