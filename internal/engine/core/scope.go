package core

import (
	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/engine/shared"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

type ContentEffectiveMatch = shared.ContentEffectiveMatch

func EffectiveNameMembership(p string, s []model.Source, exclude, protected []string) []string {
	return shared.EffectiveNameMembership(p, s, exclude, protected)
}
func EffectiveContentScope(p string, s []model.Source, exclude, protected []string) ContentEffectiveMatch {
	return shared.EffectiveContentScope(p, s, exclude, protected)
}
func DetectContentProfileConflict(c model.Source, s []model.Source) error {
	return shared.DetectContentProfileConflict(c, s)
}
func ComputeContentProfileHash(cp model.ContentPolicy) string {
	return shared.ComputeContentProfileHash(cp)
}
func matchesAnyExclude(p, root string, paths, globs []string, cs bool) bool {
	return shared.MatchesAnyExclude(p, root, paths, globs, cs)
}
func matchesAnyGlob(p, root string, globs []string, cs bool) bool {
	return shared.MatchesAnyGlob(p, root, globs, cs)
}

// A global epoch fences queries and cursors. A source-specific rebuild only
// invalidates documents older than that source's own activation epoch.
func documentCurrent(doc *model.ContentDocument, match ContentEffectiveMatch, epoch uint64) bool {
	return match.Eligible && doc.SourceIncarnation == match.Source.Incarnation &&
		doc.ProfileHash == match.ProfileHash && doc.ContentEpoch >= match.Source.ContentEpoch && doc.ContentEpoch <= epoch
}

// Content-only sources need a private list of candidates for extraction,
// watches and restart reconciliation. Never expose those memberships via
// EffectiveNameMembership, which is also used for the public search page.
func indexMembership(p string, sources []model.Source, names, content, protected []string) []string {
	out := EffectiveNameMembership(p, sources, names, protected)
	for _, s := range sources {
		if s.NamePolicy.Enabled || !s.ContentPolicy.Enabled || !backingPath(p, s, content) {
			continue
		}
		for _, dir := range protected {
			if platform.PathUnderRoot(p, dir, platform.DefaultCaseSensitive()) {
				return nil
			}
		}
		cs := s.FilesystemIdentity.CaseSensitive
		if platform.IsVirtualOrExcludedMount(p) || matchesAnyGlob(p, s.NativeRoot, names, cs) {
			return nil
		}
		if !matchesAnyExclude(p, s.NativeRoot, s.NamePolicy.ExcludePaths, s.NamePolicy.ExcludeGlobs, cs) {
			out = append(out, s.SourceID)
		}
	}
	return out
}

func backingPath(p string, s model.Source, global []string) bool {
	cs := s.FilesystemIdentity.CaseSensitive
	cp := s.ContentPolicy
	if !cp.Enabled || !platform.PathUnderRoot(p, s.NativeRoot, cs) {
		return false
	}
	allowed := len(cp.IncludePaths) == 0
	for _, root := range cp.IncludePaths {
		// Keep the ancestors of a selected subdirectory so a later mkdir
		// or move into that subtree is observable.
		if platform.PathUnderRoot(root, s.NativeRoot, cs) && (platform.PathUnderRoot(p, root, cs) || platform.PathUnderRoot(root, p, cs)) {
			allowed = true
			break
		}
	}
	return allowed && !matchesAnyExclude(p, s.NativeRoot, cp.ExcludePaths, cp.ExcludeGlobs, cs) && !matchesAnyGlob(p, s.NativeRoot, global, cs)
}

func (e *Engine) searchSourcesLocked() []model.Source {
	out := make([]model.Source, 0, len(e.sources))
	for _, s := range e.sources {
		if s.status.State != model.SourceStatePaused {
			out = append(out, s.source)
		}
	}
	return out
}
