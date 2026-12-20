package appcore

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// executeSelectedLocked executes the requested action on the exact stable SelectedResultID (Spec QRY-005, AC-QRY-06).
// If SelectedResultID is missing or no longer resolves, it surfaces an explicit error and NEVER executes a neighboring item!
func (c *Core) executeSelectedLocked(action model.ActionKind) error {
	targetID := c.vm.SelectedResultID
	if targetID == "" {
		return model.NewError(model.ErrTargetMissing, "没有选中的目标项")
	}
	item, ok := c.findItemByResultIDLocked(targetID)
	if !ok {
		err := model.NewError(model.ErrTargetMissing, "先前选中的目标已不在当前结果中，请重新选择")
		c.setErrorToastLocked(err)
		return err
	}
	if action == "" || action == model.ActionOpen && item.Kind == model.ItemKindApp {
		action = defaultActionForItem(item)
	}
	return c.invokeItemActionLocked(item.ResultID, action)
}

// invokeItemActionLocked dispatches a stable target action with pre-execution re-validation (Spec ACT-001..002, HIS-001..002).
func (c *Core) invokeItemActionLocked(resultID string, act model.ActionKind) error {
	item, ok := c.findItemByResultIDLocked(resultID)
	if !ok {
		err := model.NewError(model.ErrTargetMissing, fmt.Sprintf("目标 %q 已失效或不存在", resultID))
		c.setErrorToastLocked(err)
		return err
	}
	if act == model.ActionCopyFiles {
		return c.transferLocked(Action{Type: ActionFileTransfer, ItemAction: act, ResultID: resultID})
	}
	if act == model.ActionSearchInside {
		return c.searchInsideLocked(item)
	}
	if item.Kind == model.ItemKindCommand {
		return c.invokeCommandLocked(item, act)
	}
	if act == "" {
		act = defaultActionForItem(item)
	}

	// Quick local catalog mutations handled directly inside single-writer reducer.
	switch act {
	case model.ActionPin:
		if item.AppID != "" {
			return c.handleActionLocked(Action{Type: ActionSetAppPin, AppID: item.AppID, Pinned: true})
		}
		return model.NewError(model.ErrActionUnsupported, "仅应用入口支持固定")
	case model.ActionUnpin:
		if item.AppID != "" {
			return c.handleActionLocked(Action{Type: ActionSetAppPin, AppID: item.AppID, Pinned: false})
		}
		return model.NewError(model.ErrActionUnsupported, "仅应用入口支持取消固定")
	case model.ActionHide:
		if item.AppID != "" {
			return c.handleActionLocked(Action{Type: ActionHideApp, AppID: item.AppID})
		}
		return model.NewError(model.ErrActionUnsupported, "仅应用入口支持隐藏")
	case model.ActionRestore:
		if item.AppID != "" {
			return c.handleActionLocked(Action{Type: ActionRestoreApp, AppID: item.AppID})
		}
		return model.NewError(model.ErrActionUnsupported, "仅应用入口支持恢复")
	case model.ActionEdit:
		if item.AppID != "" {
			return c.handleActionLocked(Action{Type: ActionOpenModal, Modal: ModalEditApp, AppID: item.AppID})
		}
		return model.NewError(model.ErrActionUnsupported, "仅手动应用支持编辑")
	case model.ActionDeleteManual:
		if item.AppID != "" {
			return c.handleActionLocked(Action{Type: ActionDeleteManualApp, AppID: item.AppID})
		}
		return model.NewError(model.ErrActionUnsupported, "仅手动应用支持删除")
	case model.ActionAddToLauncher:
		return c.addSearchItemToLauncherLocked(item)
	case model.ActionRetrySource:
		if item.TargetRef.FileRef != nil && len(item.TargetRef.FileRef.SourceMemberships) > 0 {
			return c.handleIndexControlLocked("resume", item.TargetRef.FileRef.SourceMemberships[0], "")
		}
		return nil
	case model.ActionRemoveSource:
		if item.TargetRef.FileRef != nil && len(item.TargetRef.FileRef.SourceMemberships) > 0 {
			return c.handleRemoveSourceLocked(item.TargetRef.FileRef.SourceMemberships[0])
		}
		return nil
	}

	// Capture history fencing epoch & query context BEFORE async desktop execution (Spec HIS-001, HIS-002).
	historyEpoch := c.history.Epoch()
	rawQuery := c.vm.RawQuery
	scope := c.vm.Scope
	filters := c.vm.EffectiveFilters
	itemCopy := item

	switch act {
	case model.ActionLaunch:
		appID := item.AppID
		if appID == "" {
			appID = item.TargetRef.AppID
		}
		ent, _, found := c.catalog.Get(appID)
		if !found {
			err := model.NewError(model.ErrTargetMissing, "应用入口不存在")
			c.setErrorToastLocked(err)
			return err
		}
		entCopy := ent
		entCopy.LaunchTarget = ent.LaunchTarget.Clone()
		ctx := c.loopCtx
		go func() {
			// Re-validate immediately before launch (Spec ACT-001).
			if ok, reason := c.desktop.ValidateAppTarget(ctx, entCopy); !ok {
				c.emitInternal(internalEvent{
					kind:             evActionCompleted,
					itemAction:       act,
					actedItem:        &itemCopy,
					appUnavailableID: entCopy.AppID,
					unavailableMsg:   reason,
					err:              model.NewError(model.ErrTargetMissing, reason),
				})
				return
			}
			launch := c.desktop.LaunchApp
			if interactive, ok := c.desktop.(desktop.InteractiveAppLauncher); ok {
				launch = interactive.LaunchAppInteractive
			}
			err := launch(ctx, entCopy)
			c.emitInternal(internalEvent{
				kind:              evActionCompleted,
				itemAction:        act,
				actedItem:         &itemCopy,
				actedRawQuery:     rawQuery,
				actedScope:        scope,
				actedFilters:      filters,
				actedHistoryEpoch: historyEpoch,
				hidePanel:         err == nil,
				err:               err,
			})
		}()
		return nil

	case model.ActionOpen:
		if item.Offline {
			err := model.NewError(model.ErrSourceOffline, "该条目所在磁盘或位置当前离线，无法打开")
			c.setErrorToastLocked(err)
			return err
		}
		nativePath, nativeBytes := extractNativePath(item)
		ctx := c.loopCtx
		go func() {
			if ok, reason := c.desktop.ValidateFilePath(ctx, nativePath, nativeBytes); !ok {
				c.emitInternal(internalEvent{
					kind:       evActionCompleted,
					itemAction: act,
					actedItem:  &itemCopy,
					err:        model.NewError(model.ErrTargetMissing, reason),
				})
				return
			}
			err := c.desktop.OpenPath(ctx, nativePath, nativeBytes)
			c.emitInternal(internalEvent{
				kind:              evActionCompleted,
				itemAction:        act,
				actedItem:         &itemCopy,
				actedRawQuery:     rawQuery,
				actedScope:        scope,
				actedFilters:      filters,
				actedHistoryEpoch: historyEpoch,
				hidePanel:         err == nil,
				err:               err,
			})
		}()
		return nil

	case model.ActionReveal:
		if item.Offline {
			err := model.NewError(model.ErrSourceOffline, "该条目当前离线，无法在文件管理器中定位")
			c.setErrorToastLocked(err)
			return err
		}
		nativePath, nativeBytes := extractNativePath(item)
		ctx := c.loopCtx
		go func() {
			if ok, reason := c.desktop.ValidateFilePath(ctx, nativePath, nativeBytes); !ok {
				c.emitInternal(internalEvent{
					kind:       evActionCompleted,
					itemAction: act,
					actedItem:  &itemCopy,
					err:        model.NewError(model.ErrTargetMissing, reason),
				})
				return
			}
			res, err := c.desktop.RevealPath(ctx, nativePath, nativeBytes)
			toastMsg := ""
			if err == nil && res.OpenedParentOnly && res.Note != "" {
				toastMsg = res.Note
			}
			c.emitInternal(internalEvent{
				kind:              evActionCompleted,
				itemAction:        act,
				actedItem:         &itemCopy,
				actedRawQuery:     rawQuery,
				actedScope:        scope,
				actedFilters:      filters,
				actedHistoryEpoch: historyEpoch,
				hidePanel:         err == nil,
				toastMsg:          toastMsg,
				toastSeverity:     "info",
				err:               err,
			})
		}()
		return nil

	case model.ActionCopyPath, model.ActionCopyAppID, model.ActionCopyURI, model.ActionCopyQuotedPath:
		nativePath, nativeBytes := extractNativePath(item)
		appPlatformID := item.AppID
		if item.Kind == model.ItemKindApp {
			if ent, _, found := c.catalog.Get(item.AppID); found && ent.PlatformID != "" {
				appPlatformID = ent.PlatformID
			}
		}
		// Automatically degrade CopyPath to CopyAppID ONLY for virtual AppsFolder entries without a disk path?
		// Better: if act==ActionCopyPath and item is virtual AppsFolder, return explicit error or copy app_id when requested.
		// Spec ACT-001/002: UI shows "Copy App ID" (ActionCopyAppID) for AppsFolder entries; raw CopyPath rejects virtual paths.
		ctx := c.loopCtx
		go func() {
			// For live file entries (non-offline, non-app), re-validate path before copying unless offline (ACT-001 allows copying known path for offline items!).
			if act != model.ActionCopyAppID && !itemCopy.Offline && itemCopy.Kind != model.ItemKindApp {
				if ok, reason := c.desktop.ValidateFilePath(ctx, nativePath, nativeBytes); !ok {
					c.emitInternal(internalEvent{
						kind:       evActionCompleted,
						itemAction: act,
						actedItem:  &itemCopy,
						err:        model.NewError(model.ErrTargetMissing, reason),
					})
					return
				}
			}
			payload, err := desktop.FormatCopyPayload(act, nativePath, nativeBytes, appPlatformID)
			if err != nil {
				c.emitInternal(internalEvent{
					kind:       evActionCompleted,
					itemAction: act,
					actedItem:  &itemCopy,
					err:        err,
				})
				return
			}
			if err := c.desktop.CopyText(ctx, payload); err != nil {
				c.emitInternal(internalEvent{
					kind:       evActionCompleted,
					itemAction: act,
					actedItem:  &itemCopy,
					err:        err,
				})
				return
			}
			toast := "已复制路径"
			switch act {
			case model.ActionCopyAppID:
				toast = "已复制应用标识"
			case model.ActionCopyURI:
				toast = "已复制文件 URI"
			case model.ActionCopyQuotedPath:
				toast = "已复制带引号路径"
			}
			// Spec ACT-002: Copy MUST keep panel open (hidePanel: false) and show toast!
			c.emitInternal(internalEvent{
				kind:              evActionCompleted,
				itemAction:        act,
				actedItem:         &itemCopy,
				actedRawQuery:     rawQuery,
				actedScope:        scope,
				actedFilters:      filters,
				actedHistoryEpoch: historyEpoch,
				hidePanel:         false,
				toastMsg:          toast,
				toastSeverity:     "success",
			})
		}()
		return nil

	default:
		err := model.NewError(model.ErrActionUnsupported, fmt.Sprintf("unsupported item action %q", act))
		c.setErrorToastLocked(err)
		return err
	}
}

func (c *Core) handleActionCompletedLocked(ev internalEvent) {
	if ev.err != nil {
		// Declining a Windows consent prompt neither launches nor invalidates
		// the app. Keep the user's query and selection, without a failure toast.
		if appErr, ok := ev.err.(*model.AppError); ok && ev.itemAction == model.ActionLaunch && appErr.Code == model.ErrCancelled {
			return
		}
		if ev.appUnavailableID != "" {
			// Mark unavailable without losing user overrides (Spec AC-APP-05).
			if ent, ok := c.catalog.manualApps[ev.appUnavailableID]; ok {
				ent.Available = false
				ent.UnavailableReason = ev.unavailableMsg
				c.catalog.manualApps[ev.appUnavailableID] = ent
				c.catalog.dirtyIndex = true
			} else if ent, ok := c.catalog.systemApps[ev.appUnavailableID]; ok {
				ent.Available = false
				ent.UnavailableReason = ev.unavailableMsg
				c.catalog.systemApps[ev.appUnavailableID] = ent
				c.catalog.dirtyIndex = true
			}
			c.refreshCatalogViewsAndQueryLocked()
		}
		// Spec APP-005: On launch/action failure, KEEP panel open, preserve query & selection, show error!
		c.setErrorToastLocked(ev.err)
		return
	}

	// Record history ONLY after successful executed action using captured history_epoch (Spec HIS-001, HIS-002, AC-HIS-01..03).
	if ev.actedItem != nil && c.config.History.Enabled && !c.history.IsIncognito() {
		now := c.opts.Now()
		item := *ev.actedItem
		// Record query if non-empty.
		if strings.TrimSpace(ev.actedRawQuery) != "" || !ev.actedFilters.IsEmpty() {
			_, _ = c.history.RecordQuery(ev.actedHistoryEpoch, model.QueryHistoryEntry{
				RawQuery:           ev.actedRawQuery,
				CanonicalFilterKey: query.CanonicalFilterKey(ev.actedFilters),
				Scope:              ev.actedScope,
				Filters:            ev.actedFilters,
			}, now)
		}
		// Record recent item (NEVER stores content snippets or full text, Spec HIS-001!).
		_, _ = c.history.RecordRecent(ev.actedHistoryEpoch, model.RecentItem{
			ResultID:    item.ResultID,
			Kind:        item.Kind,
			TargetRef:   item.TargetRef,
			DisplayName: item.DisplayName,
			DisplayPath: item.DisplayPath,
			Type:        item.Type,
			Available:   !item.Unavailable && !item.Offline,
		}, now)
		// Record bounded usage ranking stat.
		_, _ = c.history.RecordUsage(ev.actedHistoryEpoch, item.ResultID, now)
		c.refreshEmptyStateLocked()
	}

	if ev.toastMsg != "" {
		sev := ev.toastSeverity
		if sev == "" {
			sev = "info"
		}
		c.setToastLocked(sev, ev.toastMsg)
	}

	if ev.hidePanel {
		c.vm.PanelVisible = false
		c.vm.PanelHideSeq++
		c.cancelInFlightSearchLocked()
		c.desktop.ReleaseHiddenCaches()

		c.subMu.RLock()
		cb := c.onHidePanel
		c.subMu.RUnlock()
		if cb != nil {
			go cb()
		}
	}
}

func (c *Core) addSearchItemToLauncherLocked(item model.SearchItem) error {
	if item.Kind == model.ItemKindApp {
		return c.handleActionLocked(Action{Type: ActionSetAppPin, AppID: item.AppID, Pinned: true})
	}
	nativePath, nativeBytes := extractNativePath(item)
	if ok, reason := c.desktop.ValidateFilePath(c.loopCtx, nativePath, nativeBytes); !ok {
		err := model.NewError(model.ErrTargetMissing, reason)
		c.setErrorToastLocked(err)
		return err
	}

	ext := strings.ToLower(filepath.Ext(nativePath))
	var lt model.LaunchTarget
	if ext == ".lnk" || ext == ".desktop" {
		lt = model.LaunchTarget{
			Kind:     model.LaunchTargetShortcut,
			Shortcut: &model.ShortcutRef{Path: nativePath},
		}
	} else {
		lt = model.LaunchTarget{
			Kind:       model.LaunchTargetExecutable,
			Executable: &model.ExecutableRef{Path: nativePath},
		}
	}
	in := &ManualAppInput{
		DisplayName:  strings.TrimSuffix(filepath.Base(nativePath), filepath.Ext(nativePath)),
		LaunchTarget: lt,
		Pinned:       true,
	}
	return c.handleAddManualAppLocked(in)
}

func (c *Core) findItemByResultIDLocked(resultID string) (model.SearchItem, bool) {
	for _, it := range c.vm.FlatResults {
		if it.ResultID == resultID {
			return it, true
		}
	}
	for _, it := range c.vm.AppResults {
		if it.ResultID == resultID {
			return it, true
		}
	}
	for _, it := range c.vm.FileResults {
		if it.ResultID == resultID {
			return it, true
		}
	}
	for _, it := range c.vm.ContentResults {
		if it.ResultID == resultID {
			return it, true
		}
	}
	for _, av := range c.vm.PinnedApps {
		if av.SearchItem.ResultID == resultID {
			return av.SearchItem, true
		}
	}
	for _, av := range c.vm.CatalogApps {
		if av.SearchItem.ResultID == resultID {
			return av.SearchItem, true
		}
	}
	for _, r := range c.vm.RecentItems {
		if r.ResultID == resultID {
			return recentItemToSearchItem(r), true
		}
	}
	return model.SearchItem{}, false
}

func recentItemToSearchItem(r model.RecentItem) model.SearchItem {
	nativePath := ""
	if r.TargetRef.FileRef != nil {
		nativePath = r.TargetRef.FileRef.CurrentNativePath
	}
	return model.SearchItem{
		ResultID:    r.ResultID,
		Provider:    "history",
		LastUsedAt:  &r.LastUsedAt,
		Kind:        r.Kind,
		TargetRef:   r.TargetRef,
		DisplayName: r.DisplayName,
		DisplayPath: r.DisplayPath,
		NativePath:  nativePath,
		AppID:       r.TargetRef.AppID,
		Type:        r.Type,
		Unavailable: !r.Available,
	}
}

func defaultActionForItem(item model.SearchItem) model.ActionKind {
	switch item.Kind {
	case model.ItemKindApp:
		return model.ActionLaunch
	default:
		return model.ActionOpen
	}
}

func extractNativePath(item model.SearchItem) (string, []byte) {
	if item.TargetRef.FileRef != nil {
		p := item.TargetRef.FileRef.CurrentNativePath
		b := item.TargetRef.FileRef.CurrentNativePathBytes
		if p != "" || len(b) > 0 {
			return p, b
		}
	}
	if item.FoldedFileRef != nil {
		p := item.FoldedFileRef.CurrentNativePath
		b := item.FoldedFileRef.CurrentNativePathBytes
		if p != "" || len(b) > 0 {
			return p, b
		}
	}
	return item.NativePath, nil
}
