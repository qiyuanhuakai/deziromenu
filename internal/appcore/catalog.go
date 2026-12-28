package appcore

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/persistence"
)

// pinyinIndex holds precomputed Pinyin keys for a single app entry ONLY (Spec APP-004).
// Never built for file entries.
type pinyinIndex struct {
	full     string // concatenated syllables, e.g. "weixin"
	initials string // syllable initials, e.g. "wx"
}

type indexedApp struct {
	entry        model.AppEntry
	override     model.AppOverride
	nameLower    string
	namePinyin   pinyinIndex
	aliasesLower []string
	aliasPinyins []pinyinIndex
	keywordsLow  []string
}

// AppCatalog owns discovered system apps, manual apps, user overrides, flat categories,
// and precomputed Pinyin indices (Spec APP-001..004).
// All mutations are performed exclusively on AppCore's single-writer loop.
type AppCatalog struct {
	gridOrder    []string
	systemApps   map[string]model.AppEntry    // keyed by AppID
	manualApps   map[string]model.AppEntry    // keyed by manual UUID AppID
	overrides    map[string]model.AppOverride // keyed by AppID (stored separately from system catalog)
	categories   []model.AppCategory
	folders      []model.LaunchpadFolder
	indexedCache map[string]indexedApp
	dirtyIndex   bool
	views        *catalogViews
}

// NewAppCatalog initializes an AppCatalog from persisted AppsState.
func NewAppCatalog(st persistence.AppsState) *AppCatalog {
	cat := &AppCatalog{
		gridOrder:    append([]string(nil), st.GridOrder...),
		systemApps:   make(map[string]model.AppEntry),
		manualApps:   make(map[string]model.AppEntry),
		overrides:    make(map[string]model.AppOverride),
		indexedCache: make(map[string]indexedApp),
		dirtyIndex:   true,
	}
	for k, v := range st.Overrides {
		if v.AppID == "" {
			v.AppID = k
		}
		cat.overrides[k] = v
	}
	for _, m := range st.ManualApps {
		cp := m
		cp.LaunchTarget = m.LaunchTarget.Clone()
		cp.SourceKind = model.AppSourceManual
		syncDerivedEntryFields(&cp)
		cp.Origin = desktop.ClassifyAppOrigin(cp)
		cp = withAppOrigin(cp, cp.Origin)
		if cp.AppID == "" {
			cp.AppID = "manual:" + uuid.NewString()
		}
		cat.manualApps[cp.AppID] = cp
	}
	cat.categories = append([]model.AppCategory(nil), st.Categories...)
	sortCategories(cat.categories)
	for _, f := range st.Folders {
		cp := f
		cp.Size = model.NormalizeFolderSize(f.Size)
		cp.AppIDs = append([]string(nil), f.AppIDs...)
		cat.folders = append(cat.folders, cp)
	}
	sortFolders(cat.folders)
	return cat
}

// ExportState produces a persistence.AppsState snapshot (overrides, manual apps, categories, folders).
// System-discovered catalog entries are intentionally stored separately (Spec APP-004).
func (c *AppCatalog) ExportState() persistence.AppsState {
	st := persistence.NewAppsState()
	st.GridOrder = append([]string(nil), c.gridOrder...)
	for k, v := range c.overrides {
		st.Overrides[k] = v
	}
	manual := make([]model.AppEntry, 0, len(c.manualApps))
	for _, m := range c.manualApps {
		cp := m
		cp.LaunchTarget = m.LaunchTarget.Clone()
		manual = append(manual, cp)
	}
	sort.Slice(manual, func(i, j int) bool {
		return manual[i].AppID < manual[j].AppID
	})
	st.ManualApps = manual
	st.Categories = append([]model.AppCategory(nil), c.categories...)
	for _, f := range c.folders {
		cp := f
		cp.Size = model.NormalizeFolderSize(f.Size)
		cp.AppIDs = append([]string(nil), f.AppIDs...)
		st.Folders = append(st.Folders, cp)
	}
	return st
}

// MergeDiscovered updates the system application catalog without ever losing user overrides,
// pins, hidden flags, categories, or manual entries (Spec APP-003, APP-004, AC-APP-03, AC-APP-05).
func (c *AppCatalog) MergeDiscovered(discovered []model.AppEntry) {
	newSystem := make(map[string]model.AppEntry, len(discovered))
	byPlatformID := make(map[string]string, len(discovered))
	byEntryPath := make(map[string]string, len(discovered))

	for _, raw := range discovered {
		ent := raw
		ent.SourceKind = model.AppSourceSystem
		if ent.Origin == "" || ent.Origin == model.AppOriginManual {
			ent.Origin = desktop.ClassifyAppOrigin(ent)
		}
		// Auto-categorize Windows vs WSL entries via SystemCategories (user custom categories always take precedence, v0.1.3).
		if len(ent.SystemCategories) == 0 {
			switch ent.Origin {
			case model.AppOriginWSL:
				ent.SystemCategories = []string{"WSL"}
			case model.AppOriginWindows:
				ent.SystemCategories = []string{"Windows"}
			}
		}
		ent.LaunchTarget = raw.LaunchTarget.Clone()
		if ent.AppID == "" {
			ent.AppID = "sys:" + ent.PlatformID
		}
		if _, dup := newSystem[ent.AppID]; dup {
			continue
		}
		newSystem[ent.AppID] = ent
		if ent.PlatformID != "" {
			byPlatformID[strings.ToLower(ent.PlatformID)] = ent.AppID
		}
		if ent.EntryPath != "" {
			byEntryPath[normalizePathKey(ent.EntryPath)] = ent.AppID
		}
	}

	// Inherit overrides across upgrades if platform_id or entry_path moved to a new AppID (Spec APP-004).
	for oldID, prev := range c.systemApps {
		if _, stillPresent := newSystem[oldID]; stillPresent {
			continue
		}
		// Try matching by platform ID or entry path first.
		var matchedNewID string
		if prev.PlatformID != "" {
			if id, ok := byPlatformID[strings.ToLower(prev.PlatformID)]; ok {
				matchedNewID = id
			}
		}
		if matchedNewID == "" && prev.EntryPath != "" {
			if id, ok := byEntryPath[normalizePathKey(prev.EntryPath)]; ok {
				matchedNewID = id
			}
		}
		if matchedNewID != "" && matchedNewID != oldID {
			if ov, hasOv := c.overrides[oldID]; hasOv {
				if _, exists := c.overrides[matchedNewID]; !exists {
					ov.AppID = matchedNewID
					c.overrides[matchedNewID] = ov
				}
				delete(c.overrides, oldID)
			}
			continue
		}
		// If a previously overridden system app disappeared, keep it marked Unavailable so overrides survive (AC-APP-05)!
		if _, hasOv := c.overrides[oldID]; hasOv {
			unavailable := prev
			unavailable.Available = false
			if unavailable.UnavailableReason == "" {
				unavailable.UnavailableReason = "application is no longer discovered on this system"
			}
			newSystem[oldID] = unavailable
		}
	}

	// Also ensure any persisted override pointing to an absent system app is preserved safely.
	c.systemApps = newSystem
	c.dirtyIndex = true
}

// RevalidateManualApps checks each manual app via validateFn, marking missing targets unavailable
// without deleting user entries or overrides (Spec APP-003, AC-APP-05).
func (c *AppCatalog) RevalidateManualApps(validateFn func(model.AppEntry) (bool, string)) {
	if validateFn == nil {
		return
	}
	for id, ent := range c.manualApps {
		ok, reason := validateFn(ent)
		ent.Available = ok
		if !ok {
			ent.UnavailableReason = reason
		} else {
			ent.UnavailableReason = ""
			ent.PendingRepair = false
		}
		c.manualApps[id] = ent
	}
	c.dirtyIndex = true
}

// AddManualApp adds a manual app entry OR reuses an existing discovered system app_id when the user
// adds an already-discovered app with default launch configuration (Spec APP-002).
// Returns (appID, reusedSystemApp, error).
func (c *AppCatalog) AddManualApp(in ManualAppInput) (string, bool, error) {
	if err := in.LaunchTarget.Validate(); err != nil {
		return "", false, model.NewError(model.ErrInvalidQuery, err.Error())
	}

	// Check if this refers to an already-discovered system app with default configuration (APP-002).
	if !in.CustomLaunchSpec && !hasCustomLaunchConfig(in.LaunchTarget) {
		if sysID, ok := c.findMatchingSystemApp(in); ok {
			ov := c.overrides[sysID]
			ov.AppID = sysID
			ov.Hidden = false
			ov.Pinned = true
			if in.Category != "" {
				ov.Category = in.Category
			}
			if in.Alias != "" {
				ov.Alias = in.Alias
			}
			if len(in.Aliases) > 0 {
				ov.Aliases = append([]string(nil), in.Aliases...)
			}
			if in.CustomIcon != "" {
				ov.CustomIcon = in.CustomIcon
			}
			ov.UpdatedAt = time.Now().UTC()
			c.overrides[sysID] = ov
			c.dirtyIndex = true
			return sysID, true, nil
		}
	}

	displayName := strings.TrimSpace(in.DisplayName)
	if displayName == "" {
		displayName = deriveDisplayName(in.LaunchTarget)
	}
	if displayName == "" {
		return "", false, model.NewError(model.ErrInvalidQuery, "display name is required")
	}

	newID := "manual:" + uuid.NewString()
	ent := model.AppEntry{
		AppID:             newID,
		SourceKind:        model.AppSourceManual,
		DisplayName:       displayName,
		LaunchTarget:      in.LaunchTarget.Clone(),
		OriginSystemAppID: in.OriginSystemID,
		Available:         true,
	}
	syncDerivedEntryFields(&ent)
	ent.Origin = desktop.ClassifyAppOrigin(ent)
	switch ent.Origin {
	case model.AppOriginWSL:
		ent.SystemCategories = []string{"WSL"}
	case model.AppOriginWindows:
		ent.SystemCategories = []string{"Windows"}
	}
	c.manualApps[newID] = ent

	ov := model.AppOverride{
		AppID:      newID,
		Pinned:     in.Pinned,
		Alias:      strings.TrimSpace(in.Alias),
		Aliases:    append([]string(nil), in.Aliases...),
		Category:   in.Category,
		CustomIcon: in.CustomIcon,
		UpdatedAt:  time.Now().UTC(),
	}
	if ov.Pinned || ov.Alias != "" || len(ov.Aliases) > 0 || ov.Category != "" || ov.CustomIcon != "" {
		c.overrides[newID] = ov
	}
	c.dirtyIndex = true
	return newID, false, nil
}

// UpdateManualApp updates an existing manual application entry (Spec APP-002).
func (c *AppCatalog) UpdateManualApp(in ManualAppInput) error {
	if in.AppID == "" {
		return model.NewError(model.ErrInvalidQuery, "app_id is required to update a manual app")
	}
	ent, ok := c.manualApps[in.AppID]
	if !ok {
		return model.NewError(model.ErrNotFound, fmt.Sprintf("manual app %q not found", in.AppID))
	}
	if err := in.LaunchTarget.Validate(); err != nil {
		return model.NewError(model.ErrInvalidQuery, err.Error())
	}
	if name := strings.TrimSpace(in.DisplayName); name != "" {
		ent.DisplayName = name
	}
	ent.LaunchTarget = in.LaunchTarget.Clone()
	ent.PendingRepair = false
	ent.Available = true
	ent.UnavailableReason = ""
	syncDerivedEntryFields(&ent)
	ent.Origin = desktop.ClassifyAppOrigin(ent)
	switch ent.Origin {
	case model.AppOriginWSL:
		ent.SystemCategories = []string{"WSL"}
	case model.AppOriginWindows:
		ent.SystemCategories = []string{"Windows"}
	}
	c.manualApps[in.AppID] = ent

	ov := c.overrides[in.AppID]
	ov.AppID = in.AppID
	ov.Pinned = in.Pinned
	ov.Alias = strings.TrimSpace(in.Alias)
	ov.Aliases = append([]string(nil), in.Aliases...)
	ov.Category = in.Category
	ov.CustomIcon = in.CustomIcon
	ov.UpdatedAt = time.Now().UTC()
	c.overrides[in.AppID] = ov

	c.dirtyIndex = true
	return nil
}

// DeleteManualApp permanently deletes a manual app entry and its dedicated override (Spec APP-003).
// Refuses to delete system apps (system apps must be hidden via HideApp, never uninstalled).
func (c *AppCatalog) DeleteManualApp(appID string) error {
	if _, ok := c.manualApps[appID]; !ok {
		if _, isSys := c.systemApps[appID]; isSys {
			return model.NewError(model.ErrActionUnsupported, "system applications cannot be deleted; use Hide instead")
		}
		return model.NewError(model.ErrNotFound, fmt.Sprintf("manual app %q not found", appID))
	}
	delete(c.manualApps, appID)
	c.forgetTile("app:" + appID)
	delete(c.overrides, appID)
	c.removeAppFromAllFoldersLocked(appID)
	c.dirtyIndex = true
	return nil
}

// HideApp marks a system (or manual) app as hidden via separate AppOverride (Spec APP-003).
func (c *AppCatalog) HideApp(appID string) error {
	if !c.exists(appID) {
		return model.NewError(model.ErrNotFound, fmt.Sprintf("app %q not found", appID))
	}
	ov := c.overrides[appID]
	ov.AppID = appID
	ov.Hidden = true
	ov.UpdatedAt = time.Now().UTC()
	c.overrides[appID] = ov
	c.dirtyIndex = true
	return nil
}

// RestoreApp clears the hidden flag on an app override (Spec APP-003).
func (c *AppCatalog) RestoreApp(appID string) error {
	ov, ok := c.overrides[appID]
	if !ok {
		return nil
	}
	ov.Hidden = false
	ov.UpdatedAt = time.Now().UTC()
	c.overrides[appID] = ov
	c.dirtyIndex = true
	return nil
}

// BatchHideApps marks multiple apps hidden in one atomic mutation (v0.1.2 Launchpad multi-select).
func (c *AppCatalog) BatchHideApps(appIDs []string) int {
	now := time.Now().UTC()
	count := 0
	for _, appID := range appIDs {
		if !c.exists(appID) {
			continue
		}
		ov := c.overrides[appID]
		if ov.Hidden {
			continue
		}
		ov.AppID = appID
		ov.Hidden = true
		ov.UpdatedAt = now
		c.overrides[appID] = ov
		count++
	}
	if count > 0 {
		c.dirtyIndex = true
	}
	return count
}

// BatchRestoreApps clears hidden flags for multiple apps (or all hidden apps if appIDs is empty, v0.1.2).
func (c *AppCatalog) BatchRestoreApps(appIDs []string) int {
	now := time.Now().UTC()
	count := 0
	if len(appIDs) == 0 {
		for id, ov := range c.overrides {
			if ov.Hidden {
				ov.Hidden = false
				ov.UpdatedAt = now
				c.overrides[id] = ov
				count++
			}
		}
	} else {
		for _, id := range appIDs {
			ov, ok := c.overrides[id]
			if !ok || !ov.Hidden {
				continue
			}
			ov.Hidden = false
			ov.UpdatedAt = now
			c.overrides[id] = ov
			count++
		}
	}
	if count > 0 {
		c.dirtyIndex = true
	}
	return count
}

// SetPinned pins or unpins an app entry (Spec APP-002/004).
func (c *AppCatalog) SetPinned(appID string, pinned bool) error {
	if !c.exists(appID) {
		return model.NewError(model.ErrNotFound, fmt.Sprintf("app %q not found", appID))
	}
	ov := c.overrides[appID]
	ov.AppID = appID
	ov.Pinned = pinned
	ov.UpdatedAt = time.Now().UTC()
	c.overrides[appID] = ov
	c.dirtyIndex = true
	return nil
}

// SetOrder updates the user custom sort order of an app entry.
func (c *AppCatalog) SetOrder(appID string, order int) error {
	if !c.exists(appID) {
		return model.NewError(model.ErrNotFound, fmt.Sprintf("app %q not found", appID))
	}
	ov := c.overrides[appID]
	ov.AppID = appID
	ov.Order = order
	ov.UpdatedAt = time.Now().UTC()
	c.overrides[appID] = ov
	c.dirtyIndex = true
	return nil
}

// SetAlias updates the user alias(es) for an app entry, keeping Alias and Aliases synchronized (v0.1.2).
func (c *AppCatalog) SetAlias(appID string, alias string, aliases []string) error {
	if !c.exists(appID) {
		return model.NewError(model.ErrNotFound, fmt.Sprintf("app %q not found", appID))
	}
	seen := make(map[string]struct{})
	var cleanList []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		if _, dup := seen[s]; !dup {
			seen[s] = struct{}{}
			cleanList = append(cleanList, s)
		}
	}
	add(alias)
	for _, a := range aliases {
		add(a)
	}
	ov := c.overrides[appID]
	ov.AppID = appID
	ov.Aliases = cleanList
	if len(cleanList) > 0 {
		ov.Alias = cleanList[0]
	} else {
		ov.Alias = ""
	}
	ov.UpdatedAt = time.Now().UTC()
	c.overrides[appID] = ov
	c.dirtyIndex = true
	return nil
}

// SetAppCategory assigns an app to a flat user category (or "" to uncategorize).
func (c *AppCatalog) SetAppCategory(appID, categoryID string) error {
	if !c.exists(appID) {
		return model.NewError(model.ErrNotFound, fmt.Sprintf("app %q not found", appID))
	}
	if categoryID != "" && !c.hasCategory(categoryID) {
		return model.NewError(model.ErrNotFound, fmt.Sprintf("category %q not found", categoryID))
	}
	ov := c.overrides[appID]
	ov.AppID = appID
	ov.Category = categoryID
	ov.UpdatedAt = time.Now().UTC()
	c.overrides[appID] = ov
	c.dirtyIndex = true
	return nil
}

// AddCategory creates a new flat user category (Spec APP-004).
func (c *AppCatalog) AddCategory(name string) (model.AppCategory, error) {
	clean := strings.TrimSpace(name)
	if clean == "" {
		return model.AppCategory{}, model.NewError(model.ErrInvalidQuery, "category name cannot be empty")
	}
	for _, existing := range c.categories {
		if strings.EqualFold(existing.Name, clean) {
			return model.AppCategory{}, model.NewError(model.ErrConflict, fmt.Sprintf("category %q already exists", clean))
		}
	}
	cat := model.AppCategory{
		ID:    "cat:" + uuid.NewString(),
		Name:  clean,
		Order: len(c.categories),
	}
	c.categories = append(c.categories, cat)
	return cat, nil
}

// RenameCategory renames an existing flat category.
func (c *AppCatalog) RenameCategory(id, newName string) error {
	clean := strings.TrimSpace(newName)
	if clean == "" {
		return model.NewError(model.ErrInvalidQuery, "category name cannot be empty")
	}
	for i := range c.categories {
		if c.categories[i].ID == id {
			c.categories[i].Name = clean
			return nil
		}
	}
	return model.NewError(model.ErrNotFound, fmt.Sprintf("category %q not found", id))
}

// MoveCategory updates the position of a flat category.
func (c *AppCatalog) MoveCategory(id string, newOrder int) error {
	idx := -1
	for i := range c.categories {
		if c.categories[i].ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return model.NewError(model.ErrNotFound, fmt.Sprintf("category %q not found", id))
	}
	if newOrder < 0 {
		newOrder = 0
	}
	if newOrder >= len(c.categories) {
		newOrder = len(c.categories) - 1
	}
	item := c.categories[idx]
	c.categories = append(c.categories[:idx], c.categories[idx+1:]...)
	c.categories = append(c.categories[:newOrder], append([]model.AppCategory{item}, c.categories[newOrder:]...)...)
	for i := range c.categories {
		c.categories[i].Order = i
	}
	return nil
}

// DeleteCategory removes a category and returns all member apps to uncategorized (Spec APP-003).
func (c *AppCatalog) DeleteCategory(id string) error {
	found := false
	kept := c.categories[:0]
	for _, cat := range c.categories {
		if cat.ID == id {
			found = true
			continue
		}
		kept = append(kept, cat)
	}
	if !found {
		return model.NewError(model.ErrNotFound, fmt.Sprintf("category %q not found", id))
	}
	for i := range kept {
		kept[i].Order = i
	}
	c.categories = kept
	for appID, ov := range c.overrides {
		if ov.Category == id {
			ov.Category = ""
			ov.UpdatedAt = time.Now().UTC()
			c.overrides[appID] = ov
		}
	}
	c.dirtyIndex = true
	return nil
}

// Categories returns a copy of all flat user categories sorted by Order.
func (c *AppCatalog) Categories() []model.AppCategory {
	return append([]model.AppCategory(nil), c.categories...)
}

// Folders returns a copy of all persisted Launchpad folders sorted by Order (v0.1.3).
func (c *AppCatalog) Folders() []model.LaunchpadFolder {
	out := make([]model.LaunchpadFolder, len(c.folders))
	for i, f := range c.folders {
		cp := f
		cp.AppIDs = append([]string(nil), f.AppIDs...)
		out[i] = cp
	}
	return out
}

// CreateFolder accepts either a single context-menu target or a pair dropped together.
func (c *AppCatalog) CreateFolder(targetAppID, draggedAppID, name string) (model.LaunchpadFolder, error) {
	if targetAppID == "" || targetAppID == draggedAppID {
		return model.LaunchpadFolder{}, model.NewError(model.ErrInvalidQuery, "a target and an optional distinct app are required")
	}
	if !c.exists(targetAppID) || (draggedAppID != "" && !c.exists(draggedAppID)) {
		return model.LaunchpadFolder{}, model.NewError(model.ErrNotFound, "one or both apps not found")
	}
	cleanName := strings.TrimSpace(name)
	if cleanName == "" {
		cleanName = "Folder"
	}
	// Remove either app from any previous folder first (dissolving old folders if <=1 remains).
	c.removeAppFromAllFoldersLocked(targetAppID)
	ids := []string{targetAppID}
	if draggedAppID != "" {
		c.removeAppFromAllFoldersLocked(draggedAppID)
		ids = append(ids, draggedAppID)
	}

	order := len(c.folders)
	if ov, ok := c.overrides[targetAppID]; ok && ov.Order >= 0 {
		order = ov.Order
	}
	f := model.LaunchpadFolder{
		ID:     "folder:" + uuid.NewString(),
		Name:   cleanName,
		AppIDs: ids,
		Size:   model.FolderSize1x1,
		Order:  order,
	}
	c.folders = append(c.folders, f)
	if idx := slices.Index(c.gridOrder, "app:"+targetAppID); idx >= 0 {
		c.gridOrder = slices.Insert(c.gridOrder, idx, "folder:"+f.ID)
	}
	sortFolders(c.folders)
	return f, nil
}

// AddAppToFolder inserts appID into an existing Launchpad folder (v0.1.3).
func (c *AppCatalog) AddAppToFolder(folderID, appID string) error {
	if !c.exists(appID) {
		return model.NewError(model.ErrNotFound, fmt.Sprintf("app %q not found", appID))
	}
	targetIdx := -1
	for i := range c.folders {
		if c.folders[i].ID == folderID {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		return model.NewError(model.ErrNotFound, fmt.Sprintf("folder %q not found", folderID))
	}
	for _, existing := range c.folders[targetIdx].AppIDs {
		if existing == appID {
			return nil
		}
	}
	c.removeAppFromAllFoldersLocked(appID)
	// Re-locate targetIdx in case an earlier folder dissolved.
	for i := range c.folders {
		if c.folders[i].ID == folderID {
			c.folders[i].AppIDs = append(c.folders[i].AppIDs, appID)
			return nil
		}
	}
	return model.NewError(model.ErrNotFound, fmt.Sprintf("folder %q not found", folderID))
}

// RemoveAppFromFolder removes appID from folderID and automatically dissolves the folder if <= 1 app remains (v0.1.3).
func (c *AppCatalog) RemoveAppFromFolder(folderID, appID string) (dissolved bool, err error) {
	for i := range c.folders {
		if c.folders[i].ID != folderID {
			continue
		}
		kept := make([]string, 0, len(c.folders[i].AppIDs))
		for _, id := range c.folders[i].AppIDs {
			if id != appID {
				kept = append(kept, id)
			}
		}
		if len(kept) == len(c.folders[i].AppIDs) {
			return false, model.NewError(model.ErrNotFound, "app is not in folder")
		}
		if len(kept) <= 1 {
			c.forgetTile("folder:" + folderID)
			c.folders = append(c.folders[:i], c.folders[i+1:]...)
			return true, nil
		}
		c.folders[i].AppIDs = kept
		return false, nil
	}
	return false, model.NewError(model.ErrNotFound, fmt.Sprintf("folder %q not found", folderID))
}

// RenameFolder updates a Launchpad folder's display name (v0.1.3).
func (c *AppCatalog) RenameFolder(folderID, newName string) error {
	clean := strings.TrimSpace(newName)
	if clean == "" {
		return model.NewError(model.ErrInvalidQuery, "folder name cannot be empty")
	}
	for i := range c.folders {
		if c.folders[i].ID == folderID {
			c.folders[i].Name = clean
			return nil
		}
	}
	return model.NewError(model.ErrNotFound, fmt.Sprintf("folder %q not found", folderID))
}

// ResizeFolder sets a Launchpad folder's grid footprint (1x1, 2x1, or 2x2, v0.1.3).
func (c *AppCatalog) ResizeFolder(folderID string, size model.FolderSize) error {
	if !size.IsValid() {
		return model.NewError(model.ErrInvalidQuery, fmt.Sprintf("invalid folder size %q", size))
	}
	for i := range c.folders {
		if c.folders[i].ID == folderID {
			c.folders[i].Size = size
			return nil
		}
	}
	return model.NewError(model.ErrNotFound, fmt.Sprintf("folder %q not found", folderID))
}

func (c *AppCatalog) forgetTile(key string) {
	c.gridOrder = slices.DeleteFunc(c.gridOrder, func(k string) bool { return k == key })
}

// DeleteFolder ungroups a Launchpad folder without hiding or deleting any member apps (v0.1.3).
func (c *AppCatalog) DeleteFolder(folderID string) error {
	for i := range c.folders {
		if c.folders[i].ID == folderID {
			c.forgetTile("folder:" + folderID)
			c.folders = append(c.folders[:i], c.folders[i+1:]...)
			return nil
		}
	}
	return model.NewError(model.ErrNotFound, fmt.Sprintf("folder %q not found", folderID))
}

func (c *AppCatalog) removeAppFromAllFoldersLocked(appID string) {
	keptFolders := c.folders[:0]
	for _, f := range c.folders {
		keptApps := make([]string, 0, len(f.AppIDs))
		for _, id := range f.AppIDs {
			if id != appID {
				keptApps = append(keptApps, id)
			}
		}
		if len(keptApps) == len(f.AppIDs) || len(keptApps) > 1 {
			f.AppIDs = keptApps
			keptFolders = append(keptFolders, f)
		} else {
			c.forgetTile("folder:" + f.ID)
		}
	}
	c.folders = keptFolders
}

func sortFolders(folders []model.LaunchpadFolder) {
	sort.SliceStable(folders, func(i, j int) bool {
		if folders[i].Order != folders[j].Order {
			return folders[i].Order < folders[j].Order
		}
		return folders[i].Name < folders[j].Name
	})
}

// Apply an override on the read path. Automatic discovery, manual target
// changes and export must retain the original evidence so reset works.
func withAppOrigin(ent model.AppEntry, origin model.AppOrigin) model.AppEntry {
	if origin != model.AppOriginWindows && origin != model.AppOriginWSL {
		return ent
	}
	ent.Origin = origin
	label := "Windows"
	if origin == model.AppOriginWSL {
		label = "WSL"
	}
	if len(ent.SystemCategories) == 1 && ent.SystemCategories[0] == label {
		return ent
	}
	cats := []string{label}
	for _, cat := range ent.SystemCategories {
		if cat != "WSL" && cat != "Windows" {
			cats = append(cats, cat)
		}
	}
	ent.SystemCategories = cats
	return ent
}

func (c *AppCatalog) SetOrigin(id string, origin model.AppOrigin) error {
	ent, ov, ok := c.Get(id)
	if !ok {
		return model.NewError(model.ErrNotFound, "unknown application")
	}
	if (ent.Origin != model.AppOriginWindows && ent.Origin != model.AppOriginWSL) || (origin != "" && origin != model.AppOriginWindows && origin != model.AppOriginWSL) {
		return model.NewError(model.ErrInvalidQuery, "unsupported application origin")
	}
	ov.AppID, ov.Origin, ov.UpdatedAt = id, origin, time.Now().UTC()
	c.overrides[id] = ov
	c.dirtyIndex = true
	return nil
}

// Get returns an app entry and its merged override by AppID.
func (c *AppCatalog) Get(appID string) (model.AppEntry, model.AppOverride, bool) {
	if ent, ok := c.manualApps[appID]; ok {
		ov := c.overrides[appID]
		return withAppOrigin(ent, ov.Origin), ov, true
	}
	if ent, ok := c.systemApps[appID]; ok {
		ov := c.overrides[appID]
		return withAppOrigin(ent, ov.Origin), ov, true
	}
	return model.AppEntry{}, model.AppOverride{}, false
}

// HiddenAppIDs returns the set of hidden AppIDs (used to filter history recommendations, Spec APP-003, HIS-002).
func (c *AppCatalog) HiddenAppIDs() map[string]bool {
	out := make(map[string]bool)
	for id, ov := range c.overrides {
		if ov.Hidden {
			out[id] = true
		}
	}
	return out
}

// Keep just the last immutable result. History updates and launchpad layout
// can share these slices. Rebuilding the index invalidates them even when a
// search observes a catalog edit before the empty search page does.
type catalogViews struct {
	category                string
	pinned, catalog, hidden []AppItemView
}

type launchpadSortKey struct {
	alpha, lower, id string
}

func newLaunchpadSortKey(label, id string) launchpadSortKey {
	return launchpadSortKey{launchpadAlphaSortKey(label), strings.ToLower(label), id}
}

func (k launchpadSortKey) less(other launchpadSortKey) bool {
	if k.alpha != other.alpha {
		return k.alpha < other.alpha
	}
	if k.lower != other.lower {
		return k.lower < other.lower
	}
	return k.id < other.id
}

// Views returns immutable, capacity-limited slices for empty-state & settings views.
func (c *AppCatalog) Views(activeCategoryID string) (pinned, catalog, hidden []AppItemView) {
	c.ensureIndex()
	if v := c.views; v != nil && v.category == activeCategoryID {
		return v.pinned, v.catalog, v.hidden
	}

	// Compute Pinyin at most once per new label. Sort compact keys once and
	// project all three lists from the same order without moving AppItemViews.
	type row struct {
		key     launchpadSortKey
		label   string
		order   int
		include bool
	}
	rows := make([]row, 0, len(c.indexedCache))
	var np, nc, nh int
	for id, ia := range c.indexedCache {
		include := !ia.override.Hidden && matchesCategoryFilter(ia.entry, ia.override, activeCategoryID)
		if ia.override.Hidden {
			nh++
		} else {
			if ia.override.Pinned {
				np++
			}
			if include {
				nc++
			} else if !ia.override.Pinned {
				continue
			}
		}
		label := computeLaunchpadLabel(ia.entry, ia.override)
		var key launchpadSortKey
		if label == ia.entry.DisplayName && label == strings.TrimSpace(label) {
			key = launchpadSortKey{ia.namePinyin.full, ia.nameLower, id}
			if key.alpha == "" {
				key.alpha = key.lower
			}
		} else {
			key = newLaunchpadSortKey(label, id)
		}
		rows = append(rows, row{key, label, ia.override.Order, include})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].order != rows[j].order {
			return rows[i].order < rows[j].order
		}
		return rows[i].key.less(rows[j].key)
	})

	if np > 0 {
		pinned = make([]AppItemView, 0, np)
	}
	if nc > 0 {
		catalog = make([]AppItemView, 0, nc)
	}
	if nh > 0 {
		hidden = make([]AppItemView, 0, nh)
	}
	for _, r := range rows {
		ia := c.indexedCache[r.key.id]
		view := AppItemView{
			Entry: ia.entry, Override: ia.override,
			SearchItem:     appEntryToSearchItem(ia.entry, ia.override, model.MatchInfo{}),
			LaunchpadLabel: r.label,
		}
		if ia.override.Hidden {
			hidden = append(hidden, view)
			continue
		}
		if ia.override.Pinned {
			pinned = append(pinned, view)
		}
		if r.include {
			catalog = append(catalog, view)
		}
	}
	c.views = &catalogViews{activeCategoryID, pinned, catalog, hidden}
	return pinned, catalog, hidden
}

func (c *AppCatalog) ensureIndex() {
	if !c.dirtyIndex {
		return
	}
	idx := make(map[string]indexedApp, len(c.systemApps)+len(c.manualApps))
	addEntry := func(ent model.AppEntry) {
		ov := c.overrides[ent.AppID]
		ent = withAppOrigin(ent, ov.Origin)
		aliases := ov.AllAliases()
		aliasesLower := make([]string, len(aliases))
		aliasPinyins := make([]pinyinIndex, len(aliases))
		for i, a := range aliases {
			aliasesLower[i] = strings.ToLower(a)
			aliasPinyins[i] = computePinyin(a)
		}
		kwLow := make([]string, len(ent.Keywords))
		for i, k := range ent.Keywords {
			kwLow[i] = strings.ToLower(k)
		}
		idx[ent.AppID] = indexedApp{
			entry:        ent,
			override:     ov,
			nameLower:    strings.ToLower(ent.DisplayName),
			namePinyin:   computePinyin(ent.DisplayName),
			aliasesLower: aliasesLower,
			aliasPinyins: aliasPinyins,
			keywordsLow:  kwLow,
		}
	}
	for _, ent := range c.systemApps {
		addEntry(ent)
	}
	for _, ent := range c.manualApps {
		addEntry(ent)
	}
	c.views = nil
	c.indexedCache = idx
	c.dirtyIndex = false
}

func (c *AppCatalog) exists(appID string) bool {
	if _, ok := c.manualApps[appID]; ok {
		return true
	}
	_, ok := c.systemApps[appID]
	return ok
}

func (c *AppCatalog) hasCategory(id string) bool {
	for _, cat := range c.categories {
		if cat.ID == id {
			return true
		}
	}
	return false
}

func (c *AppCatalog) findMatchingSystemApp(in ManualAppInput) (string, bool) {
	if in.OriginSystemID != "" {
		if _, ok := c.systemApps[in.OriginSystemID]; ok {
			return in.OriginSystemID, true
		}
	}
	switch in.LaunchTarget.Kind {
	case model.LaunchTargetSystemApp:
		pid := strings.ToLower(strings.TrimSpace(in.LaunchTarget.SystemApp.PlatformID))
		for id, ent := range c.systemApps {
			if strings.ToLower(ent.PlatformID) == pid {
				return id, true
			}
		}
	case model.LaunchTargetExecutable:
		targetKey := normalizePathKey(in.LaunchTarget.Executable.Path)
		for id, ent := range c.systemApps {
			if ent.ExecutablePath != "" && normalizePathKey(ent.ExecutablePath) == targetKey {
				return id, true
			}
			if ent.EntryPath != "" && normalizePathKey(ent.EntryPath) == targetKey {
				return id, true
			}
		}
	case model.LaunchTargetShortcut:
		targetKey := normalizePathKey(in.LaunchTarget.Shortcut.Path)
		for id, ent := range c.systemApps {
			if ent.EntryPath != "" && normalizePathKey(ent.EntryPath) == targetKey {
				return id, true
			}
		}
	}
	return "", false
}

func hasCustomLaunchConfig(lt model.LaunchTarget) bool {
	switch lt.Kind {
	case model.LaunchTargetExecutable:
		return lt.Executable != nil && (len(lt.Executable.Args) > 0 || strings.TrimSpace(lt.Executable.CWD) != "" || lt.Executable.RequiresTerminal || lt.Executable.HideTerminal)
	case model.LaunchTargetShortcut:
		return lt.Shortcut != nil && (len(lt.Shortcut.Args) > 0 || strings.TrimSpace(lt.Shortcut.CWD) != "")
	default:
		return false
	}
}

func syncDerivedEntryFields(ent *model.AppEntry) {
	// Older versions saved links picked in the app dialog as executables.
	// Preserve the application ID and its overrides, and let Shell handle
	// the link's own arguments and working directory.
	if ref := ent.LaunchTarget.Executable; runtime.GOOS == "windows" && ent.SourceKind == model.AppSourceManual && ent.LaunchTarget.Kind == model.LaunchTargetExecutable && ref != nil && strings.EqualFold(filepath.Ext(ref.Path), ".lnk") && len(ref.Args) == 0 {
		ent.LaunchTarget = model.LaunchTarget{Kind: model.LaunchTargetShortcut, Shortcut: &model.ShortcutRef{Path: ref.Path}}
		ent.RequiresTerminal = false
	}
	switch ent.LaunchTarget.Kind {
	case model.LaunchTargetExecutable:
		if ent.LaunchTarget.Executable != nil {
			ent.ExecutablePath = ent.LaunchTarget.Executable.Path
			ent.EntryPath = ent.LaunchTarget.Executable.Path
			ent.Args = append([]string(nil), ent.LaunchTarget.Executable.Args...)
			ent.CWD = ent.LaunchTarget.Executable.CWD
			ent.RequiresTerminal = ent.LaunchTarget.Executable.RequiresTerminal
			if ent.IconRef == "" {
				ent.IconRef = ent.LaunchTarget.Executable.Path
			}
		}
	case model.LaunchTargetShortcut:
		if ent.LaunchTarget.Shortcut != nil {
			ent.EntryPath = ent.LaunchTarget.Shortcut.Path
			ent.ExecutablePath = ent.LaunchTarget.Shortcut.TargetPath
			ent.Args = append([]string(nil), ent.LaunchTarget.Shortcut.Args...)
			ent.CWD = ent.LaunchTarget.Shortcut.CWD
			if ent.IconRef == "" {
				ent.IconRef = ent.LaunchTarget.Shortcut.Path
			}
		}
	case model.LaunchTargetSystemApp:
		if ent.LaunchTarget.SystemApp != nil {
			ent.PlatformID = ent.LaunchTarget.SystemApp.PlatformID
			ent.EntryPath = ent.LaunchTarget.SystemApp.DesktopFile
		}
	}
}

func deriveDisplayName(lt model.LaunchTarget) string {
	switch lt.Kind {
	case model.LaunchTargetExecutable:
		if lt.Executable != nil {
			base := filepath.Base(lt.Executable.Path)
			return strings.TrimSuffix(base, filepath.Ext(base))
		}
	case model.LaunchTargetShortcut:
		if lt.Shortcut != nil && lt.Shortcut.Path != "" {
			base := filepath.Base(lt.Shortcut.Path)
			return strings.TrimSuffix(base, filepath.Ext(base))
		}
	case model.LaunchTargetSystemApp:
		if lt.SystemApp != nil {
			return lt.SystemApp.PlatformID
		}
	}
	return ""
}

func sortCategories(cats []model.AppCategory) {
	sort.SliceStable(cats, func(i, j int) bool {
		if cats[i].Order != cats[j].Order {
			return cats[i].Order < cats[j].Order
		}
		return cats[i].Name < cats[j].Name
	})
}

func matchesCategoryFilter(ent model.AppEntry, ov model.AppOverride, activeCategoryID string) bool {
	if activeCategoryID == "" {
		return true
	}
	// Built-in auto-categories for Windows vs WSL (user custom category always takes precedence).
	switch activeCategoryID {
	case "sys:windows":
		return ov.Category == "" && ent.Origin == model.AppOriginWindows
	case "sys:wsl":
		return ov.Category == "" && ent.Origin == model.AppOriginWSL
	}
	return ov.Category == activeCategoryID
}

func normalizePathKey(p string) string {
	clean := filepath.Clean(strings.TrimSpace(p))
	if runtime.GOOS == "windows" {
		return strings.ToLower(clean)
	}
	return clean
}

// computePinyin precomputes full pinyin and initials ONLY for app catalog strings containing Han runes (Spec APP-004).
func computePinyin(s string) pinyinIndex {
	hasHan := false
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			hasHan = true
			break
		}
	}
	if !hasHan {
		return pinyinIndex{}
	}

	var fullBuf, initBuf strings.Builder
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			if syllable := firstReading(r); syllable != "" {
				fullBuf.WriteString(syllable)
				initBuf.WriteByte(syllable[0])
			}
		} else if unicode.IsLetter(r) || unicode.IsDigit(r) {
			lr := unicode.ToLower(r)
			fullBuf.WriteRune(lr)
			initBuf.WriteRune(lr)
		}
	}
	return pinyinIndex{
		full:     fullBuf.String(),
		initials: initBuf.String(),
	}
}

// computeLaunchpadLabel returns the primary user alias if configured, falling back to Entry.DisplayName (v0.1.4).
// Entry.DisplayName remains intact for search, tooltips, and the edit dialog.
func computeLaunchpadLabel(ent model.AppEntry, ov model.AppOverride) string {
	for _, a := range ov.AllAliases() {
		if clean := strings.TrimSpace(a); clean != "" {
			return clean
		}
	}
	return ent.DisplayName
}

// launchpadAlphaSortKey normalizes a Launchpad display label (app LaunchpadLabel or folder Name)
// into a lowercase initial/Pinyin alphabetical sort key so Latin and Chinese tiles sort together A-Z (v0.1.4).
func launchpadAlphaSortKey(label string) string {
	clean := strings.TrimSpace(label)
	if clean == "" {
		return ""
	}
	if py := computePinyin(clean); py.full != "" {
		return py.full
	}
	return strings.ToLower(clean)
}

// appEntryToSearchItem converts an AppEntry + AppOverride into a UI-ready model.SearchItem (Spec ACT-001, §12.1).
func appEntryToSearchItem(ent model.AppEntry, ov model.AppOverride, match model.MatchInfo) model.SearchItem {
	actions := availableAppActions(ent, ov)
	displayPath := ent.EntryPath
	nativePath := ""
	switch ent.LaunchTarget.Kind {
	case model.LaunchTargetExecutable:
		if ent.LaunchTarget.Executable != nil {
			nativePath = ent.LaunchTarget.Executable.Path
			displayPath = ent.LaunchTarget.Executable.Path
		}
	case model.LaunchTargetShortcut:
		if ent.LaunchTarget.Shortcut != nil {
			nativePath = ent.LaunchTarget.Shortcut.Path
			displayPath = ent.LaunchTarget.Shortcut.Path
		}
	case model.LaunchTargetSystemApp:
		if ent.EntryPath != "" && !strings.HasPrefix(strings.ToLower(ent.EntryPath), "shell:") {
			nativePath = ent.EntryPath
		}
		if displayPath == "" && ent.PlatformID != "" {
			displayPath = ent.PlatformID
		}
	}

	iconRef := ov.CustomIcon
	if iconRef == "" {
		iconRef = ent.IconRef
	}

	// v0.1.5: Synchronize primary user Alias across BOTH Search and Launchpad.
	// Original DisplayName stays intact on AppEntry and is surfaced in subtitle when aliased.
	primaryName := computeLaunchpadLabel(ent, ov)
	if primaryName != ent.DisplayName && ent.DisplayName != "" {
		if displayPath != "" {
			displayPath = ent.DisplayName + " · " + displayPath
		} else {
			displayPath = ent.DisplayName
		}
	}

	return model.SearchItem{
		ResultID: "app:" + ent.AppID,
		Provider: "apps",
		Kind:     model.ItemKindApp,
		TargetRef: model.TargetRef{
			Kind:  model.ItemKindApp,
			AppID: ent.AppID,
		},
		DisplayName:       primaryName,
		DisplayPath:       displayPath,
		NativePath:        nativePath,
		AppID:             ent.AppID,
		Type:              model.TypeGroupApp,
		Unavailable:       !ent.Available,
		UnavailableReason: ent.UnavailableReason,
		Pinned:            ov.Pinned,
		Category:          ov.Category,
		IconRef:           iconRef,
		AvailableActions:  actions,
		MatchInfo:         match,
	}
}

func availableAppActions(ent model.AppEntry, ov model.AppOverride) []model.ActionKind {
	var actions []model.ActionKind
	actions = append(actions, model.ActionLaunch)
	if ov.Pinned {
		actions = append(actions, model.ActionUnpin)
	} else {
		actions = append(actions, model.ActionPin)
	}

	hasRealDiskPath := false
	switch ent.LaunchTarget.Kind {
	case model.LaunchTargetExecutable:
		hasRealDiskPath = ent.LaunchTarget.Executable != nil && ent.LaunchTarget.Executable.Path != ""
	case model.LaunchTargetShortcut:
		hasRealDiskPath = ent.LaunchTarget.Shortcut != nil && ent.LaunchTarget.Shortcut.Path != ""
	case model.LaunchTargetSystemApp:
		hasRealDiskPath = ent.EntryPath != "" && !strings.HasPrefix(strings.ToLower(ent.EntryPath), "shell:")
	}

	if hasRealDiskPath {
		actions = append(actions, model.ActionReveal, model.ActionCopyPath, model.ActionCopyQuotedPath, model.ActionCopyURI)
	}
	if ent.PlatformID != "" || ent.LaunchTarget.Kind == model.LaunchTargetSystemApp {
		actions = append(actions, model.ActionCopyAppID)
	}

	if ent.SourceKind == model.AppSourceManual {
		actions = append(actions, model.ActionEdit, model.ActionDeleteManual)
	} else {
		if ov.Hidden {
			actions = append(actions, model.ActionRestore)
		} else {
			actions = append(actions, model.ActionHide)
		}
	}
	return actions
}
