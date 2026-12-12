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
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/i18n"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// listRowKey keys every row inside VirtualList by stable result_id (NEVER raw basename! Spec §3.3).
type listRowKey struct {
	kind string
	id   string
}

type listRowEntry struct {
	key        listRowKey
	headerText string
	headerMeta string
	expandApps bool
	item       *model.SearchItem
	isLoadMore bool
}

// renderSearchView renders the separated Spotlight/Deziro Card-List Search window (v0.1.0).
// Built 100% with deziro-ui themed controls, active 4-material surface, and full zh-CN/en/eo i18n.
func (l *LauncherUI) renderSearchView(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	pad := float32(mat.Tokens.Padding)
	gap := float32(mat.Tokens.Gap)

	ui.Column().Key("search-surface").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Padding(pad),
			style.Gap(gap),
		).Children(func() {
		// 1. Elevated Search Bar Card + Surface Switch (Launchpad) + Theme Quick-Toggle + Settings/Diagnostics
		l.renderSearchHeader(c, kit, mat, sem, loc, vm)

		// 2. 4 Scope Pill Tabs (All [Apps & Filenames], Apps, Files, Content)
		l.renderScopeTabs(c, kit, mat, sem, loc, vm)

		// 3. Sleek Filter Chips Bar (for all/files/content) + Query AST / ScopeIncompatible warnings
		if vm.Scope != model.ScopeApps {
			l.renderFilterBar(c, kit, mat, sem, loc, vm)
		}
		if vm.QueryError != nil {
			l.renderQueryErrorBar(c, palette, sem, loc, vm.QueryError)
		}
		if len(vm.ScopeIncompatible) > 0 {
			l.renderIncompatibleFilterBar(c, kit, sem, loc, vm.ScopeIncompatible)
		}

		// 4. Non-focus-stealing Status & Indexing Banners
		l.renderStatusBanners(c, kit, palette, sem, vm)

		// 5. Main Card-List Body (Clean Search Empty State vs Card-List VirtualList)
		ui.Column().Key("search-body").
			Style(
				style.Grow(1),
				style.Width(style.Percent(100)),
				style.MinHeight(0),
				style.Overflow(style.Clip),
			).Children(func() {
			if vm.IsEmptyInput {
				l.renderSearchEmptyState(c, kit, mat, sem, loc, vm)
			} else {
				l.renderCardResultsList(c, kit, mat, sem, loc, vm)
			}
		})

		// 6. Bottom Shortcut & Toast Status Bar
		l.renderFooterBar(c, kit, palette, sem, mat, loc, vm)
	})
}

func (l *LauncherUI) renderSearchHeader(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)

	bar := ui.Row().Key("search-header-card").
		Style(
			style.Width(style.Percent(100)),
			style.Padding(8, 12),
			style.Align(style.Center),
			style.Gap(8),
		)
	mat.ApplyCardSurface(bar, false, palette.Accent, sem.AccentSoft, false)
	bar.Children(func() {
		// Brand squircle icon
		if l.logoBitmap != nil {
			ui.Image(l.logoBitmap).Style(style.Width(26), style.Height(26), style.Shrink(0))
		}

		// Primary deziro-ui SearchField with full IME composing guard (Spec QRY-006)
		ui.Box().Key("search-field-wrap").Style(style.Grow(1), style.MinWidth(0)).Children(func() {
			input := kit.SearchField(c, l.queryText, controls.SearchFieldOptions{
				Label:       loc.T("surface.search"),
				Placeholder: loc.T("search.placeholder"),
				Focus:       l.focusSearch,
				OnEdit: func(composing bool) {
					l.composing.Store(composing)
					if composing || l.syncingQuery {
						return
					}
					nextQ := l.queryText.Peek()
					if nextQ == l.vm.Peek().RawQuery {
						return
					}
					l.core.Dispatch(appcore.Action{
						Type:  appcore.ActionSetQuery,
						Query: nextQ,
					})
				},
				OnKey: l.handleSearchTextKey,
			})
			input.Search()
			l.searchInput = input
		})

		// Jump to macOS-style Launchpad
		kit.Button(c, controls.ButtonOptions{
			Label: loc.T("surface.launchpad"),
		}).Tooltip(loc.T("surface.switch_launchpad") + " (" + FormatHotkeyBindingLoc(loc, vm.LaunchpadHotkey) + ")").
			OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpad})
			})

		// Quick Light/Dark Toggle
		nextScheme := model.ColorSchemeDark
		schemeLabel := loc.T("settings.color_scheme.dark")
		if mat.Dark {
			nextScheme = model.ColorSchemeLight
			schemeLabel = loc.T("settings.color_scheme.light")
		}
		kit.Button(c, controls.ButtonOptions{
			Label: schemeLabel,
		}).Tooltip(loc.T("settings.appearance.color_scheme")).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetTheme, ColorScheme: nextScheme})
		})

		// Settings
		kit.Button(c, controls.ButtonOptions{
			Label: loc.T("nav.settings"),
		}).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
		})

		// Diagnostics
		kit.Button(c, controls.ButtonOptions{
			Label: loc.T("nav.diagnostics"),
		}).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionRefreshDiagnostics})
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewDiagnostics})
		})
	})
}

func (l *LauncherUI) renderScopeTabs(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	scopes := AllScopesFor(loc)

	ui.Row().Key("scope-tabs").
		Role(ui.RoleTabList).
		Label(loc.T("surface.search")).
		FocusGroup(ui.Horizontal).
		Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).
		Children(func() {
			for _, sm := range scopes {
				sm := sm
				active := vm.Scope == sm.Scope
				lbl := sm.Label
				if sm.Scope == model.ScopeAll {
					// Spec §3.1: ScopeAll MUST explicitly display "Apps & Filenames" / "应用与文件名"
					lbl = sm.Label + " · " + sm.Subtitle
				}
				kit.Button(c, controls.ButtonOptions{
					Label:   lbl,
					Primary: active,
				}).Key("scope-"+string(sm.Scope)).
					Role(ui.RoleTab).
					Tooltip(sm.Tooltip + " (" + sm.Shortcut + ")").
					AccessSelected(active).
					Checked(active).
					OnClick(func() {
						l.core.Dispatch(appcore.Action{
							Type:  appcore.ActionSetScope,
							Scope: sm.Scope,
						})
					})
			}

			ui.Box().Style(style.Grow(1))

			// Loading / Count status pill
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
			_ = sem
			_ = mat
		})
}

func (l *LauncherUI) renderFilterBar(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)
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
		).Children(func() {
		for _, tg := range typeChips {
			tg := tg
			active := slices.Contains(chips.Types, tg)
			l.renderChipButton(c, kit, palette, sem, mat, "type-"+string(tg), TypeGroupLabelLoc(loc, tg), active, func() {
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
			for _, kd := range []struct {
				val   model.EntryKindFilter
				label string
			}{
				{model.EntryKindFile, loc.T("filter.kind.file")},
				{model.EntryKindFolder, loc.T("filter.kind.folder")},
			} {
				kd := kd
				active := slices.Contains(chips.Kinds, kd.val)
				l.renderChipButton(c, kit, palette, sem, mat, "kind-"+string(kd.val), kd.label, active, func() {
					next := cloneFilters(chips)
					if active {
						next.Kinds = removeSliceItem(next.Kinds, kd.val)
					} else {
						next.Kinds = []model.EntryKindFilter{kd.val}
					}
					l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: next})
				})
			}
		}

		for _, md := range []struct {
			expr  string
			label string
			days  int
		}{
			{"today", loc.T("filter.modified.today"), 0},
			{"7d", loc.T("filter.modified.7d"), 7},
			{"30d", loc.T("filter.modified.30d"), 30},
		} {
			md := md
			active := len(chips.Modified) > 0 && chips.Modified[0].RawExpr == md.expr
			l.renderChipButton(c, kit, palette, sem, mat, "mod-"+md.expr, md.label, active, func() {
				next := cloneFilters(chips)
				if active {
					next.Modified = nil
				} else {
					now := time.Now()
					var after time.Time
					if md.days == 0 {
						y, m, d := now.Date()
						after = time.Date(y, m, d, 0, 0, 0, 0, now.Location())
					} else {
						after = now.AddDate(0, 0, -md.days)
					}
					next.Modified = []model.TimeRangeFilter{{After: &after, RawExpr: md.expr}}
				}
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: next})
			})
		}

		// Size preset (>10MiB)
		sizeActive := len(chips.Sizes) > 0
		l.renderChipButton(c, kit, palette, sem, mat, "size-10m", ">10MiB", sizeActive, func() {
			next := cloneFilters(chips)
			if sizeActive {
				next.Sizes = nil
			} else {
				minB := int64(10 << 20)
				next.Sizes = []model.SizeFilter{{MinBytes: &minB, MinExclusive: true, RawExpr: ">10MiB"}}
			}
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: next})
		})

		// Sort cycle
		sortOrderList := []model.SortOrder{
			model.SortRelevance,
			model.SortNameAsc,
			model.SortModifiedDesc,
			model.SortSizeDesc,
		}
		l.renderChipButton(c, kit, palette, sem, mat, "sort-cycle", loc.T("filter.sort")+": "+SortOrderLabelLoc(loc, vm.Sort), vm.Sort != model.SortRelevance, func() {
			idx := slices.Index(sortOrderList, vm.Sort)
			nextSort := sortOrderList[(idx+1)%len(sortOrderList)]
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetSort, Sort: nextSort})
		})

		if !chips.IsEmpty() {
			l.renderChipButton(c, kit, palette, sem, mat, "clear-chips", loc.T("search.filter.clear"), false, func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: model.QueryFilters{}})
			})
		}
	})
}

func (l *LauncherUI) renderChipButton(c *ui.Context, kit controls.Kit, palette *ui.Theme, sem SemanticColors, mat MaterialSpec, key, label string, active bool, onClick func()) {
	compact := kit.WithCompactControls()
	compact.Button(c, controls.ButtonOptions{
		Label:   label,
		Primary: active,
	}).Key(key).AccessSelected(active).Checked(active).Style(style.Shrink(0)).OnClick(onClick)
	_ = palette
	_ = sem
	_ = mat
}

func (l *LauncherUI) renderQueryErrorBar(c *ui.Context, palette *ui.Theme, sem SemanticColors, loc i18n.Localizer, qerr *model.AppError) {
	msg := loc.Tf("error.invalid_query", qerr.Message)
	ui.Row().Key("query-error-bar").Role(ui.RoleAlert).
		Style(
			style.Width(style.Percent(100)),
			style.Padding(6, 10),
			style.Radius(8),
			style.Background(sem.ErrorBg),
			style.BorderWidth(1),
			style.BorderColor(sem.ErrorBorder),
			style.Align(style.Center),
			style.Gap(8),
		).Children(func() {
		ui.Text(msg).Style(style.TextColor(sem.ErrorText), style.Wrap(true), style.Grow(1))
	})
	_ = c
	_ = palette
}

func (l *LauncherUI) renderIncompatibleFilterBar(c *ui.Context, kit controls.Kit, sem SemanticColors, loc i18n.Localizer, incompat []string) {
	ui.Row().Key("incompat-filter-bar").Role(ui.RoleStatus).
		Style(
			style.Width(style.Percent(100)),
			style.Padding(6, 10),
			style.Radius(8),
			style.Background(sem.WarnBg),
			style.BorderWidth(1),
			style.BorderColor(sem.WarnBorder),
			style.Align(style.Center),
			style.Gap(8),
		).Children(func() {
		ui.Text(loc.Tf("search.filter.incompatible", strings.Join(incompat, ", "))).
			Style(style.TextColor(sem.WarnText), style.Grow(1), style.Wrap(true))
		kit.Button(c, controls.ButtonOptions{Label: loc.T("search.filter.clear")}).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionClearIncompatibleFilter})
		})
	})
}

func (l *LauncherUI) renderStatusBanners(c *ui.Context, kit controls.Kit, palette *ui.Theme, sem SemanticColors, vm appcore.ViewModel) {
	if vm.Banner != nil {
		bg, border, fg := sem.AccentSoft, palette.Accent, palette.Text
		role := ui.RoleStatus
		switch vm.Banner.Severity {
		case "error":
			bg, border, fg = sem.ErrorBg, sem.ErrorBorder, sem.ErrorText
			role = ui.RoleAlert
		case "warning":
			bg, border, fg = sem.WarnBg, sem.WarnBorder, sem.WarnText
		}
		ui.Row().Key("status-banner").Role(role).
			Style(
				style.Width(style.Percent(100)),
				style.Padding(8, 12),
				style.Radius(10),
				style.Background(bg),
				style.BorderWidth(1),
				style.BorderColor(border),
				style.Align(style.Center),
				style.Gap(8),
			).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				if vm.Banner.Title != "" {
					ui.Text(vm.Banner.Title).Style(style.TextColor(fg), style.FontWeight(style.Weight(600)))
				}
				if vm.Banner.Message != "" {
					ui.Text(vm.Banner.Message).Style(style.TextColor(fg), style.Wrap(true))
				}
			})
			if vm.Banner.ActionLabel != "" {
				kit.Button(c, controls.ButtonOptions{Label: vm.Banner.ActionLabel}).OnClick(func() {
					switch vm.Banner.ActionKind {
					case model.ActionRetrySource:
						l.core.Dispatch(appcore.Action{Type: appcore.ActionResumeIndex, SourceID: vm.Banner.SourceID})
					case model.ActionRemoveSource:
						l.core.Dispatch(appcore.Action{Type: appcore.ActionRemoveSource, SourceID: vm.Banner.SourceID})
					default:
						l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
					}
				})
			}
		})
	}
}

// renderSearchEmptyState renders a clean, focused Card-List Search empty state (separated from the Launchpad grid).
func (l *LauncherUI) renderSearchEmptyState(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	ui.ScrollView().Key("search-empty-scroll").
		Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0)).
		Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Padding(4, 2), style.Gap(12)).Children(func() {
				if vm.Scope == model.ScopeContent {
					l.renderContentEmptyState(c, kit, mat, sem, loc, vm)
					return
				}

				// Hero Quick-Start Card (with jump to separated Launchpad)
				hero := ui.Row().Key("search-hero-card").
					Style(style.Width(style.Percent(100)), style.Padding(16, 18), style.Align(style.Center), style.Gap(14))
				mat.ApplyCardSurface(hero, false, palette.Accent, sem.AccentSoft, false)
				hero.Children(func() {
					if l.logoBitmap != nil {
						ui.Image(l.logoBitmap).Style(style.Width(44), style.Height(44), style.Shrink(0))
					}
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
						ui.Text(loc.T("search.empty.title")).Style(
							style.TextColor(palette.Text),
							style.FontSize(float32(mat.Tokens.FontSize+2)),
							style.FontWeight(style.Weight(600)),
						)
						ui.Text(loc.T("search.empty.subtitle")).Style(
							style.TextColor(palette.TextMuted),
							style.Wrap(true),
						)
					})
					kit.Button(c, controls.ButtonOptions{
						Label:   loc.T("search.empty.open_lp"),
						Primary: true,
					}).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenLaunchpad})
					})
				})

				// Pinned Quick Shortcuts Card (compact pill strip, NOT the full Launchpad grid)
				if len(vm.PinnedApps) > 0 {
					pinnedCard := ui.Column().Key("search-pinned-card").
						Style(style.Width(style.Percent(100)), style.Padding(12, 14), style.Gap(8))
					mat.ApplyCardSurface(pinnedCard, false, palette.Accent, sem.AccentSoft, false)
					pinnedCard.Children(func() {
						ui.Text(loc.T("search.empty.pinned")).Style(
							style.TextColor(palette.TextMuted),
							style.FontWeight(style.Weight(600)),
							style.FontSize(12),
						)
						ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8)).Children(func() {
							maxPin := min(len(vm.PinnedApps), 8)
							for i := 0; i < maxPin; i++ {
								app := vm.PinnedApps[i]
								kit.Button(c, controls.ButtonOptions{Label: app.Entry.DisplayName}).
									Key("qpin-"+app.Entry.AppID).
									OnClick(func() {
										l.core.Dispatch(appcore.Action{
											Type:       appcore.ActionInvokeItem,
											ResultID:   app.SearchItem.ResultID,
											ItemAction: model.ActionLaunch,
										})
									})
							}
						})
					})
				}

				// Recent Searches & Recent Items Card
				if len(vm.RecentQueries) > 0 || len(vm.RecentItems) > 0 {
					histCard := ui.Column().Key("search-recent-card").
						Style(style.Width(style.Percent(100)), style.Padding(12, 14), style.Gap(8))
					mat.ApplyCardSurface(histCard, false, palette.Accent, sem.AccentSoft, false)
					histCard.Children(func() {
						if len(vm.RecentQueries) > 0 {
							ui.Text(loc.T("search.empty.recent")).Style(
								style.TextColor(palette.TextMuted),
								style.FontWeight(style.Weight(600)),
								style.FontSize(12),
							)
							ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
								maxQ := min(len(vm.RecentQueries), 6)
								for i := 0; i < maxQ; i++ {
									rq := vm.RecentQueries[i]
									lbl := fmt.Sprintf("[%s] %s", ScopeMetaForLoc(loc, rq.Scope).Label, rq.RawQuery)
									l.renderChipButton(c, kit, palette, sem, mat, "hist-"+rq.ID, lbl, false, func() {
										l.core.Dispatch(appcore.Action{Type: appcore.ActionApplyHistoryQuery, HistoryEntryID: rq.ID})
									})
								}
							})
						}
						if len(vm.RecentItems) > 0 {
							maxR := min(len(vm.RecentItems), 5)
							for i := 0; i < maxR; i++ {
								ri := vm.RecentItems[i]
								ui.Row().Key("recent-item-"+ri.ResultID).
									Style(
										style.Width(style.Percent(100)),
										style.Padding(6, 10),
										style.Radius(8),
										style.Background(sem.SurfaceAlt),
										style.Align(style.Center),
										style.Gap(8),
									).Children(func() {
									ui.Text(ri.DisplayName).Style(style.TextColor(palette.Text), style.FontWeight(style.Weight(500)))
									if ri.DisplayPath != "" {
										ui.Text(ri.DisplayPath).Style(
											style.TextColor(palette.TextMuted),
											style.Grow(1),
											style.FontSize(11),
											style.MaxLines(1),
											style.Ellipsis("…"),
										)
									}
									if !ri.Available {
										l.renderTag(palette, sem, mat, loc.T("badge.unavailable"), sem.WarnBg, sem.WarnText)
									}
								})
							}
						}
					})
				}
			})
		})
}

func (l *LauncherUI) renderContentEmptyState(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	card := ui.Column().Key("content-empty-card").
		Style(style.Width(style.Percent(100)), style.Padding(18), style.Gap(10))
	mat.ApplyCardSurface(card, false, palette.Accent, sem.AccentSoft, false)
	card.Children(func() {
		ui.Text(loc.T("search.content.unconfigured.title")).Style(
			style.TextColor(palette.Text),
			style.FontSize(float32(mat.Tokens.FontSize+1)),
			style.FontWeight(style.Weight(600)),
		)
		desc := vm.ContentCoverageSummary
		if desc == "" {
			desc = loc.T("search.content.unconfigured.desc")
		}
		ui.Text(desc).Style(style.TextColor(palette.TextMuted), style.Wrap(true))

		ui.Row().Style(style.Gap(8)).Children(func() {
			kit.Button(c, controls.ButtonOptions{
				Label:   loc.T("search.content.unconfigured.cta"),
				Primary: !vm.ContentConfigured,
			}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalContentSetup})
			})
			kit.Button(c, controls.ButtonOptions{Label: loc.T("nav.settings")}).OnClick(func() {
				l.settingsTab.Set("sources")
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
			})
		})
	})
}

// renderCardResultsList renders results as spaced elevated Cards inside deziro-ui VirtualList.
func (l *LauncherUI) renderCardResultsList(c *ui.Context, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	rows := l.buildResultRows(loc, vm)
	keys := make([]any, len(rows))
	for i, r := range rows {
		keys[i] = r.key
	}

	patterns.VirtualList(l.listState, patterns.VirtualListOptions{
		Items: func() []any { return keys },
		Label: loc.T("surface.search"),
		Gap:   8,
		Row: func(row ui.ListRow) {
			idx := ui.Untrack(row.Index)
			if idx < 0 || idx >= len(rows) {
				return
			}
			entry := rows[idx]
			switch {
			case entry.isLoadMore:
				l.renderLoadMoreRow(c, kit, palette, sem, loc, vm)
			case entry.item == nil:
				l.renderSectionHeaderRow(c, kit, palette, mat, loc, entry)
			default:
				l.renderSearchResultCard(c, kit, palette, sem, mat, loc, vm, *entry.item)
			}
		},
		Empty: func() {
			l.renderNoResultsEmpty(c, kit, palette, sem, mat, loc, vm)
		},
	})
}

func (l *LauncherUI) buildResultRows(loc i18n.Localizer, vm appcore.ViewModel) []listRowEntry {
	var rows []listRowEntry
	if len(vm.AppResults) > 0 {
		shownApps := vm.AppResults
		if vm.Scope == model.ScopeAll && !vm.AppsExpanded && len(shownApps) > 5 {
			shownApps = shownApps[:5]
		}
		totalApps := max(vm.AppResultsTotal, len(vm.AppResults))
		rows = append(rows, listRowEntry{
			key:        listRowKey{kind: "hdr", id: "apps"},
			headerText: loc.T("search.scope.apps"),
			headerMeta: fmt.Sprintf("%d", totalApps),
			expandApps: totalApps > len(shownApps) || vm.AppsExpanded,
		})
		for i := range shownApps {
			it := shownApps[i]
			rows = append(rows, listRowEntry{
				key:  listRowKey{kind: "item", id: it.ResultID},
				item: &it,
			})
		}
	}

	if len(vm.FileResults) > 0 {
		rows = append(rows, listRowEntry{
			key:        listRowKey{kind: "hdr", id: "files"},
			headerText: loc.T("search.scope.files"),
			headerMeta: FormatCountLoc(loc, vm.ResultCount),
		})
		for i := range vm.FileResults {
			it := vm.FileResults[i]
			rows = append(rows, listRowEntry{
				key:  listRowKey{kind: "item", id: it.ResultID},
				item: &it,
			})
		}
	}

	if len(vm.ContentResults) > 0 {
		meta := FormatCountLoc(loc, vm.ResultCount)
		if vm.Coverage.Partial {
			meta = loc.T("badge.partial") + " · " + meta
		}
		rows = append(rows, listRowEntry{
			key:        listRowKey{kind: "hdr", id: "content"},
			headerText: loc.T("search.scope.content"),
			headerMeta: meta,
		})
		for i := range vm.ContentResults {
			it := vm.ContentResults[i]
			rows = append(rows, listRowEntry{
				key:  listRowKey{kind: "item", id: it.ResultID},
				item: &it,
			})
		}
	}

	if vm.HasMore {
		rows = append(rows, listRowEntry{
			key:        listRowKey{kind: "footer", id: "load-more"},
			isLoadMore: true,
		})
	}
	return rows
}

func (l *LauncherUI) renderSectionHeaderRow(c *ui.Context, kit controls.Kit, palette *ui.Theme, mat MaterialSpec, loc i18n.Localizer, entry listRowEntry) {
	vm := l.vm.Peek()
	ui.Row().Key("hdr-"+entry.key.id).
		Style(
			style.Width(style.Percent(100)),
			style.Padding(4, 6),
			style.Align(style.Center),
			style.Gap(8),
		).Children(func() {
		ui.Text(entry.headerText).Style(
			style.TextColor(palette.TextMuted),
			style.FontWeight(style.Weight(600)),
			style.FontSize(12),
		)
		if entry.headerMeta != "" {
			ui.Text(entry.headerMeta).Style(
				style.TextColor(palette.TextMuted),
				style.FontSize(11),
			)
		}
		ui.Box().Style(style.Grow(1))
		if entry.expandApps {
			total := max(vm.AppResultsTotal, len(vm.AppResults))
			lbl := loc.Tf("search.expand_apps", total)
			if vm.AppsExpanded {
				lbl = loc.T("search.collapse_apps")
			}
			kit.WithCompactControls().Button(c, controls.ButtonOptions{Label: lbl}).
				Expanded(vm.AppsExpanded).
				OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionToggleExpandApps})
				})
		}
	})
	_ = mat
}

func (l *LauncherUI) renderSearchResultCard(c *ui.Context, kit controls.Kit, palette *ui.Theme, sem SemanticColors, mat MaterialSpec, loc i18n.Localizer, vm appcore.ViewModel, item model.SearchItem) {
	selected := vm.SelectedResultID == item.ResultID

	card := ui.Row().
		Key("card-" + item.ResultID).
		Role(ui.RoleListItem).
		Label(item.DisplayName + " " + item.DisplayPath).
		AccessSelected(selected).
		FocusRing(true).
		Style(
			style.Width(style.Percent(100)),
			style.Padding(10, 14),
			style.Align(style.Center),
			style.Gap(12),
			style.Cursor(style.CursorPointer),
		).
		OnClick(func() {
			if selected {
				l.core.Dispatch(appcore.Action{
					Type:     appcore.ActionExecuteSelected,
					ResultID: item.ResultID,
				})
			} else {
				l.core.Dispatch(appcore.Action{
					Type:     appcore.ActionSelectResult,
					ResultID: item.ResultID,
				})
			}
		})
	mat.ApplyCardSurface(card, selected, palette.Accent, sem.AccentSoft, true)

	card.Children(func() {
		// 40x40 rounded icon squircle container
		iconWell := ui.Box().PassThrough(true).Style(
			style.Width(40),
			style.Height(40),
			style.Radius(10),
			style.Background(sem.SurfaceAlt),
			style.BorderWidth(1),
			style.BorderColor(mat.CardBorder),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Shrink(0),
		)
		iconWell.Children(func() {
			ui.Dynamic(func() {
				_ = l.iconRev.Get()
				if bmp := l.resolveItemIcon(item, palette.Dark, 48); bmp != nil {
					ui.Image(bmp).PassThrough(true).Style(style.Width(28), style.Height(28))
				} else {
					ui.Icon(GlyphForItem(item.Kind, item.Type)).PassThrough(true).Style(
						style.Width(22), style.Height(22),
						style.TextColor(palette.Accent),
					)
				}
			})
		})

		// Card Body: Bold Title + Status Pills + Metadata Line + Content Snippet Cards
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
				ui.Text(item.DisplayName).Style(
					style.TextColor(palette.Text),
					style.FontWeight(style.Weight(600)),
					style.MaxLines(1),
					style.Ellipsis("…"),
				)
				if item.Pinned {
					l.renderTag(palette, sem, mat, loc.T("badge.pinned"), sem.OkBg, sem.OkText)
				}
				if item.Offline {
					l.renderTag(palette, sem, mat, loc.T("badge.offline"), sem.WarnBg, sem.WarnText)
				}
				if item.Stale || item.MatchInfo.ContentStale {
					l.renderTag(palette, sem, mat, loc.T("badge.stale"), sem.WarnBg, sem.WarnText)
				}
				if item.MatchInfo.ContentTruncated {
					l.renderTag(palette, sem, mat, loc.T("badge.truncated"), sem.WarnBg, sem.WarnText)
				}
				if item.Unavailable {
					l.renderTag(palette, sem, mat, loc.T("badge.unavailable"), sem.ErrorBg, sem.ErrorText)
				}
			})

			metaParts := make([]string, 0, 4)
			if item.DisplayPath != "" {
				metaParts = append(metaParts, item.DisplayPath)
			}
			if item.Kind != model.ItemKindApp {
				metaParts = append(metaParts, TypeGroupLabelLoc(loc, item.Type))
			}
			if sz := FormatBytes(item.SizeBytes); sz != "" {
				metaParts = append(metaParts, sz)
			}
			if mt := FormatModTime(item.ModTime, time.Now()); mt != "" {
				metaParts = append(metaParts, mt)
			}
			if len(metaParts) > 0 {
				ui.Text(strings.Join(metaParts, " · ")).Style(
					style.TextColor(palette.TextMuted),
					style.FontSize(12),
					style.MaxLines(1),
					style.Ellipsis("…"),
				)
			}

			// Nested content snippet cards (max 2, verified line/page pill ONLY)
			if len(item.MatchInfo.Snippets) > 0 {
				maxSnip := min(len(item.MatchInfo.Snippets), 2)
				for i := 0; i < maxSnip; i++ {
					sn := item.MatchInfo.Snippets[i]
					ui.Row().Style(
						style.Width(style.Percent(100)),
						style.Padding(6, 10),
						style.Radius(8),
						style.Background(sem.SurfaceAlt),
						style.BorderWidth(1),
						style.BorderColor(mat.CardBorder),
						style.Gap(8),
						style.Align(style.Start),
					).Children(func() {
						if locStr := FormatSnippetLocationLoc(loc, sn); locStr != "" {
							l.renderTag(palette, sem, mat, locStr, sem.BadgeBg, palette.Accent)
						}
						ui.Text(sn.Text).Style(
							style.TextColor(palette.Text),
							style.FontSize(12),
							style.Wrap(true),
							style.Grow(1),
						)
					})
				}
			}
		})

		// Selected Card Quick-Action Buttons (100% deziro-ui themed controls)
		if selected {
			compact := kit.WithCompactControls()
			ui.Row().Style(style.Shrink(0), style.Gap(5), style.Align(style.Center)).Children(func() {
				for _, act := range pickQuickActions(item) {
					act := act
					compact.Button(c, controls.ButtonOptions{
						Label:   ActionLabelLoc(loc, act),
						Primary: act == model.ActionLaunch || act == model.ActionOpen,
					}).OnClick(func() {
						l.core.Dispatch(appcore.Action{
							Type:       appcore.ActionInvokeItem,
							ResultID:   item.ResultID,
							ItemAction: act,
						})
					})
				}
			})
		}
	})
}

func pickQuickActions(item model.SearchItem) []model.ActionKind {
	preferred := []model.ActionKind{
		model.ActionLaunch,
		model.ActionOpen,
		model.ActionReveal,
		model.ActionCopyPath,
		model.ActionCopyAppID,
		model.ActionPin,
		model.ActionUnpin,
		model.ActionEdit,
		model.ActionHide,
		model.ActionAddToLauncher,
	}
	var out []model.ActionKind
	for _, p := range preferred {
		if hasAction(item.AvailableActions, p) {
			out = append(out, p)
			if len(out) >= 4 {
				break
			}
		}
	}
	return out
}

func (l *LauncherUI) renderTag(palette *ui.Theme, sem SemanticColors, mat MaterialSpec, text string, bg, fg style.Color) {
	ui.Box().Style(
		style.Padding(2, 7),
		style.Radius(6),
		style.Background(bg),
		style.Shrink(0),
	).Children(func() {
		ui.Text(text).Style(
			style.TextColor(fg),
			style.FontSize(11),
			style.FontWeight(style.Weight(500)),
		)
	})
	_ = palette
	_ = sem
	_ = mat
}

func (l *LauncherUI) renderLoadMoreRow(c *ui.Context, kit controls.Kit, palette *ui.Theme, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	ui.Row().Key("load-more-row").
		Style(style.Width(style.Percent(100)), style.Padding(8, 12), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).
		Children(func() {
			kit.Button(c, controls.ButtonOptions{
				Label: loc.T("search.load_more"),
				Busy:  vm.LoadingFiles || vm.LoadingContent,
			}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionLoadMore})
			})
			if vm.Coverage.Partial {
				ui.Text(loc.T("badge.partial")).Style(style.TextColor(sem.WarnText))
			}
			_ = palette
		})
}

func (l *LauncherUI) renderNoResultsEmpty(c *ui.Context, kit controls.Kit, palette *ui.Theme, sem SemanticColors, mat MaterialSpec, loc i18n.Localizer, vm appcore.ViewModel) {
	card := ui.Column().Key("no-results").
		Style(style.Width(style.Percent(100)), style.Padding(28), style.Align(style.Center), style.Gap(8))
	mat.ApplyCardSurface(card, false, palette.Accent, sem.AccentSoft, false)
	card.Children(func() {
		if vm.ResultError != nil {
			ui.Text(vm.ResultError.Message).Role(ui.RoleAlert).Style(style.TextColor(sem.ErrorText), style.Wrap(true))
			if vm.ResultError.Code == model.ErrContentNotConfigured {
				kit.Button(c, controls.ButtonOptions{Label: loc.T("search.content.unconfigured.cta"), Primary: true}).OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalContentSetup})
				})
			}
			return
		}
		if vm.LoadingApps || vm.LoadingFiles || vm.LoadingContent {
			ui.Text(loc.T("search.loading")).Role(ui.RoleStatus).Busy(true).Style(style.TextColor(palette.TextMuted))
			return
		}
		ui.Text(loc.T("search.no_results.title")).Style(style.TextColor(palette.Text), style.FontWeight(style.Weight(600)))
		ui.Text(loc.T("search.no_results.subtitle")).Style(style.TextColor(palette.TextMuted), style.Wrap(true))
	})
}

func (l *LauncherUI) renderFooterBar(c *ui.Context, kit controls.Kit, palette *ui.Theme, sem SemanticColors, mat MaterialSpec, loc i18n.Localizer, vm appcore.ViewModel) {
	ui.Row().Key("launcher-footer").
		Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(10)).
		Children(func() {
			hints := strings.Join([]string{
				loc.T("shortcut.hint.enter"),
				loc.T("shortcut.hint.reveal"),
				loc.T("shortcut.hint.copy"),
				loc.T("shortcut.hint.esc"),
			}, " · ")
			ui.Text(hints).Style(style.TextColor(palette.TextMuted), style.FontSize(11))

			ui.Box().Style(style.Grow(1))

			// Transient Toast feedback
			if vm.Toast != nil && vm.Toast.Message != "" {
				bg, fg := sem.OkBg, sem.OkText
				if vm.Toast.Severity == "error" {
					bg, fg = sem.ErrorBg, sem.ErrorText
				} else if vm.Toast.Severity == "warning" {
					bg, fg = sem.WarnBg, sem.WarnText
				}
				ui.Row().Key("toast-pill").Role(ui.RoleStatus).
					Style(style.Padding(3, 10), style.Radius(8), style.Background(bg), style.Align(style.Center)).
					Children(func() {
						ui.Text(vm.Toast.Message).Style(style.TextColor(fg), style.FontSize(11))
					})
			}

			// Active Material & Search Gesture Hotkey Pill
			matLabel := loc.T("settings.material." + string(mat.Material))
			hkLabel := FormatHotkeyBindingLoc(loc, vm.SearchHotkey)
			ui.Text(fmt.Sprintf("%s · %s", matLabel, hkLabel)).
				Style(style.TextColor(palette.TextMuted), style.FontSize(11))
			_ = kit
		})
}

func cloneFilters(in model.QueryFilters) model.QueryFilters {
	return model.QueryFilters{
		Types:      append([]model.TypeGroup(nil), in.Types...),
		Extensions: append([]string(nil), in.Extensions...),
		Kinds:      append([]model.EntryKindFilter(nil), in.Kinds...),
		InPaths:    append([]string(nil), in.InPaths...),
		Sizes:      append([]model.SizeFilter(nil), in.Sizes...),
		Modified:   append([]model.TimeRangeFilter(nil), in.Modified...),
	}
}

func removeSliceItem[T comparable](items []T, target T) []T {
	out := make([]T, 0, len(items))
	for _, it := range items {
		if it != target {
			out = append(out, it)
		}
	}
	return out
}

func shortBase(p string) string {
	p = strings.TrimRight(p, `/\`)
	if p == "" {
		return p
	}
	idx := strings.LastIndexAny(p, `/\`)
	if idx >= 0 && idx+1 < len(p) {
		return p[idx+1:]
	}
	return p
}
