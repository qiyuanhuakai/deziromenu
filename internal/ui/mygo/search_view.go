package mygoui

import (
	"fmt"
	"math"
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

// renderSearchView mounts the Search surface ONCE per surface switch so patterns.VirtualList
// NEVER tears down or resets scroll offset on ActionSelectResult, OnHover, or automatic LoadMore (v0.1.3).
func (l *LauncherUI) renderSearchView(c *ui.Context, uk uikit.Kit, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer) {
	palette := c.Theme()

	ui.Column().Key("search-surface").
		Style(
			style.Width(style.Percent(100)),
			style.Height(style.Percent(100)),
			style.MinHeight(0),
			style.Padding(float32(mat.Tokens.Padding), float32(mat.Tokens.Padding+6)),
			style.Gap(float32(mat.Tokens.Gap)),
		).Children(func() {
		// 1. Authentic deziro-ui uikit search bar (mounted ONCE — never loses focus or IME composition!)
		l.renderSearchInputRow(c, uk, sem, loc)
		l.renderSyntaxHints(c, sem, loc)

		// 2. Scope tabs ("综合 · 应用与文件名" | "应用" | "文件" | "内容") + live search & indexing progress indicator
		ui.Dynamic(func() {
			vm := l.vm.Get()
			if vm == nil {
				return
			}
			if vm.CommandMode {
				l.renderCommandTools(c, sem, loc, *vm)
				return
			}
			if !vm.CompactCollapsed() {
				l.renderScopeTabsAndStatus(c, palette, sem, loc, *vm)
				l.directoryChip(c, uk, loc, vm)
				l.selectionToolbar(c, uk, vm, loc)
			}
		})

		// 3. Context-aware, strictly conflict-free Filter Bar (hidden on ScopeApps!)
		ui.Dynamic(func() {
			vm := l.vm.Get()
			if vm == nil || vm.CommandMode || vm.CompactCollapsed() || !l.filtersExpanded.Get() || !showFilterBar(vm) {
				return
			}
			l.renderFilterBar(c, palette, sem, loc, *vm)
		})

		// 4. Incompatible filter notice + critical error-only banner (ZERO top banner spam!)
		ui.Dynamic(func() {
			vm := l.vm.Get()
			if vm == nil {
				return
			}
			if vm.CompactCollapsed() || vm.CommandMode {
				return
			}
			if len(vm.ScopeIncompatible) > 0 {
				l.renderIncompatibleBanner(c, uk, palette, sem, loc, vm.ScopeIncompatible)
			}
			if vm.Banner != nil && vm.Banner.Severity == "error" && vm.Banner.Message != "" {
				l.renderStatusBanner(c, uk, palette, sem, loc, *vm.Banner)
			}
		})

		// 5. Main content: Clean minimal Empty State OR STABLE VirtualList (NO "加载更多结果", NO "显示所有应用"!)
		ui.Row().Key("search-results-area").Hidden(func() bool { return l.vm.Get().CompactCollapsed() }).
			Style(
				style.Grow(1),
				style.Width(style.Percent(100)),
				style.MinHeight(0),
				style.Overflow(style.Clip),
			).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0), style.Height(style.Percent(100)), style.Overflow(style.Clip)).Children(func() {
				ui.Show(func() bool {
					vm := l.vm.Get()
					return vm != nil && vm.IsEmptyInput
				}, func() {
					ui.Dynamic(func() {
						vm := l.vm.Get()
						if vm == nil {
							return
						}
						l.renderSearchEmptyState(c, uk, mat, sem, loc, *vm)
					})
				})

				// Reuse the same keyboard navigation and actions for recents and matches.
				l.renderStableVirtualResultsList(c, uk, kit, mat, sem, loc)
			})
		})

		// 6. Subtle bottom keyboard hints + resolved material & clean hotkey keycap
		ui.Dynamic(func() {
			vm := l.vm.Get()
			if vm == nil {
				return
			}
			if !vm.CompactCollapsed() {
				l.renderSearchFooter(palette, sem, mat, loc, *vm)
			}
		})
	})
}

func themedSearchField(c *ui.Context, uk uikit.Kit, clearLabel string, value *ui.Signal[string], options controls.SearchFieldOptions) *ui.TextInputElement {
	var field *ui.TextInputElement
	ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(4)).Children(func() {
		frame := ui.Column().Style(style.Grow(1), style.MinWidth(0))
		appearance := uk.ClipboardSearchAppearance(c)
		appearance.Frame(frame)
		frame.Children(func() {
			field = controls.SearchField(value, options, appearance.Field)
			field.Element.Style(fieldType(c))
		})
		// Never remount the text editor as the value changes. ReplaceText
		// preserves undo, the normal edit ordering and the active scope.
		ui.Show(func() bool { return value.Get() != "" && !field.Composing() }, func() {
			uk.IconButton(c, "hide", clearLabel, false, false).Key("search-clear").OnClick(func() {
				if !field.Composing() {
					field.ReplaceText(0, math.MaxInt, "")
					field.Focus()
				}
			})
		})
	})
	return field
}

func (l *LauncherUI) renderSearchInputRow(c *ui.Context, uk uikit.Kit, sem SemanticColors, loc i18n.Localizer) {
	page := l.vm.Peek().CommandPage
	placeholder := loc.T("search.placeholder")
	if page {
		placeholder = loc.T("cmd.filter")
	}
	ui.Row().Key("search-field-wrap").Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Shrink(0), style.Gap(8)).Children(func() {
		l.searchInput = themedSearchField(c, uk, loc.T("search.clear"), l.queryText, controls.SearchFieldOptions{
			Label: placeholder, Placeholder: placeholder, Focus: l.focusSearch, OnKey: l.handleSearchTextKey,
			OnEdit: func(composing bool) {
				l.composing.Store(composing)
				vm := l.vm.Peek()
				if composing || l.syncingQuery || vm == nil || vm.CommandPage != page || vm.ActiveView != appcore.ViewLauncher || vm.Surface != model.SurfaceSearch {
					return
				}
				l.syntaxDismissed.Set(false)
				l.syntaxOpen.Set(false)
				next := l.queryText.Peek()
				if page {
					next = "> " + next
				}
				l.editQuery(appcore.ActionSetQuery, next)
			},
		})
		l.bindPreviewSpace(l.searchInput, l.queryText)
		ui.Dynamic(func() {
			vm := l.vm.Get()
			if vm == nil || vm.CommandMode {
				return
			}
			if vm.Scope != model.ScopeApps {
				toggle := func() {
					if l.syntaxOpen.Peek() && !vm.CompactCollapsed() {
						l.dismissSyntax()
						return
					}
					l.syntaxOpen.Set(true)
					l.syntaxDismissed.Set(false)
					if vm.CompactCollapsed() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionExpandSearch, Enabled: true})
					}
					l.searchInput.Focus()
				}
				title := loc.T("search.syntax")
				if vm.CompactCollapsed() || l.winWidth.Get() < 680 {
					renderIconBtn("syntax-toggle", svgGuide, title, 30, c.Theme(), sem, l.syntaxOpen.Get(), false, false, toggle)
				} else {
					textButton(c, title, false, l.syntaxOpen.Get(), false).Key("syntax-toggle").OnClick(toggle)
				}
			}
			choose := func() { l.chooseSearchDirectory(loc) }
			if vm.CompactCollapsed() {
				renderIconBtn("search-in-folder", svgReveal, loc.T("dir.choose"), 32, c.Theme(), sem, false, false, false, choose)
				renderIconBtn("search-expand", svgChevronDown, loc.T("cmd.expand"), 32, c.Theme(), sem, false, false, false, func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionExpandSearch, Enabled: true})
				})
				return
			}
			label := loc.T("dir.choose")
			if vm.Directory != "" {
				label = loc.T("dir.change")
			}
			secondary(c, label, false).Key("search-in-folder").OnClick(choose)
		})
	})
}

func (l *LauncherUI) renderCommandTools(c *ui.Context, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	p := c.Theme()
	ui.Row().Role(ui.RoleToolbar).Label(loc.T("cmd.title")).Key("command-actions").Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Wrap(true), style.Gap(7), style.Shrink(0)).Children(func() {
		secondary(c, loc.T("ext.new"), vm.CommandBusy).Key("cmd-ext.new").OnClick(func() { l.extensionOp(nil, appcore.ExtensionAction{Op: "new"}) })
		secondary(c, loc.T("guide.title"), vm.CommandBusy).Key("cmd-guide.title").OnClick(func() { l.extensionOp(nil, appcore.ExtensionAction{Op: "guide"}) })
		secondary(c, loc.T("ext.title"), vm.CommandBusy).Key("cmd-ext.title").OnClick(l.openPluginSettings)
		ui.Box().Style(style.Grow(1))
		if vm.CommandBusy {
			l.renderMiniTag(loc.T("cmd.busy"), sem.AccentSoft, p.Accent)
		}
		if vm.CommandAmbiguous {
			l.renderMiniTag(loc.T("cmd.alias"), sem.WarningSoft, sem.Warning)
		}
	})
}

func (l *LauncherUI) renderScopeTabsAndStatus(c *ui.Context, palette *ui.Theme, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	scopes := AllScopesFor(loc)
	isContentScope := vm.Scope == model.ScopeContent

	ui.Column().Key("scope-tabs-wrap").Style(style.Width(style.Percent(100)), style.Gap(4), style.Shrink(0)).Children(func() {
		ui.Row().Key("scope-tabs").
			Role(ui.RoleToolbar).
			Label(loc.T("surface.search")).
			FocusGroup(ui.Horizontal).
			Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6), style.Shrink(0), style.Wrap(true)).
			Children(func() {
				for _, sm := range scopes {
					sm := sm
					active := vm.Scope == sm.Scope
					lbl := sm.Label
					if sm.Scope == model.ScopeAll {
						// Spec §3.1: ScopeAll explicitly shows "应用与文件名" / "Apps & Filenames"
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
				if (!vm.IsEmptyInput || !vm.FilterChips.IsEmpty()) && vm.QueryError == nil {
					l.renderCompactChip("save-search", loc.T("lib.saveQuery"), false, palette, sem, func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "save_query"})
					})
				}
				if vm.Scope != model.ScopeApps {
					if !vm.FileSelectMode && slices.ContainsFunc(vm.FlatResults, func(it model.SearchItem) bool { return fileResult(it.Kind) }) {
						l.renderCompactChip("file-select-mode", loc.T("files.multi"), false, palette, sem, func() { l.core.Dispatch(appcore.Action{Type: appcore.ActionFileMode, Enabled: true}) })
					}
				}
				if showFilterBar(&vm) {
					expanded := l.filtersExpanded.Get()
					filtered := !vm.FilterChips.IsEmpty() || vm.Sort != "" && vm.Sort != model.SortRelevance
					label := loc.T("search.filters")
					if filtered {
						label += " •"
					}
					if expanded {
						label += " ▴"
					} else {
						label += " ▾"
					}
					l.renderCompactChip("filter-toggle", label, expanded || filtered, palette, sem, func() {
						l.filtersExpanded.Set(!expanded)
					})
				} else if vm.Scope == model.ScopeApps && !vm.IsEmptyInput {
					l.renderActiveSort(palette, sem, loc, &vm)
				}

				// Leaf telemetry pill: reads ONLY l.scanStatusSig & l.contentStatusSig (v0.1.6 REG-037/038:
				// live scan, committing, and content extraction counts update cleanly WITHOUT rebuilding root!)
				ui.Dynamic(func() {
					sc := l.scanStatusSig.Get()
					cs := l.contentStatusSig.Get()
					if isContentScope && (cs.Active || cs.ProgressText != "") {
						bg, fg := sem.BadgeBg, palette.TextMuted
						if cs.Active {
							bg, fg = sem.AccentSoft, palette.Accent
						}
						ui.Row().Key("content-indexing-status-pill").
							Role(ui.RoleStatus).
							Style(
								style.Padding(2, 8),
								style.Radius(999),
								style.Background(bg),
								style.Align(style.Center),
								style.Gap(5),
								style.Shrink(0),
							).Children(func() {
							if cs.Active {
								ui.Box().Style(style.Width(6), style.Height(6), style.Radius(999), style.Background(palette.Accent))
							}
							txt := cs.ProgressText
							if txt == "" {
								if cs.Active {
									txt = loc.Tf("scan.progress.content_extracting", cs.Extracted, cs.Pending)
								} else {
									txt = loc.Tf("scan.progress.content_ready", cs.Extracted)
								}
							}
							ui.Text(txt).Style(
								style.TextColor(fg),
								style.FontSize(11),
								style.FontWeight(style.Weight(500)),
							)
						})
						return
					}
					if sc.Active {
						scanText := sc.SummaryText
						if scanText == "" {
							srcLabel := sc.SourceLabel
							if srcLabel == "" {
								srcLabel = "…"
							}
							if sc.Stage == model.IndexStageCommitting {
								scanText = loc.Tf("scan.progress.committing", srcLabel, sc.ScannedCount)
							} else {
								modeTag := loc.T("scan.progress.mode.walk")
								if sc.Mode == model.SourceModeNTFSAccelerated {
									modeTag = loc.T("scan.progress.mode.ntfs")
								}
								scanText = loc.Tf("scan.progress.scanning", srcLabel, sc.ScannedCount, modeTag)
							}
						}
						ui.Row().Key("indexing-status-pill").
							Role(ui.RoleStatus).
							Style(
								style.Padding(2, 8),
								style.Radius(999),
								style.Background(sem.AccentSoft),
								style.Align(style.Center),
								style.Gap(5),
								style.Shrink(0),
							).Children(func() {
							ui.Box().Style(style.Width(6), style.Height(6), style.Radius(999), style.Background(palette.Accent))
							ui.Text(scanText).Style(
								style.TextColor(palette.Accent),
								style.FontSize(11),
								style.FontWeight(style.Weight(500)),
							)
						})
					} else if cs.Active {
						txt := cs.ProgressText
						if txt == "" {
							txt = loc.Tf("scan.progress.content_extracting", cs.Extracted, cs.Pending)
						}
						ui.Row().Key("content-indexing-status-pill").
							Role(ui.RoleStatus).
							Style(
								style.Padding(2, 8),
								style.Radius(999),
								style.Background(sem.AccentSoft),
								style.Align(style.Center),
								style.Gap(5),
								style.Shrink(0),
							).Children(func() {
							ui.Box().Style(style.Width(6), style.Height(6), style.Radius(999), style.Background(palette.Accent))
							ui.Text(txt).Style(
								style.TextColor(palette.Accent),
								style.FontSize(11),
								style.FontWeight(style.Weight(500)),
							)
						})
					}
				})

				// Leaf Live Search Progress / Elapsed Time Status (reads ONLY l.searchStatusSig!)
				ui.Dynamic(func() {
					ss := l.searchStatusSig.Get()
					if ss.Searching {
						ui.Row().Key("search-status-searching").
							Role(ui.RoleStatus).
							Busy(true).
							Style(style.Align(style.Center), style.Gap(5), style.Shrink(0)).
							Children(func() {
								ui.Box().Style(style.Width(6), style.Height(6), style.Radius(999), style.Background(palette.Accent))
								ui.Text(loc.T("search.status.searching")).Style(
									style.TextColor(palette.Accent),
									style.FontSize(11),
									style.FontWeight(style.Weight(500)),
								)
							})
					} else if !ss.IsEmptyInput {
						ui.Text(loc.Tf("search.status.done", ss.TotalShown, ss.ElapsedMs)).
							Key("search-status-done").
							Role(ui.RoleStatus).
							Style(
								style.TextColor(palette.TextMuted),
								style.FontSize(11),
								style.Shrink(0),
							)
					}
				})
			})

		// Subtle 2px leaf accent activity strip while searching, scanning, or extracting content
		ui.Dynamic(func() {
			sc := l.scanStatusSig.Get()
			cs := l.contentStatusSig.Get()
			ss := l.searchStatusSig.Get()
			if ss.Searching || sc.Active || cs.Active {
				ui.Box().Key("search-progress-bar").
					Style(
						style.Width(style.Percent(100)),
						style.Height(2),
						style.Radius(999),
						style.Background(sem.AccentSoft),
						style.Overflow(style.Clip),
					).Children(func() {
					barWidth := style.Percent(45)
					if ss.Searching {
						barWidth = style.Percent(68)
					} else if sc.Stage == model.IndexStageCommitting {
						barWidth = style.Percent(88)
					}
					ui.Box().Style(
						style.Width(barWidth),
						style.Height(2),
						style.Radius(999),
						style.Background(palette.Accent),
					)
				})
			}
		})
	})
	_ = c
}

// renderFilterBar renders context-aware, strictly conflict-free filter chips (Fix #3):
// - ScopeApps: never called (ZERO file chips on Apps scope!)
// - ScopeContent: ONLY Document/Code, Time (single-select), Size, Sort (NO Folders Only, NO media types!)
// - ScopeAll / ScopeFiles: mutually exclusive Files Only vs Folders Only; Folders Only clears type/size chips & vice versa.
func (l *LauncherUI) renderFilterBar(c *ui.Context, palette *ui.Theme, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	chips := vm.FilterChips
	var typeChips []model.TypeGroup
	if vm.Scope == model.ScopeContent {
		typeChips = []model.TypeGroup{
			model.TypeGroupDocument,
			model.TypeGroupCode,
		}
	} else {
		typeChips = []model.TypeGroup{
			model.TypeGroupDocument,
			model.TypeGroupCode,
			model.TypeGroupImage,
			model.TypeGroupArchive,
			model.TypeGroupAudio,
			model.TypeGroupVideo,
		}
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
			if !vm.FilterVisible("type-" + string(tg)) {
				continue
			}
			active := slices.Contains(chips.Types, tg)
			l.renderCompactChip("type-"+string(tg), TypeGroupLabelLoc(loc, tg), active, palette, sem, func() {
				next := cloneFilters(chips)
				if active {
					next.Types = removeSliceItem(next.Types, tg)
				} else {
					next.Types = append(next.Types, tg)
					// Selecting any file type conflicts with kind:folder -> clear kind:folder cleanly!
					next.Kinds = removeSliceItem(next.Kinds, model.EntryKindFolder)
				}
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: next})
			})
		}

		if vm.Scope != model.ScopeContent {
			isFileOnly := slices.Contains(chips.Kinds, model.EntryKindFile)
			isDirOnly := slices.Contains(chips.Kinds, model.EntryKindFolder)
			if vm.FilterVisible("kind-file") {
				l.renderCompactChip("kind-file", loc.T("filter.kind.file"), isFileOnly, palette, sem, func() {
					next := cloneFilters(chips)
					if isFileOnly {
						next.Kinds = removeSliceItem(next.Kinds, model.EntryKindFile)
					} else {
						next.Kinds = []model.EntryKindFilter{model.EntryKindFile}
					}
					l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: next})
				})
			}
			if vm.FilterVisible("kind-dir") {
				l.renderCompactChip("kind-dir", loc.T("filter.kind.folder"), isDirOnly, palette, sem, func() {
					next := cloneFilters(chips)
					if isDirOnly {
						next.Kinds = removeSliceItem(next.Kinds, model.EntryKindFolder)
					} else {
						// Selecting kind:folder clears incompatible file types, extensions, and file sizes!
						next.Kinds = []model.EntryKindFilter{model.EntryKindFolder}
						next.Types = nil
						next.Extensions = nil
						next.Sizes = nil
					}
					l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: next})
				})
			}

		}
		for _, preset := range []struct {
			raw, label string
		}{
			{"today", loc.T("filter.modified.today")},
			{"7d", loc.T("filter.modified.7d")},
			{"30d", loc.T("filter.modified.30d")},
		} {
			if !vm.FilterVisible("mod-" + preset.raw) {
				continue
			}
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

		sizeActive := len(chips.Sizes) == 1 && chips.Sizes[0].MinBytes != nil && *chips.Sizes[0].MinBytes == 10*1024*1024 && chips.Sizes[0].MinExclusive && chips.Sizes[0].MaxBytes == nil
		if vm.FilterVisible("size-10m") {
			l.renderCompactChip("size-10m", ">10MiB", sizeActive, palette, sem, func() {
				next := cloneFilters(chips)
				if sizeActive {
					next.Sizes = nil
				} else {
					minB := int64(10 * 1024 * 1024)
					next.Sizes = []model.SizeFilter{{MinBytes: &minB, MinExclusive: true, RawExpr: ">10mib"}}
					next.Kinds = removeSliceItem(next.Kinds, model.EntryKindFolder)
				}
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetFilterChips, FilterChips: next})
			})

		}
		l.renderExtensionFilters(palette, sem, loc, &vm)
		l.renderResidualFilters(palette, sem, loc, &vm, typeChips, sizeActive)
		l.renderActiveSort(palette, sem, loc, &vm)
		if !chips.IsEmpty() || vm.Sort != "" && vm.Sort != model.SortRelevance {
			l.renderCompactChip("clear-filters", loc.T("search.filter.clear"), false, palette, sem, func() {
				l.core.Dispatch(appcore.Action{Type: appcore.ActionClearFilterChips})
			})
		}
		renderIconBtn("filter-manage", svgMore, loc.T("filter.manage"), 24, palette, sem, false, false, false, l.openFilterSettings)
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
		secondary(c, loc.T("search.filter.clear"), false).OnClick(func() {
			l.core.Dispatch(appcore.Action{Type: appcore.ActionClearIncompatibleFilter})
		})
		_ = palette
	})
}

func (l *LauncherUI) renderStatusBanner(c *ui.Context, uk uikit.Kit, palette *ui.Theme, sem SemanticColors, loc i18n.Localizer, banner appcore.BannerMessage) {
	ui.Row().Key("status-banner").
		Role(ui.RoleAlert).
		Style(
			style.Width(style.Percent(100)),
			style.Padding(6, 10),
			style.Radius(8),
			style.Background(sem.DangerSoft),
			style.Align(style.Center),
			style.Gap(8),
			style.Shrink(0),
		).Children(func() {
		ui.Text(banner.Message).Style(
			style.Grow(1),
			style.TextColor(sem.Danger),
			style.FontSize(12),
			style.MaxLines(2),
		)
		if banner.ActionLabel != "" {
			secondary(c, banner.ActionLabel, false).OnClick(func() {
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
		_ = palette
		_ = loc
	})
}

// renderSearchEmptyState renders a crisp, minimal empty search view (Fix #1: ZERO redundant Launchpad hero bar!).
func (l *LauncherUI) renderSearchEmptyState(c *ui.Context, uk uikit.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, vm appcore.ViewModel) {
	palette := c.Theme()

	if vm.Scope == model.ScopeContent {
		l.renderContentEmptyState(c, uk, sem, loc, vm)
		return
	}

	if len(vm.FlatResults) > 0 {
		ui.Row().Key("recent-files-header").Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(8), style.Shrink(0), style.Padding(3, 4, 9, 4)).Children(func() {
			key := "search.recent_files"
			if vm.ShowingModified {
				key = "search.recent_modified"
			}
			ui.Text(loc.T(key)).Style(style.TextColor(palette.Text), style.FontSize(float32(mat.Tokens.FontSize)), style.FontWeight(style.Weight(600)), style.Shrink(0))
			ui.Box().Style(style.Grow(1))
			shown := 0
			for _, h := range vm.RecentQueries {
				if shown >= 3 {
					break
				}
				if h.RawQuery == "" || h.Scope == model.ScopeContent || vm.Scope == model.ScopeFiles && h.Scope != model.ScopeFiles {
					continue
				}
				shown++
				l.renderCompactChip("history-"+h.ID, truncateLabelRunes(h.RawQuery, 12), false, palette, sem, func() {
					l.core.Dispatch(appcore.Action{Type: appcore.ActionApplyHistoryQuery, HistoryEntryID: h.ID})
				})
			}
		})
		return
	}
	if vm.Scope == model.ScopeFiles {
		vm.PinnedApps = nil
	}
	if len(vm.PinnedApps) == 0 && len(vm.RecentQueries) == 0 {
		// Ultra-clean minimal empty surface: no redundant "随时开始搜索" hero card!
		ui.Column().Key("search-empty-minimal").Style(style.Grow(1), style.Width(style.Percent(100)), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
			key := "search.recent_none"
			if vm.Incognito || !vm.Config.History.Enabled {
				key = "search.recent_private"
			} else if vm.Scope == model.ScopeApps {
				key = "search.recent_apps"
			}
			ui.Text(loc.T(key)).Style(style.FontSize(13), style.TextColor(palette.TextMuted))
		})
		return
	}

	ui.ScrollView().Key("search-empty-scroll").
		Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0)).
		Children(func() {
			ui.Column().Style(style.Width(style.Percent(100)), style.Gap(14), style.Padding(4, 2)).Children(func() {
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
								chip := ui.ButtonBase().Key("quick-pin-"+app.Entry.AppID).Label(app.Entry.DisplayName).FocusRing(true).
									Style(
										style.Padding(6, 10),
										style.MaxWidth(style.Percent(100)),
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
								mat.styleQuickPin(chip)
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
									ui.Text(app.Entry.DisplayName).Style(style.MinWidth(0), style.MaxLines(1), style.Ellipsis("…"), style.TextColor(palette.Text), style.FontSize(12)).PassThrough(true)
								})
							}
						})
					})
				}

				if len(vm.RecentQueries) > 0 {
					ui.Column().Style(style.Width(style.Percent(100)), style.Gap(6)).Children(func() {
						ui.Text(loc.T("search.empty.recent")).Style(
							style.TextColor(palette.TextMuted),
							style.FontSize(12),
							style.FontWeight(style.Weight(600)),
						)
						ui.Row().Style(style.Width(style.Percent(100)), style.Wrap(true), style.Gap(6)).Children(func() {
							for idx, h := range vm.RecentQueries[:min(8, len(vm.RecentQueries))] {
								if h.RawQuery == "" || vm.Scope != model.ScopeAll && vm.Scope != h.Scope {
									continue
								}
								l.renderCompactChip(fmt.Sprintf("recent-%d", idx), h.RawQuery, false, palette, sem, func() {
									l.core.Dispatch(appcore.Action{Type: appcore.ActionApplyHistoryQuery, HistoryEntryID: h.ID})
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
			primary(c, loc.T("search.content.unconfigured.cta"), false).OnClick(func() {
				l.SetSettingsTab("sources")
				l.core.Dispatch(appcore.Action{Type: appcore.ActionSetView, View: appcore.ViewSettings})
			})
		} else {
			// Live leaf content extraction progress inside the Content tab (v0.1.6 #221)
			ui.Dynamic(func() {
				cs := l.contentStatusSig.Get()
				txt := cs.ProgressText
				if txt == "" {
					if cs.Active {
						txt = loc.Tf("scan.progress.content_extracting", cs.Extracted, cs.Pending)
					} else if cs.Extracted > 0 {
						txt = loc.Tf("scan.progress.content_ready", cs.Extracted)
					} else {
						txt = vm.ContentCoverageSummary
					}
				}
				if txt != "" {
					fg := palette.TextMuted
					if cs.Active {
						fg = palette.Accent
					}
					ui.Text(txt).Key("content-empty-progress-text").Style(
						style.TextColor(fg),
						style.FontSize(12),
						style.FontWeight(style.Weight(500)),
					)
				}
			})
		}
		_ = sem
	})
}

// renderStableVirtualResultsList mounts patterns.VirtualList ONCE outside vm-rebuilding Dynamic blocks (Fix #5 & #6):
// - Clicking any lower item updates selection in-place WITHOUT tearing down the list or jumping scroll!
// - NO "显示所有应用" cap/button, NO "加载更多结果" button; automatic pagination triggers via VirtualListOptions.Page!
func (l *LauncherUI) renderStableVirtualResultsList(c *ui.Context, uk uikit.Kit, kit controls.Kit, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer) {
	palette := c.Theme()

	wrap := ui.Column().Key("results-card-list").
		Hidden(func() bool {
			vm := l.vm.Get()
			return vm == nil || vm.IsEmptyInput && len(vm.FlatResults) == 0
		}).
		Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0), style.Gap(6))

	wrap.Children(func() {
		patterns.VirtualList(l.listState, patterns.VirtualListOptions{
			Items: func() []any {
				vm := l.vm.Get()
				if vm == nil {
					return nil
				}
				keys := make([]any, len(vm.FlatResults))
				for i, it := range vm.FlatResults {
					keys[i] = it.ResultID
				}
				return keys
			},
			Label: loc.T("surface.search"),
			Gap:   float32(mat.Tokens.Gap - 2),
			Empty: func() {
				ui.Dynamic(func() {
					vm := l.vm.Get()
					if vm == nil || vm.IsEmptyInput || vm.SearchInProgress || vm.LoadingApps || vm.LoadingFiles || vm.LoadingContent {
						return
					}
					title, detail := loc.T("search.no_results.title"), loc.T("search.no_results.subtitle")
					switch {
					case vm.Directory != "" && vm.DirectoryState == appcore.LocationReady && vm.RawQuery == "" && vm.FilterChips.IsEmpty():
						title, detail = loc.T("dir.enter"), ""
					case vm.Directory != "" && vm.DirectoryState != appcore.LocationReady && vm.QueryError == nil:
						title, detail = loc.T("dir."+vm.DirectoryState), ""
					case vm.QueryError != nil:
						title, detail = loc.T("search.invalid"), vm.QueryError.Message
					case vm.Scope == model.ScopeContent && !vm.ParsedQuery.HasText():
						title, detail = loc.T("filter.contentTerm"), ""
					case vm.ResultError != nil && vm.ResultError.Code == model.ErrContentNotConfigured:
						l.renderContentEmptyState(c, uk, sem, loc, *vm)
						return
					case vm.ResultError != nil:
						title, detail = loc.T("search.unavailable"), vm.ResultError.Message
					case vm.Coverage.Building:
						title, detail = loc.T("search.building"), vm.IndexingSummaryText
					case vm.Coverage.BudgetExhausted:
						title, detail = loc.T("search.timeout"), loc.T("search.no_results.subtitle")
					case vm.Coverage.Partial && vm.Coverage.Hint != "":
						title, detail = loc.T("search.limited"), vm.Coverage.Hint
					}
					ui.Column().Key("no-results").
						Style(
							style.Grow(1),
							style.Width(style.Percent(100)),
							style.Justify(style.Center),
							style.Align(style.Center),
							style.Gap(8),
							style.Padding(40, 0),
						).Children(func() {
						ui.Icon(svgSearch).Style(style.Width(32), style.Height(32), style.TextColor(palette.TextMuted.Alpha(0.5)))
						ui.Text(title).Style(
							style.TextColor(palette.Text),
							style.FontSize(14),
							style.FontWeight(style.Weight(600)),
						)
						ui.Text(detail).Style(style.Wrap(true), style.MaxLines(3),
							style.TextColor(palette.TextMuted),
							style.FontSize(12),
						)
					})
				})
			},
			Page: func() patterns.VirtualListPage {
				vm := l.vm.Get()
				if vm == nil || vm.IsEmptyInput || !vm.HasMore {
					return patterns.VirtualListPage{Phase: patterns.PageIdle}
				}
				phase := patterns.PageReady
				if vm.LoadingFiles || vm.LoadingContent {
					phase = patterns.PageLoading
				}
				return patterns.VirtualListPage{
					Key: patterns.PageKey{
						Revision: vm.QuerySequence,
						Position: uint64(len(vm.FlatResults)),
					},
					Phase: phase,
					OnRequest: func() {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionLoadMore})
					},
				}
			},
			Row: func(row ui.ListRow) {
				idx := ui.Untrack(row.Index)
				vm := l.vm.Peek()
				if vm == nil || idx < 0 || idx >= len(vm.FlatResults) {
					return
				}
				item := vm.FlatResults[idx]
				l.renderResultRowCard(c, uk, kit, palette, mat, sem, loc, item)
			},
		}).Key("results-vlist").
			Style(style.Grow(1), style.Width(style.Percent(100)), style.MinHeight(0))
	})
}

func (l *LauncherUI) isAppPinned(appID string) bool {
	if appID == "" {
		return false
	}
	vm := l.vm.Peek()
	if vm == nil {
		return false
	}
	for _, p := range vm.PinnedApps {
		if p.Entry.AppID == appID {
			return true
		}
	}
	return false
}

// Both the search list and Favorites use this row for selection, spacing,
// hover, elevation and the accessible list-item role.
func resultRow(key, title string, palette *ui.Theme, mat MaterialSpec, sem SemanticColors, isSelected func() bool) ui.Element {
	return ui.Column().Key(key).
		Role(ui.RoleListItem).
		Label(title).
		AccessSelected(isSelected).
		Style(
			style.Width(style.Percent(100)),
			style.Padding(float32(mat.Tokens.Gap*2-8), float32(mat.Tokens.Padding)),
			style.Gap(float32(mat.Tokens.Gap-4)),
			style.Radius(mat.RowRadius),
			style.BorderWidth(1),
			style.Cursor(style.CursorPointer),
			style.Dynamic(func() style.Attr {
				if isSelected() {
					return style.Of(
						style.Background(sem.AccentSoft),
						style.BorderColor(palette.Accent),
						style.Hover(style.Background(sem.AccentSoft)),
					)
				}
				if mat.SurfaceElevated.Blur > 0 {
					return style.Of(
						style.Background(mat.RowBg),
						style.BorderColor(mat.RowBorder),
						style.Shadow(mat.SurfaceElevated),
						style.Hover(style.Background(mat.RowHoverBg)),
					)
				}
				return style.Of(
					style.Background(mat.RowBg),
					style.BorderColor(mat.RowBorder),
					style.Hover(style.Background(mat.RowHoverBg)),
				)
			}),
		)
}

func (l *LauncherUI) renderResultRowCard(c *ui.Context, uk uikit.Kit, kit controls.Kit, palette *ui.Theme, mat MaterialSpec, sem SemanticColors, loc i18n.Localizer, item model.SearchItem) {
	var pressMods ui.Modifiers
	rightClickOpen := l.contextMenuSignal("rc:" + item.ResultID)
	moreMenuOpen := l.contextMenuSignal("more:" + item.ResultID)
	isSelected := func() bool {
		vm := l.vm.Get()
		return vm != nil && ((!vm.FileSelectMode && vm.SelectedResultID == item.ResultID) || slices.Contains(vm.SelectedFiles, item.ResultID))
	}

	ui.Box().Key("row-wrap-"+item.ResultID).
		Style(style.Width(style.Percent(100)), style.Padding(1, 2)).
		Children(func() {
			rowEl := resultRow("row-"+item.ResultID, item.DisplayName, palette, mat, sem, isSelected).
				OnHover(func(in bool) {
					if in {
						if l.hoveredResultID.Peek() != item.ResultID {
							l.hoveredResultID.Set(item.ResultID)
						}
					} else if l.hoveredResultID.Peek() == item.ResultID {
						l.hoveredResultID.Set("")
					}
				}).
				OnClick(func() {
					vm := l.vm.Peek()
					mods := pressMods
					pressMods = 0
					if vm != nil && (vm.FileSelectMode || mods&(ui.Ctrl|ui.Shift) != 0) && fileResult(item.Kind) {
						l.core.Dispatch(appcore.Action{Type: appcore.ActionFileSelect, ResultID: item.ResultID, Range: mods&ui.Shift != 0, Additive: mods&ui.Ctrl != 0})
						return
					}
					l.searchBrowsing = true
					if vm != nil && vm.SelectedResultID == item.ResultID {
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

			l.bindFileGesture(rowEl, item, &pressMods)
			uk.AttachContextMenu(c, rowEl, rightClickOpen, func() []uikit.MenuAction {
				return l.buildItemContextActions(loc, item, l.isAppPinned(item.AppID))
			})

			rowEl.Children(func() {
				ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(10)).Children(func() {
					ui.Box().Style(style.Width(32), style.Height(32), style.Justify(style.Center), style.Align(style.Center), style.Shrink(0)).Children(func() {
						ui.Dynamic(func() {
							if current := l.vm.Get(); current.FileSelectMode && fileResult(item.Kind) {
								mark := "○"
								if isSelected() {
									mark = "✓"
								}
								ui.Text(mark).Style(style.TextColor(palette.Accent), style.FontWeight(style.Weight(700)), style.FontSize(19))
								return
							}
							_ = l.iconRev.Get()
							if bmp := l.resolveItemIcon(item, 36); bmp != nil {
								ui.Image(bmp).Style(style.Width(30), style.Height(30))
							} else {
								fallbackSVG := svgFile
								if item.Kind == model.ItemKindCommand {
									fallbackSVG = svgCommand
									switch item.IconRef {
									case "symbol:link":
										fallbackSVG = svgLinkURI
									case "symbol:search":
										fallbackSVG = svgSearch
									case "symbol:apps":
										fallbackSVG = svgLaunchpad
									case "symbol:text":
										fallbackSVG = svgDocText
									case "symbol:copy":
										fallbackSVG = svgCopy
									case "symbol:file":
										fallbackSVG = svgFile
									case "symbol:calculator":
										fallbackSVG = svgCalculator
									case "symbol:settings":
										fallbackSVG = svgSettings
									}
								}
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

					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
						ui.Row().Style(style.Width(style.Percent(100)), style.Align(style.Center), style.Gap(6)).Children(func() {
							switch {
							case item.Kind == model.ItemKindCommand && item.Provider == "library":
								l.renderMiniTag(loc.T("lib.title"), sem.WarningSoft, sem.Warning)
							case item.Kind == model.ItemKindCommand && item.Provider == "plugin":
								l.renderMiniTag(loc.T("ext.title"), sem.SuccessSoft, sem.Success)
							default:
								l.renderResultKind(item.Kind, loc, palette, sem)
							}
							ui.Text(item.DisplayName).Style(
								style.MinWidth(0), style.Shrink(1),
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
						if item.Kind == model.ItemKindApp && strings.HasPrefix(strings.ToLower(sub), "shell:appsfolder") {
							sub = loc.T("search.windows_app")
						}
						if sub != "" {
							ui.Text(sub).Style(
								style.TextColor(palette.TextMuted),
								style.FontSize(float32(max(10, mat.Tokens.FontSize-2))),
								style.MaxLines(1),
								style.Ellipsis("…"),
							)
						}
					})

					if item.Kind != model.ItemKindApp && item.Kind != model.ItemKindCommand {
						var meta []string
						if sz := FormatBytes(item.SizeBytes); item.Kind != model.ItemKindFolder && sz != "" {
							meta = append(meta, sz)
						}
						stamp := item.ModTime
						if item.LastUsedAt != nil {
							stamp = item.LastUsedAt
						}
						if mt := FormatModTime(stamp, time.Now()); mt != "" {
							meta = append(meta, mt)
						}
						if len(meta) > 0 {
							ui.Text(strings.Join(meta, " · ")).Style(
								style.TextColor(palette.TextMuted),
								style.FontSize(float32(max(10, mat.Tokens.FontSize-2))),
								style.Shrink(0),
							)
						}
					}

					// Keep the menu anchor and selected row actions mounted as the
					// pointer moves in. Rebuilding them on hover loses the first click.
					ui.Row().Style(style.Align(style.Center), style.Gap(2), style.Shrink(0)).Children(func() {
						ui.Show(func() bool {
							vm := l.vm.Get()
							return vm != nil && !vm.FileSelectMode && (isSelected() || l.hoveredResultID.Get() == item.ResultID)
						}, func() {
							pinned := l.isAppPinned(item.AppID)
							if item.Kind == model.ItemKindCommand || fileResult(item.Kind) {
								renderStar := func(saved bool, label string) {
									renderIconBtn("favorite-"+item.ResultID, svgStar, loc.T(label), 28, palette, sem, saved, false,
										item.Stale || item.Offline || item.Unavailable, func() {
											l.core.Dispatch(appcore.Action{Type: appcore.ActionLibrary, LibraryOp: "favorite", ResultID: item.ResultID})
										})
								}
								// A stable virtual row can outlive the editor that saved it.
								// Recheck the target only when the immutable catalog changes.
								last := l.vm.Peek().Library
								_, saved := l.vm.Peek().FavoriteForResult(item)
								ui.Show(func() bool {
									if vm := l.vm.Get(); vm != nil && last != vm.Library {
										last = vm.Library
										_, saved = vm.FavoriteForResult(item)
									}
									return saved
								}, func() { renderStar(true, "lib.edit") }, func() { renderStar(false, "lib.add") })
							}
							for _, act := range item.AvailableActions {
								act := act
								lbl := ActionLabelLoc(loc, act)
								if act == model.ActionPin && pinned {
									lbl = loc.T("action.unpin")
								}
								active := act == model.ActionPin && pinned
								danger := act == model.ActionHide || act == model.ActionDeleteManual
								renderIconBtn(
									"act-"+item.ResultID+"-"+string(act),
									actionIconSVG(act, pinned),
									lbl,
									28,
									palette,
									sem,
									active,
									danger,
									false,
									func() {
										l.dispatchItemAction(item, act, pinned)
									},
								)
							}
							if item.Kind == model.ItemKindApp && item.AppID != "" {
								renderIconBtn(
									"act-"+item.ResultID+"-alias",
									svgTags,
									loc.T("action.set_alias"),
									28,
									palette,
									sem,
									false,
									false,
									false,
									func() {
										l.openAliasModal(item.AppID, item.DisplayName)
									},
								)
							}
						})
						// Anchored "..." More menu (v0.1.5 REG-034: ui.MenuBase anchors directly to clicked "..." button!)
						renderAnchoredMoreMenu(
							"act-"+item.ResultID+"-more",
							loc.T("context.menu.more"),
							moreMenuOpen,
							palette,
							mat,
							func() []uikit.MenuAction {
								return l.buildItemContextActions(loc, item, l.isAppPinned(item.AppID))
							},
						)
					})
				})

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
								style.FontSize(float32(max(10, mat.Tokens.FontSize-2))),
								style.MaxLines(2),
								style.Ellipsis("…"),
							)
						})
					}
				}
			})
		})
	_ = kit
}

// actionIconSVG maps EVERY action to its own unique, unmistakable custom 24x24 SVG icon (Fix #4).
func actionIconSVG(act model.ActionKind, isPinned bool) *ui.SVG {
	switch act {
	case model.ActionLaunch:
		return svgLaunch
	case model.ActionOpen:
		return svgOpen
	case model.ActionReveal:
		return svgReveal
	case model.ActionCopyPath:
		return svgCopy
	case model.ActionCopyAppID:
		return svgCopyID
	case model.ActionCopyURI:
		return svgLinkURI
	case model.ActionCopyQuotedPath:
		return svgQuoteCopy
	case model.ActionPin:
		if isPinned {
			return svgUnpin
		}
		return svgPin
	case model.ActionUnpin:
		return svgUnpin
	case model.ActionHide:
		return svgHide
	case model.ActionRestore:
		return svgRestoreEye
	case model.ActionEdit:
		return svgEdit
	case model.ActionAddToLauncher:
		return svgGridPlus
	case model.ActionDeleteManual, model.ActionRemoveSource:
		return svgTrash
	case model.ActionRetrySource:
		return svgRefresh
	default:
		return svgMore
	}
}

// Keep the localized kind visible even when the OS supplies the same
// bitmap for a filename result and a full-text match.
func (l *LauncherUI) renderResultKind(kind model.SearchItemKind, loc i18n.Localizer, palette *ui.Theme, sem SemanticColors) {
	bg, fg := sem.BadgeBg, palette.Text
	switch kind {
	case model.ItemKindCommand, model.ItemKindApp:
		bg, fg = sem.AccentSoft, palette.Accent
	case model.ItemKindFolder:
		bg, fg = sem.WarningSoft, sem.Warning
	case model.ItemKindContentHit:
		bg, fg = sem.SuccessSoft, sem.Success
	case model.ItemKindFile:
	default:
		return
	}
	l.renderMiniTag(loc.T("result."+string(kind)), bg, fg)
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
			style.Height(24),
			style.Padding(2, 4, 0, 4),
			style.BorderWidth(1, 0, 0, 0),
			style.BorderColor(sem.Divider),
			style.Align(style.Center),
			style.Gap(12),
			style.Shrink(0),
		).Children(func() {
		hints := []string{loc.T("shortcut.hint.enter"), loc.T("prv.space")}
		if vm.CommandMode {
			hints = append(hints, loc.T("cmd.hint"))
		} else {
			hints = append(hints, loc.T("shortcut.hint.reveal"))
		}
		hints = append(hints, vm.ActionShortcuts[model.ShortcutActions].Combo+" "+loc.T("cmd.actions"), loc.T("shortcut.hint.esc"))
		ui.Text(strings.Join(hints, " · ")).Style(style.MaxLines(1), style.MinWidth(0), style.Ellipsis("…"), style.TextColor(palette.TextMuted), style.FontSize(float32(max(10, mat.Tokens.FontSize-2))))
		ui.Box().Style(style.Grow(1))
		// Leaf scan/content telemetry summary in footer (reads ONLY l.scanStatusSig / l.contentStatusSig!)
		ui.Dynamic(func() {
			sc := l.scanStatusSig.Get()
			cs := l.contentStatusSig.Get()
			txt := sc.SummaryText
			active := sc.Active
			if vm.Scope == model.ScopeContent && cs.ProgressText != "" {
				txt = cs.ProgressText
				active = cs.Active
			} else if !sc.Active && cs.Active && cs.ProgressText != "" {
				txt = cs.ProgressText
				active = true
			}
			if txt != "" {
				color := palette.TextMuted
				if active {
					color = palette.Accent
				}
				ui.Text(txt).Key("search-footer-scan-progress").Style(
					style.TextColor(color),
					style.FontSize(float32(max(10, mat.Tokens.FontSize-2))),
					style.MaxLines(1),
					style.Ellipsis("…"),
				)
			}
		})
		ui.Text(fmt.Sprintf("%s · %s",
			loc.T("settings.material."+string(mat.Material)),
			FormatHotkeyBindingLoc(loc, vm.SearchHotkey),
		)).Style(style.TextColor(palette.TextMuted), style.FontSize(float32(max(10, mat.Tokens.FontSize-2))), style.Shrink(0))
	})
}

func cloneFilters(in model.QueryFilters) model.QueryFilters {
	out := in
	out.Types = append([]model.TypeGroup(nil), in.Types...)
	out.Extensions = append([]string(nil), in.Extensions...)
	out.Kinds = append([]model.EntryKindFilter(nil), in.Kinds...)
	out.InPaths = append([]string(nil), in.InPaths...)
	out.Sizes = append([]model.SizeFilter(nil), in.Sizes...)
	out.Modified = append([]model.TimeRangeFilter(nil), in.Modified...)
	return out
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
