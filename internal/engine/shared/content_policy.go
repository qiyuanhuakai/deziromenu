package shared

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// PlanContentPolicies resolves a single request against the entire source
// list before either backend starts changing persisted state. A global
// operation cannot opt unrelated folders into content indexing.
func PlanContentPolicies(sources []model.Source, id string, policy *model.ContentPolicy) (map[string]model.ContentPolicy, error) {
	updates := make(map[string]model.ContentPolicy)
	if id != "" && !slices.ContainsFunc(sources, func(s model.Source) bool { return s.SourceID == id }) {
		return nil, model.NewError(model.ErrNotFound, "unknown source")
	}
	if policy == nil {
		return updates, nil
	}
	matched := make([]bool, len(policy.IncludePaths))
	for _, s := range sources {
		if id != "" && id != s.SourceID {
			continue
		}
		cp := *policy
		if len(matched) != 0 {
			cp.IncludePaths = nil
			for i, dir := range policy.IncludePaths {
				if strings.TrimSpace(dir) == "" || !filepath.IsAbs(dir) || !platform.PathUnderRoot(dir, s.NativeRoot, s.FilesystemIdentity.CaseSensitive) {
					continue
				}
				matched[i] = true
				cp.IncludePaths = append(cp.IncludePaths, filepath.Clean(dir))
			}
			if len(cp.IncludePaths) == 0 {
				continue
			}
		} else if id == "" {
			if !s.ContentPolicy.Enabled && (!cp.Enabled || len(s.ContentPolicy.IncludePaths) == 0) {
				continue
			}
			cp.IncludePaths = slices.Clone(s.ContentPolicy.IncludePaths)
			cp.ExcludePaths = slices.Clone(s.ContentPolicy.ExcludePaths)
			cp.ExcludeGlobs = slices.Clone(s.ContentPolicy.ExcludeGlobs)
			cp.ExplicitEncoding = s.ContentPolicy.ExplicitEncoding
		}
		updates[s.SourceID] = cp
	}
	if slices.Contains(matched, false) {
		return nil, model.NewError(model.ErrInvalidQuery, "choose content folders inside a configured source")
	}
	if policy.Enabled && len(updates) == 0 {
		return nil, model.NewError(model.ErrContentNotConfigured, "choose a content folder first")
	}
	return updates, nil
}
