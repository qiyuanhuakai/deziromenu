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
	"github.com/qiyuanhuakai/deziro-ui/packages/ui-native/theme"
	"github.com/qiyuanhuakai/deziromenu/internal/appcore"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// listRowKind distinguishes section headers, result rows, and pagination controls inside VirtualList.
// All keys are stable (NEVER raw basename!) per Spec §3.3.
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

func (l *LauncherUI) renderLauncherView(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	pad := float32(tokens.Padding)
	gap := float32(tokens.Gap)

	ui.Column().Key("launcher-main").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Padding(pad),
			style.Gap(gap),
		).Children(func() {
		// 1. Top Search Bar + Utility Toolbar
		l.renderSearchHeader(c, kit, tokens, sem, vm)

		// 2. Scope Tabs Bar (综合[应用与文件名], 应用, 文件, 内容)
		l.renderScopeTabs(c, kit, tokens, sem, vm)

		// 3. Filter Bar Chips (for all/files/content) + Query AST error / ScopeIncompatible banner
		if vm.Scope != model.ScopeApps {
			l.renderFilterBar(c, kit, tokens, sem, vm)
		}
		if vm.QueryError != nil {
			l.renderQueryErrorBar(c, palette, sem, vm.QueryError)
		}
		if len(vm.ScopeIncompatible) > 0 {
			l.renderIncompatibleFilterBar(c, kit, sem, vm.ScopeIncompatible)
		}

		// 4. Non-focus-stealing Status Banner (index progress, offline/corrupt/permission/reconnect/partial)
		l.renderStatusBanners(c, kit, palette, sem, vm)

		// 5. Main Content Area (Empty State vs Virtualized Results List)
		body := ui.Column().Key("launcher-body").
			Style(
				style.Grow(1),
				style.Width(style.Percent(100)),
				style.MinHeight(0),
				style.Background(palette.Surface),
				style.BorderWidth(1),
				style.BorderColor(palette.Border),
				style.Radius(float32(tokens.Radius)),
				style.Overflow(style.Clip),
			)
		body.Children(func() {
			if vm.IsEmptyInput {
				l.renderEmptyState(c, kit, tokens, sem, vm)
			} else {
				l.renderResultsList(c, kit, tokens, sem, vm)
			}
		})

		// 6. Bottom Action & Status Footer + Transient Toast
		l.renderFooterBar(c, kit, palette, sem, vm)
	})
}

func (l *LauncherUI) renderSearchHeader(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	placeholder := "搜索应用、文件名或输入过滤条件（如 ext:pdf modified:7d）…"
	switch vm.Scope {
	case model.ScopeApps:
		placeholder = "搜索已安装或手动添加的应用（支持拼音/别名）…"
	case model.ScopeFiles:
		placeholder = "搜索文件名与路径（支持 type: ext: kind: in: size: modified:）…"
	case model.ScopeContent:
		placeholder = "在已配置内容目录内搜索正文…"
	}

	ui.Row().Key("search-header").
		Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8)).
		Children(func() {
			// Primary SearchField using deziro-ui Native with full IME composition guard (Spec QRY-006)
			ui.Box().Key("search-field-wrap").Style(style.Grow(1), style.MinWidth(0)).Children(func() {
				input := kit.SearchField(c, l.queryText, controls.SearchFieldOptions{
					Label:       "搜索输入框",
					Placeholder: placeholder,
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

			// Incognito toggle indicator
			incognitoBtn := kit.Button(c, controls.ButtonOptions{
				Label:   "隐身模式",
				Primary: vm.Incognito,
			}).Tooltip("本次会话隐身模式（不记录搜索历史与使用统计）").
				Checked(vm.Incognito).
				OnClick(func() {
					l.core.Dispatch(appcore.Action{
						Type:    appcore.ActionSetIncognito,
						Enabled: !vm.Incognito,
					})
				})
			_ = incognitoBtn

			// Add Manual App button
			kit.Button(c, controls.ButtonOptions{
				Label: "+ 应用",
			}).Tooltip("手动添加应用或快捷入口").OnClick(func() {
				l.core.Dispatch(appcore.Action{
					Type:  appcore.ActionOpenModal,
					Modal: appcore.ModalAddApp,
				})
			})

			// Settings button
			kit.Button(c, controls.ButtonOptions{
				Label: "设置",
			}).Tooltip("打开设置（搜索位置、快捷键、外观、历史）").OnClick(func() {
				l.core.Dispatch(appcore.Action{
					Type: appcore.ActionSetView,
					View: appcore.ViewSettings,
				})
			})

			// Diagnostics button
			kit.Button(c, controls.ButtonOptions{
				Label: "诊断",
			}).Tooltip("查看版本、能力、内存与索引诊断").OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionRefreshDiagnostics})
				l.core.Dispatch(appcore.Action{
					Type: appcore.ActionSetView,
					View: appcore.ViewDiagnostics,
				})
			})

			_ = palette
			_ = sem
		})
}

func (l *LauncherUI) renderScopeTabs(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	ui.Row().Key("scope-tabs").
		Role(ui.RoleTabList).
		Label("搜索范围").
		FocusGroup(ui.Horizontal).
		Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).
		Children(func() {
			for _, sm := range AllScopes {
				sm := sm
				active := vm.Scope == sm.Scope
				bg := palette.Surface
				fg := palette.Text
				subFg := palette.TextMuted
				border := palette.Border
				if active {
					bg = palette.Accent
					fg = palette.AccentText
					subFg = palette.AccentText
					border = palette.Accent
				}
				btn := ui.ButtonBase().
					Key("scope-" + string(sm.Scope)).
					Role(ui.RoleTab).
					Label(sm.Label + "（" + sm.Subtitle + "）").
					Tooltip(sm.Tooltip).
					AccessSelected(active).
					Checked(active).
					FocusRing(true).
					Style(
						style.Padding(6, 10),
						style.Radius(float32(tokens.Radius)),
						style.Background(bg),
						style.BorderWidth(1),
						style.BorderColor(border),
						style.Cursor(style.CursorPointer),
						style.Align(style.Center),
						style.Gap(6),
					).
					OnClick(func() {
						l.core.Dispatch(appcore.Action{
							Type:  appcore.ActionSetScope,
							Scope: sm.Scope,
						})
					})
				btn.Children(func() {
					ui.Text(sm.Label).PassThrough(true).Style(
						style.TextColor(fg),
						style.FontWeight(style.Weight(600)),
					)
					// Spec §3.1: ScopeAll MUST explicitly display "应用与文件名"
					if sm.Scope == model.ScopeAll {
						ui.Text(sm.Subtitle).PassThrough(true).Style(
							style.TextColor(subFg),
							style.FontSize(float32(max(10, tokens.FontSize-3))),
						)
					}
					ui.Text(sm.Shortcut).PassThrough(true).Style(
						style.TextColor(subFg),
						style.FontSize(float32(max(10, tokens.FontSize-3))),
					)
				})
			}

			ui.Box().Style(style.Grow(1))

			// Live result count / loading badge (non-focus-stealing)
			loading := vm.LoadingApps || vm.LoadingFiles || vm.LoadingContent
			if loading {
				ui.Text("检索中…").Role(ui.RoleStatus).Busy(true).Style(
					style.TextColor(palette.Accent),
					style.FontSize(float32(max(11, tokens.FontSize-2))),
				)
			} else if !vm.IsEmptyInput {
				if cnt := FormatCount(vm.ResultCount); cnt != "" {
					ui.Text(cnt).Role(ui.RoleStatus).Style(
						style.TextColor(palette.TextMuted),
						style.FontSize(float32(max(11, tokens.FontSize-2))),
					)
				}
			}
			_ = sem
		})
}

func (l *LauncherUI) renderFilterBar(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	chips := vm.FilterChips

	typeChips := []struct {
		tg    model.TypeGroup
		label string
	}{
		{model.TypeGroupDocument, "文档"},
		{model.TypeGroupCode, "代码"},
		{model.TypeGroupImage, "图片"},
		{model.TypeGroupArchive, "压缩包"},
		{model.TypeGroupAudio, "音频"},
		{model.TypeGroupVideo, "视频"},
	}

	ui.Row().Key("filter-bar").
		Role(ui.RoleGroup).
		Label("筛选与排序").
		Style(
			style.Width(style.Percent(100)),
			style.Overflow(style.ScrollX),
			style.Align(style.Center),
			style.Gap(5),
		).Children(func() {
		// Type group chips (OR within same dimension, AND across dimensions per QRY-002)
		for _, tc := range typeChips {
			tc := tc
			active := slices.Contains(chips.Types, tc.tg)
			l.renderChipButton(c, palette, sem, tokens, "type-"+string(tc.tg), tc.label, active, func() {
				next := cloneFilters(chips)
				if active {
					next.Types = removeSliceItem(next.Types, tc.tg)
				} else {
					next.Types = append(next.Types, tc.tg)
				}
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: next})
			})
		}

		// Kind filter chips (file / folder) - valid in all/files
		if vm.Scope != model.ScopeContent {
			for _, kd := range []struct {
				val   model.EntryKindFilter
				label string
			}{
				{model.EntryKindFile, "仅文件"},
				{model.EntryKindFolder, "仅文件夹"},
			} {
				kd := kd
				active := slices.Contains(chips.Kinds, kd.val)
				l.renderChipButton(c, palette, sem, tokens, "kind-"+string(kd.val), kd.label, active, func() {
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

		// Modified time preset chips
		for _, md := range []struct {
			expr  string
			label string
			days  int
		}{
			{"today", "今天", 0},
			{"7d", "7天内", 7},
			{"30d", "30天内", 30},
		} {
			md := md
			active := len(chips.Modified) > 0 && chips.Modified[0].RawExpr == md.expr
			l.renderChipButton(c, palette, sem, tokens, "mod-"+md.expr, md.label, active, func() {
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

		// Size preset chip (>10MiB)
		sizeActive := len(chips.Sizes) > 0
		l.renderChipButton(c, palette, sem, tokens, "size-10m", ">10MiB", sizeActive, func() {
			next := cloneFilters(chips)
			if sizeActive {
				next.Sizes = nil
			} else {
				minB := int64(10 << 20)
				next.Sizes = []model.SizeFilter{{MinBytes: &minB, MinExclusive: true, RawExpr: ">10MiB"}}
			}
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: next})
		})

		// Source location cycle chip when multiple sources exist
		if len(vm.Sources) > 0 {
			locLabel := "全部位置"
			if len(chips.InPaths) > 0 {
				locLabel = "位置: " + shortBase(chips.InPaths[0])
			}
			l.renderChipButton(c, palette, sem, tokens, "loc-cycle", locLabel, len(chips.InPaths) > 0, func() {
				next := cloneFilters(chips)
				if len(chips.InPaths) == 0 {
					next.InPaths = []string{vm.Sources[0].NativeRoot}
				} else {
					idx := -1
					for i, s := range vm.Sources {
						if s.NativeRoot == chips.InPaths[0] {
							idx = i
							break
						}
					}
					if idx+1 < len(vm.Sources) {
						next.InPaths = []string{vm.Sources[idx+1].NativeRoot}
					} else {
						next.InPaths = nil
					}
				}
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: next})
			})
		}

		// Sort cycle chip
		sortOrderList := []model.SortOrder{
			model.SortRelevance,
			model.SortNameAsc,
			model.SortModifiedDesc,
			model.SortSizeDesc,
		}
		l.renderChipButton(c, palette, sem, tokens, "sort-cycle", "排序: "+SortOrderLabel(vm.Sort), vm.Sort != model.SortRelevance, func() {
			idx := slices.Index(sortOrderList, vm.Sort)
			nextSort := sortOrderList[(idx+1)%len(sortOrderList)]
			l.core.Dispatch(appcore.Action{Type: appcore.ActionSetSort, Sort: nextSort})
		})

		// Clear all filter chips if any active
		if !chips.IsEmpty() {
			l.renderChipButton(c, palette, sem, tokens, "clear-chips", "清除筛选", false, func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: model.QueryFilters{}})
			})
		}
	})
}

func (l *LauncherUI) renderChipButton(c *ui.Context, palette *ui.Theme, sem SemanticColors, tokens theme.Tokens, key, label string, active bool, onClick func()) {
	bg := palette.Surface
	fg := palette.TextMuted
	border := palette.Border
	if active {
		bg = sem.AccentSoft
		fg = palette.Accent
		border = palette.Accent
	}
	ui.ButtonBase().
		Key(key).
		Label(label).
		AccessSelected(active).
		Checked(active).
		FocusRing(true).
		Style(
			style.Shrink(0),
			style.Padding(4, 8),
			style.Radius(float32(max(4, tokens.Radius-2))),
			style.Background(bg),
			style.BorderWidth(1),
			style.BorderColor(border),
			style.Cursor(style.CursorPointer),
		).
		OnClick(onClick).
		Children(func() {
			ui.Text(label).PassThrough(true).Style(
				style.TextColor(fg),
				style.FontSize(float32(max(11, tokens.FontSize-2))),
			)
		})
}

func (l *LauncherUI) renderQueryErrorBar(c *ui.Context, palette *ui.Theme, sem SemanticColors, qerr *model.AppError) {
	msg := qerr.Message
	if qerr.Offset != nil {
		msg = fmt.Sprintf("查询语法错误（第 %d 个字符）：%s", *qerr.Offset+1, qerr.Message)
	}
	ui.Row().Key("query-error-bar").Role(ui.RoleAlert).
		Style(
			style.Width(style.Percent(100)),
			style.Padding(6, 10),
			style.Radius(6),
			style.Background(sem.ErrorBg),
			style.BorderWidth(1),
			style.BorderColor(sem.ErrorBorder),
			style.Align(style.Center),
			style.Gap(8),
		).Children(func() {
		ui.Text(msg).Style(style.TextColor(sem.ErrorText), style.Wrap(true), style.Grow(1))
	})
}

func (l *LauncherUI) renderIncompatibleFilterBar(c *ui.Context, kit controls.Kit, sem SemanticColors, incompat []string) {
	ui.Row().Key("incompat-filter-bar").Role(ui.RoleStatus).
		Style(
			style.Width(style.Percent(100)),
			style.Padding(6, 10),
			style.Radius(6),
			style.Background(sem.WarnBg),
			style.BorderWidth(1),
			style.BorderColor(sem.WarnBorder),
			style.Align(style.Center),
			style.Gap(8),
		).Children(func() {
		ui.Text("当前范围不适用以下筛选条件（未静默修改原查询）：" + strings.Join(incompat, "、")).
			Style(style.TextColor(sem.WarnText), style.Grow(1), style.Wrap(true))
		kit.Button(c, controls.ButtonOptions{Label: "清除不适用条件"}).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionClearIncompatibleFilter})
		})
	})
}

func (l *LauncherUI) renderStatusBanners(c *ui.Context, kit controls.Kit, palette *ui.Theme, sem SemanticColors, vm appcore.ViewModel) {
	// Primary banner from AppCore (offline, corrupt, permission denied, backend reconnect, partial/truncated)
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
				style.Padding(6, 10),
				style.Radius(6),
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

	// Compact live indexing progress strip when any source is Scanning/CatchingUp/Rebuilding
	var activeStatuses []string
	for _, st := range vm.IndexStatuses {
		if st.State == model.SourceStateScanning || st.State == model.SourceStateCatchingUp || st.State == model.SourceStateRebuilding {
			activeStatuses = append(activeStatuses, fmt.Sprintf("%s（已扫描 %d / 已索引 %d / 待提取 %d）",
				SourceStateLabel(st.State), st.Counts.Scanned, st.Counts.Indexed, st.Counts.PendingExtract))
		}
	}
	if len(activeStatuses) > 0 {
		ui.Row().Key("index-progress-strip").Role(ui.RoleStatus).Busy(true).
			Style(
				style.Width(style.Percent(100)),
				style.Padding(4, 10),
				style.Radius(6),
				style.Background(sem.SurfaceAlt),
				style.BorderWidth(1),
				style.BorderColor(palette.Border),
				style.Align(style.Center),
				style.Gap(8),
			).Children(func() {
			ui.Text("索引进行中：" + strings.Join(activeStatuses, " · ")).
				Style(style.TextColor(palette.TextMuted), style.Grow(1), style.Wrap(true))
		})
	}
}

func (l *LauncherUI) renderEmptyState(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	ui.ScrollView().Key("empty-state-scroll").
		Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0)).
		Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Padding(12), style.Gap(12)).Children(func() {
				// Content scope empty state: coverage + setup CTA + recent content queries (Spec §3.1, TXT-001)
				if vm.Scope == model.ScopeContent {
					l.renderContentEmptyState(c, kit, tokens, sem, vm)
					return
				}

				// Pinned Apps section
				if len(vm.PinnedApps) > 0 {
					ui.Text("已固定应用").Style(
						style.TextColor(palette.TextMuted),
						style.FontWeight(style.Weight(600)),
						style.FontSize(float32(max(11, tokens.FontSize-1))),
					)
					ui.Row().Key("pinned-apps-row").Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8)).Children(func() {
						for _, app := range vm.PinnedApps {
							app := app
							l.renderAppTile(c, palette, sem, tokens, app)
						}
					})
				}

				// Flat Category Filter Pills (Spec APP-004)
				ui.Row().Key("category-pills-row").Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Wrap(true), style.Gap(6)).Children(func() {
					ui.Text("应用分类").Style(
						style.TextColor(palette.TextMuted),
						style.FontWeight(style.Weight(600)),
						style.FontSize(float32(max(11, tokens.FontSize-1))),
					)
					l.renderChipButton(c, palette, sem, tokens, "cat-all", "全部", vm.ActiveCategoryID == "", func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionSetActiveCategory, CategoryID: ""})
					})
					for _, cat := range vm.Categories {
						cat := cat
						l.renderChipButton(c, palette, sem, tokens, "cat-"+cat.ID, cat.Name, vm.ActiveCategoryID == cat.ID, func() {
							l.core.Dispatch(appcore.Action{Type: appcore.ActionSetActiveCategory, CategoryID: cat.ID})
						})
					}
					l.renderChipButton(c, palette, sem, tokens, "cat-manage", "管理分类", false, func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalManageCategories})
					})
				})

				// App Catalog list (capped visually to keep empty state snappy)
				if len(vm.CatalogApps) == 0 {
					ui.Text("暂无可见应用。点击右上角“+ 应用”可手动添加程序或脚本。").
						Style(style.TextColor(palette.TextMuted))
				} else {
					limit := min(len(vm.CatalogApps), 24)
					ui.Row().Key("catalog-grid").Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(8)).Children(func() {
						for i := 0; i < limit; i++ {
							app := vm.CatalogApps[i]
							l.renderAppTile(c, palette, sem, tokens, app)
						}
					})
					if len(vm.CatalogApps) > limit {
						ui.Text(fmt.Sprintf("还有 %d 个应用，输入名称、别名或拼音即可立即筛选。", len(vm.CatalogApps)-limit)).
							Style(style.TextColor(palette.TextMuted), style.FontSize(float32(max(11, tokens.FontSize-2))))
					}
				}

				// Compact History & Recent Items (Spec §3.1, HIS-001)
				if len(vm.RecentQueries) > 0 || len(vm.RecentItems) > 0 {
					ui.Box().Style(style.Width(style.Percent(100)), style.Height(1), style.Background(palette.Border))
					if len(vm.RecentQueries) > 0 {
						ui.Text("最近搜索").Style(
							style.TextColor(palette.TextMuted),
							style.FontWeight(style.Weight(600)),
							style.FontSize(float32(max(11, tokens.FontSize-1))),
						)
						ui.Row().Key("recent-queries").Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
							maxQ := min(len(vm.RecentQueries), 6)
							for i := 0; i < maxQ; i++ {
								rq := vm.RecentQueries[i]
								lbl := fmt.Sprintf("[%s] %s", ScopeMetaFor(rq.Scope).Label, rq.RawQuery)
								l.renderChipButton(c, palette, sem, tokens, "hist-"+rq.ID, lbl, false, func() {
									l.core.Dispatch(appcore.Action{Type: appcore.ActionApplyHistoryQuery, HistoryEntryID: rq.ID})
								})
							}
						})
					}
					if len(vm.RecentItems) > 0 {
						ui.Text("最近使用").Style(
							style.TextColor(palette.TextMuted),
							style.FontWeight(style.Weight(600)),
							style.FontSize(float32(max(11, tokens.FontSize-1))),
						)
						maxR := min(len(vm.RecentItems), 5)
						for i := 0; i < maxR; i++ {
							ri := vm.RecentItems[i]
							ui.Row().Key("recent-item-"+ri.ResultID).
								Style(
									style.Width(style.Percent(100)),
									style.Padding(5, 8),
									style.Radius(6),
									style.Background(sem.SurfaceAlt),
									style.Align(style.Center),
									style.Gap(8),
								).Children(func() {
								ui.Text(ri.DisplayName).Style(style.TextColor(palette.Text), style.FontWeight(style.Weight(500)))
								if ri.DisplayPath != "" {
									ui.Text(ri.DisplayPath).Style(
										style.TextColor(palette.TextMuted),
										style.Grow(1),
										style.FontSize(float32(max(11, tokens.FontSize-2))),
									)
								}
								if !ri.Available {
									ui.Text("不可用").Style(style.TextColor(sem.WarnText), style.FontSize(float32(max(10, tokens.FontSize-3))))
								}
							})
						}
					}
				}
			})
		})
}

func (l *LauncherUI) renderContentEmptyState(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	ui.Column().Key("content-empty-card").
		Style(
			style.Width(style.Percent(100)),
			style.Padding(14),
			style.Radius(float32(tokens.Radius)),
			style.Background(sem.SurfaceAlt),
			style.BorderWidth(1),
			style.BorderColor(palette.Border),
			style.Gap(8),
		).Children(func() {
		ui.Text("文件内容搜索范围与覆盖状态").Style(
			style.TextColor(palette.Text),
			style.FontWeight(style.Weight(600)),
		)
		summary := vm.ContentCoverageSummary
		if summary == "" {
			if vm.ContentConfigured {
				summary = "已启用显式内容索引目录，输入关键词或短语开始正文搜索。"
			} else {
				summary = "尚未配置内容索引目录。为保持低内存，内容索引仅扫描用户显式选择的目录，不会自动索引全盘。"
			}
		}
		ui.Text(summary).Style(style.TextColor(palette.TextMuted), style.Wrap(true))

		ui.Row().Style(style.Gap(8)).Children(func() {
			ctaLabel := "配置内容目录"
			if vm.ContentConfigured {
				ctaLabel = "管理内容目录与格式"
			}
			kit.Button(c, controls.ButtonOptions{Label: ctaLabel, Primary: !vm.ContentConfigured}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalContentSetup})
			})
			kit.Button(c, controls.ButtonOptions{Label: "前往搜索位置设置"}).OnClick(func() {
				l.settingsTab.Set("sources")
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
			})
		})
	})

	// Recent content queries
	var contentQueries []model.QueryHistoryEntry
	for _, rq := range vm.RecentQueries {
		if rq.Scope == model.ScopeContent {
			contentQueries = append(contentQueries, rq)
		}
	}
	if len(contentQueries) > 0 {
		ui.Text("最近正文查询").Style(style.TextColor(palette.TextMuted), style.FontWeight(style.Weight(600)))
		ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
			for _, rq := range contentQueries {
				rq := rq
				l.renderChipButton(c, palette, sem, tokens, "chist-"+rq.ID, rq.RawQuery, false, func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionApplyHistoryQuery, HistoryEntryID: rq.ID})
				})
			}
		})
	}
}

func (l *LauncherUI) renderAppTile(c *ui.Context, palette *ui.Theme, sem SemanticColors, tokens theme.Tokens, app appcore.AppItemView) {
	item := app.SearchItem

	btn := ui.ButtonBase().
		Key("tile-" + app.Entry.AppID).
		Label(app.Entry.DisplayName).
		Tooltip(app.Entry.DisplayName).
		FocusRing(true).
		Style(
			style.Width(172),
			style.Height(58),
			style.Padding(8, 10),
			style.Radius(float32(tokens.Radius)),
			style.Background(sem.SurfaceAlt),
			style.BorderWidth(1),
			style.BorderColor(palette.Border),
			style.Cursor(style.CursorPointer),
			style.Align(style.Center),
			style.Gap(8),
		).
		OnClick(func() {
			l.core.Dispatch(appcore.Action{
				Type:       appcore.ActionInvokeItem,
				ResultID:   item.ResultID,
				ItemAction: model.ActionLaunch,
			})
		})
	btn.Children(func() {
		ui.Box().PassThrough(true).Style(style.Width(24), style.Height(24), style.Shrink(0), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Dynamic(func() {
				_ = l.iconRev.Get()
				if img := l.resolveItemIcon(item, palette.Dark); img != nil {
					ui.Image(img).PassThrough(true).Style(style.Width(22), style.Height(22))
				} else {
					ui.Icon(glyphApp).PassThrough(true).Style(style.Width(20), style.Height(20), style.TextColor(palette.Accent))
				}
			})
		})
		ui.Column().PassThrough(true).Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(app.Entry.DisplayName).PassThrough(true).Style(
				style.TextColor(palette.Text),
				style.FontWeight(style.Weight(500)),
				style.MaxLines(1),
				style.Ellipsis("…"),
			)
			sub := "应用"
			if app.Override.Pinned {
				sub = "已固定"
			} else if !app.Entry.Available {
				sub = "不可用"
			} else if app.Override.Category != "" {
				sub = app.Override.Category
			}
			ui.Text(sub).PassThrough(true).Style(
				style.TextColor(palette.TextMuted),
				style.FontSize(float32(max(10, tokens.FontSize-3))),
				style.MaxLines(1),
				style.Ellipsis("…"),
			)
		})
	})
}

func (l *LauncherUI) renderResultsList(c *ui.Context, kit controls.Kit, tokens theme.Tokens, sem SemanticColors, vm appcore.ViewModel) {
	palette := kit.Theme(c)
	rows, _ := l.buildResultRows(vm)
	keys := make([]any, len(rows))
	for i, r := range rows {
		keys[i] = r.key
	}

	// Render using deziro-ui VirtualList keyed by stable result_id (NEVER basename! Spec §3.3).
	patterns.VirtualList(l.listState, patterns.VirtualListOptions{
		Items: func() []any { return keys },
		Label: "搜索结果列表",
		Gap:   2,
		Row: func(row ui.ListRow) {
			idx := ui.Untrack(row.Index)
			if idx < 0 || idx >= len(rows) {
				return
			}
			entry := rows[idx]
			switch {
			case entry.isLoadMore:
				l.renderLoadMoreRow(c, kit, palette, sem, vm)
			case entry.item == nil:
				l.renderSectionHeaderRow(c, kit, palette, tokens, entry)
			default:
				l.renderSearchItemRow(c, kit, palette, sem, tokens, vm, *entry.item)
			}
		},
		Empty: func() {
			l.renderNoResultsEmpty(c, kit, palette, sem, vm)
		},
	})
}

func (l *LauncherUI) buildResultRows(vm appcore.ViewModel) ([]listRowEntry, map[listRowKey]listRowEntry) {
	var rows []listRowEntry
	rowMap := make(map[listRowKey]listRowEntry)
	add := func(e listRowEntry) {
		rows = append(rows, e)
		rowMap[e.key] = e
	}

	if len(vm.AppResults) > 0 {
		shownApps := vm.AppResults
		if vm.Scope == model.ScopeAll && !vm.AppsExpanded && len(shownApps) > 5 {
			shownApps = shownApps[:5]
		}
		totalApps := max(vm.AppResultsTotal, len(vm.AppResults))
		meta := fmt.Sprintf("%d 项", totalApps)
		add(listRowEntry{
			key:        listRowKey{kind: "hdr", id: "apps"},
			headerText: "应用",
			headerMeta: meta,
			expandApps: totalApps > len(shownApps) || vm.AppsExpanded,
		})
		for i := range shownApps {
			it := shownApps[i]
			add(listRowEntry{
				key:  listRowKey{kind: "item", id: it.ResultID},
				item: &it,
			})
		}
	}

	if len(vm.FileResults) > 0 {
		add(listRowEntry{
			key:        listRowKey{kind: "hdr", id: "files"},
			headerText: "文件与文件夹",
			headerMeta: FormatCount(vm.ResultCount),
		})
		for i := range vm.FileResults {
			it := vm.FileResults[i]
			add(listRowEntry{
				key:  listRowKey{kind: "item", id: it.ResultID},
				item: &it,
			})
		}
	}

	if len(vm.ContentResults) > 0 {
		meta := FormatCount(vm.ResultCount)
		if vm.Coverage.Partial {
			meta = "部分结果 · " + meta
		}
		add(listRowEntry{
			key:        listRowKey{kind: "hdr", id: "content"},
			headerText: "文件内容命中",
			headerMeta: meta,
		})
		for i := range vm.ContentResults {
			it := vm.ContentResults[i]
			add(listRowEntry{
				key:  listRowKey{kind: "item", id: it.ResultID},
				item: &it,
			})
		}
	}

	if vm.HasMore {
		add(listRowEntry{
			key:        listRowKey{kind: "footer", id: "load-more"},
			isLoadMore: true,
		})
	}
	return rows, rowMap
}

func (l *LauncherUI) renderSectionHeaderRow(c *ui.Context, kit controls.Kit, palette *ui.Theme, tokens theme.Tokens, entry listRowEntry) {
	vm := l.vm.Peek()
	ui.Row().Key("hdr-"+entry.key.id).
		Style(
			style.Width(style.Percent(100)),
			style.Padding(6, 12),
			style.Align(style.Center),
			style.Gap(8),
		).Children(func() {
		ui.Text(entry.headerText).Style(
			style.TextColor(palette.TextMuted),
			style.FontWeight(style.Weight(600)),
			style.FontSize(float32(max(11, tokens.FontSize-2))),
		)
		if entry.headerMeta != "" {
			ui.Text(entry.headerMeta).Style(
				style.TextColor(palette.TextMuted),
				style.FontSize(float32(max(10, tokens.FontSize-3))),
			)
		}
		ui.Box().Style(style.Grow(1))
		if entry.expandApps {
			lbl := fmt.Sprintf("展开全部应用 (%d)", vm.AppResultsTotal)
			if vm.AppsExpanded {
				lbl = "收起应用列表"
			}
			kit.Button(c, controls.ButtonOptions{Label: lbl}).
				Expanded(vm.AppsExpanded).
				OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionToggleExpandApps})
				})
		}
	})
}

func (l *LauncherUI) renderSearchItemRow(c *ui.Context, kit controls.Kit, palette *ui.Theme, sem SemanticColors, tokens theme.Tokens, vm appcore.ViewModel, item model.SearchItem) {
	selected := vm.SelectedResultID == item.ResultID
	bg := style.Transparent
	border := style.Transparent
	if selected {
		bg = sem.AccentSoft
		border = palette.Accent
	}

	row := ui.Row().
		Key("res-" + item.ResultID).
		Role(ui.RoleListItem).
		Label(item.DisplayName + " " + item.DisplayPath).
		AccessSelected(selected).
		FocusRing(true).
		Style(
			style.Width(style.Percent(100)),
			style.Padding(8, 12),
			style.Background(bg),
			style.BorderWidth(1),
			style.BorderColor(border),
			style.Radius(float32(max(4, tokens.Radius-2))),
			style.Align(style.Center),
			style.Gap(10),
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

	row.Children(func() {
		// Leading Icon (reactive via ui.Dynamic so async icon loads appear immediately in both light & dark themes)
		ui.Box().PassThrough(true).Style(style.Width(26), style.Height(26), style.Shrink(0), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Dynamic(func() {
				_ = l.iconRev.Get()
				if img := l.resolveItemIcon(item, palette.Dark); img != nil {
					ui.Image(img).PassThrough(true).Style(style.Width(24), style.Height(24))
				} else {
					ui.Icon(GlyphForItem(item.Kind, item.Type)).PassThrough(true).Style(
						style.Width(20), style.Height(20),
						style.TextColor(palette.Accent),
					)
				}
			})
		})

		// Main Title + Path + Tags + Content Snippets
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
				ui.Text(item.DisplayName).Style(
					style.TextColor(palette.Text),
					style.FontWeight(style.Weight(600)),
				)
				if item.Pinned {
					l.renderTag(palette, sem, tokens, "固定", sem.AccentSoft, palette.Accent)
				}
				if item.Offline {
					l.renderTag(palette, sem, tokens, "离线", sem.WarnBg, sem.WarnText)
				}
				if item.Stale || item.MatchInfo.ContentStale {
					l.renderTag(palette, sem, tokens, "待更新", sem.WarnBg, sem.WarnText)
				}
				if item.MatchInfo.ContentTruncated {
					l.renderTag(palette, sem, tokens, "已截断", sem.WarnBg, sem.WarnText)
				}
				if item.Unavailable {
					l.renderTag(palette, sem, tokens, "不可用", sem.ErrorBg, sem.ErrorText)
				}
			})

			// Subtitle: parent path + metadata (size, mtime, type)
			metaParts := make([]string, 0, 4)
			if item.DisplayPath != "" {
				metaParts = append(metaParts, item.DisplayPath)
			}
			if item.Kind != model.ItemKindApp {
				metaParts = append(metaParts, TypeGroupLabel(item.Type))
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
					style.FontSize(float32(max(11, tokens.FontSize-2))),
				)
			}

			// Content Snippets (max 2, verified line/page badge ONLY — never fake line numbers! Spec TXT-004)
			if len(item.MatchInfo.Snippets) > 0 {
				maxSnip := min(len(item.MatchInfo.Snippets), 2)
				for i := 0; i < maxSnip; i++ {
					sn := item.MatchInfo.Snippets[i]
					ui.Row().Style(
						style.Width(style.Percent(100)),
						style.Padding(4, 8),
						style.Radius(4),
						style.Background(sem.SurfaceAlt),
						style.Gap(6),
						style.Align(style.Start),
					).Children(func() {
						if loc := FormatSnippetLocation(sn); loc != "" {
							l.renderTag(palette, sem, tokens, loc, sem.BadgeBg, palette.Accent)
						}
						ui.Text(sn.Text).Style(
							style.TextColor(palette.Text),
							style.FontSize(float32(max(11, tokens.FontSize-2))),
							style.Wrap(true),
							style.Grow(1),
						)
					})
				}
			}
		})

		// Inline Context Action Bar on selected row (Open/Launch, Reveal, Copy, Pin/Hide/Edit/Add)
		if selected {
			ui.Row().Style(style.Shrink(0), style.Gap(4), style.Align(style.Center)).Children(func() {
				for _, act := range pickQuickActions(item) {
					act := act
					kit.Button(c, controls.ButtonOptions{
						Label:   ActionLabel(act),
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

func (l *LauncherUI) renderTag(palette *ui.Theme, sem SemanticColors, tokens theme.Tokens, text string, bg, fg style.Color) {
	ui.Box().Style(
		style.Padding(1, 6),
		style.Radius(4),
		style.Background(bg),
		style.Shrink(0),
	).Children(func() {
		ui.Text(text).Style(
			style.TextColor(fg),
			style.FontSize(float32(max(10, tokens.FontSize-3))),
		)
	})
	_ = palette
	_ = sem
}

func (l *LauncherUI) renderLoadMoreRow(c *ui.Context, kit controls.Kit, palette *ui.Theme, sem SemanticColors, vm appcore.ViewModel) {
	ui.Row().Key("load-more-row").
		Style(style.Width(style.Percent(100)), style.Padding(10, 12), style.Justify(style.Center), style.Align(style.Center), style.Gap(8)).
		Children(func() {
			kit.Button(c, controls.ButtonOptions{
				Label: "加载更多结果",
				Busy:  vm.LoadingFiles || vm.LoadingContent,
			}).OnClick(func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionLoadMore})
			})
			if vm.Coverage.Partial {
				ui.Text("部分结果（达到预算上限，建议缩小范围）").Style(style.TextColor(sem.WarnText))
			}
			_ = palette
		})
}

func (l *LauncherUI) renderNoResultsEmpty(c *ui.Context, kit controls.Kit, palette *ui.Theme, sem SemanticColors, vm appcore.ViewModel) {
	ui.Column().Key("no-results").
		Style(style.Width(style.Percent(100)), style.Padding(28), style.Align(style.Center), style.Gap(8)).
		Children(func() {
			if vm.ResultError != nil {
				ui.Text("查询未能完成：" + vm.ResultError.Message).Role(ui.RoleAlert).Style(style.TextColor(sem.ErrorText), style.Wrap(true))
				if vm.ResultError.Code == model.ErrContentNotConfigured {
					kit.Button(c, controls.ButtonOptions{Label: "配置内容索引目录", Primary: true}).OnClick(func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalContentSetup})
					})
				}
				return
			}
			if vm.LoadingApps || vm.LoadingFiles || vm.LoadingContent {
				ui.Text("正在检索…").Role(ui.RoleStatus).Busy(true).Style(style.TextColor(palette.TextMuted))
				return
			}
			title := "未找到匹配结果"
			hint := "请检查拼写、放宽筛选条件，或切换到其他搜索范围。"
			if vm.Scope == model.ScopeAll {
				hint = "“综合”范围仅搜索应用与文件名；如需搜索文档正文，请按 Ctrl+4 切换到“内容”范围。"
			} else if vm.Scope == model.ScopeContent && !vm.ContentConfigured {
				title = "尚未配置内容索引目录"
				hint = "请先选择要索引正文内容的文件夹。"
			}
			ui.Text(title).Style(style.TextColor(palette.Text), style.FontWeight(style.Weight(600)))
			ui.Text(hint).Style(style.TextColor(palette.TextMuted), style.Wrap(true))
			if vm.Scope == model.ScopeContent && !vm.ContentConfigured {
				kit.Button(c, controls.ButtonOptions{Label: "立即配置内容目录", Primary: true}).OnClick(func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionOpenModal, Modal: appcore.ModalContentSetup})
				})
			}
		})
}

func (l *LauncherUI) renderFooterBar(c *ui.Context, kit controls.Kit, palette *ui.Theme, sem SemanticColors, vm appcore.ViewModel) {
	ui.Row().Key("launcher-footer").
		Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(10)).
		Children(func() {
			// Keyboard hint strip
			ui.Text("Enter 启动/打开 · Ctrl+Enter 定位 · Ctrl+Shift+C 复制 · Ctrl+1~4 切换范围 · Esc 收起").
				Style(style.TextColor(palette.TextMuted), style.FontSize(11))

			ui.Box().Style(style.Grow(1))

			// Transient Toast feedback (e.g., copy confirmation while panel stays open per ACT-002)
			if vm.Toast != nil && vm.Toast.Message != "" {
				bg, fg := sem.OkBg, sem.OkText
				if vm.Toast.Severity == "error" {
					bg, fg = sem.ErrorBg, sem.ErrorText
				} else if vm.Toast.Severity == "warning" {
					bg, fg = sem.WarnBg, sem.WarnText
				}
				ui.Row().Key("toast-pill").Role(ui.RoleStatus).
					Style(style.Padding(3, 8), style.Radius(6), style.Background(bg), style.Align(style.Center), style.Gap(6)).
					Children(func() {
						ui.Text(vm.Toast.Message).Style(style.TextColor(fg), style.FontSize(11))
					})
			}

			// Hotkey badge
			hkLabel := vm.HotkeyStatus.Bound
			if hkLabel == "" {
				hkLabel = vm.HotkeyStatus.Requested
			}
			if hkLabel != "" {
				ui.Text(fmt.Sprintf("%s (%s)", hkLabel, HotkeyStateLabel(vm.HotkeyStatus.State))).
					Style(style.TextColor(palette.TextMuted), style.FontSize(11))
			}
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
