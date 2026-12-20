package shared

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/engine/platform"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// EffectiveNameMembership computes which enabled sources cover nativePath for filename indexing.
// Rules (Spec IDX-001, AC-IDX-06):
//  1. For each enabled source: included if path is under source.NativeRoot AND NOT excluded by source.NamePolicy.
//  2. Union across all enabled sources (so an explicit child source can re-include a subdir excluded by a parent source).
//  3. Subtract global name exclusions (global exclusions ALWAYS win).
//  4. Always exclude engine's own index/state directories and Linux virtual mounts.
func EffectiveNameMembership(
	nativePath string,
	sources []model.Source,
	globalNameExcludeGlobs []string,
	protectedPaths []string,
) []string {
	if nativePath == "" || platform.IsVirtualOrExcludedMount(nativePath) {
		return nil
	}
	return EffectiveNameMembershipForLocalPath(nativePath, sources, globalNameExcludeGlobs, protectedPaths)
}

// EffectiveNameMembershipForLocalPath omits mount probes. Callers must validate the mount first.
func EffectiveNameMembershipForLocalPath(
	nativePath string,
	sources []model.Source,
	globalNameExcludeGlobs []string,
	protectedPaths []string,
) []string {
	if nativePath == "" {
		return nil
	}
	for _, prot := range protectedPaths {
		if prot != "" && platform.PathUnderRoot(nativePath, prot, platform.DefaultCaseSensitive()) {
			return nil
		}
	}

	var matched []string
	for i := range sources {
		src := &sources[i]
		if !src.NamePolicy.Enabled {
			continue
		}
		cs := src.FilesystemIdentity.CaseSensitive
		if !platform.PathUnderRoot(nativePath, src.NativeRoot, cs) {
			continue
		}
		if MatchesAnyExclude(nativePath, src.NativeRoot, src.NamePolicy.ExcludePaths, src.NamePolicy.ExcludeGlobs, cs) {
			continue
		}
		// Global exclusions ALWAYS override union (Spec IDX-001).
		if MatchesAnyGlob(nativePath, src.NativeRoot, globalNameExcludeGlobs, cs) {
			return nil
		}
		matched = append(matched, src.SourceID)
	}
	return matched
}

// ContentEffectiveMatch describes whether a path is eligible for content indexing and which source profile governs it.
type ContentEffectiveMatch struct {
	Eligible    bool
	Source      model.Source
	ProfileHash string
	AllowedRoot string
}

// EffectiveContentScope evaluates whether nativePath falls within the explicit content scope
// and resolves the single effective extraction profile (most-specific enabled root wins; Spec TXT-001, TXT-003).
// NEVER expands into Git worktrees outside configured content roots (AC-TXT-04).
func EffectiveContentScope(
	nativePath string,
	sources []model.Source,
	globalContentExcludeGlobs []string,
	protectedPaths []string,
) ContentEffectiveMatch {
	if nativePath == "" || platform.IsVirtualOrExcludedMount(nativePath) {
		return ContentEffectiveMatch{}
	}
	return EffectiveContentScopeForLocalPath(nativePath, sources, globalContentExcludeGlobs, protectedPaths)
}

// EffectiveContentScopeForLocalPath omits mount probes. Callers must validate the mount first.
func EffectiveContentScopeForLocalPath(
	nativePath string,
	sources []model.Source,
	globalContentExcludeGlobs []string,
	protectedPaths []string,
) ContentEffectiveMatch {
	if nativePath == "" {
		return ContentEffectiveMatch{}
	}
	for _, prot := range protectedPaths {
		if prot != "" && platform.PathUnderRoot(nativePath, prot, platform.DefaultCaseSensitive()) {
			return ContentEffectiveMatch{}
		}
	}

	var best *model.Source
	bestRootLen := -1
	bestRoot := ""

	for i := range sources {
		src := &sources[i]
		if !src.ContentPolicy.Enabled {
			continue
		}
		cs := src.FilesystemIdentity.CaseSensitive
		if !platform.PathUnderRoot(nativePath, src.NativeRoot, cs) {
			continue
		}
		// Explicit include paths (if configured, file MUST fall under one of them — NEVER expand outside!).
		matchedRoot := src.NativeRoot
		if len(src.ContentPolicy.IncludePaths) > 0 {
			inIncluded := false
			longestInc := ""
			for _, inc := range src.ContentPolicy.IncludePaths {
				if inc == "" {
					continue
				}
				// IncludePath must itself reside inside src.NativeRoot (TXT-001).
				if !platform.PathUnderRoot(inc, src.NativeRoot, cs) {
					continue
				}
				if platform.PathUnderRoot(nativePath, inc, cs) {
					inIncluded = true
					if len(inc) > len(longestInc) {
						longestInc = inc
					}
				}
			}
			if !inIncluded {
				continue
			}
			matchedRoot = longestInc
		}

		// Source-level content exclusions.
		if MatchesAnyExclude(nativePath, src.NativeRoot, src.ContentPolicy.ExcludePaths, src.ContentPolicy.ExcludeGlobs, cs) {
			continue
		}

		// Global content exclusions ALWAYS win (Spec TXT-001).
		if MatchesAnyGlob(nativePath, src.NativeRoot, globalContentExcludeGlobs, cs) {
			return ContentEffectiveMatch{}
		}

		// Most-specific enabled root wins for extraction profile (Spec TXT-003).
		if len(matchedRoot) > bestRootLen || len(matchedRoot) == bestRootLen && best != nil && len(src.NativeRoot) > len(best.NativeRoot) {
			best = src
			bestRootLen = len(matchedRoot)
			bestRoot = matchedRoot
		}
	}

	if best == nil {
		return ContentEffectiveMatch{}
	}
	return ContentEffectiveMatch{
		Eligible:    true,
		Source:      *best,
		ProfileHash: ComputeContentProfileHash(best.ContentPolicy),
		AllowedRoot: bestRoot,
	}
}

// DetectContentProfileConflict checks whether a candidate source conflicts with an existing source
// at equal specificity with a different explicit encoding override (Spec TXT-003).
func DetectContentProfileConflict(candidate model.Source, existing []model.Source) error {
	if !candidate.ContentPolicy.Enabled {
		return nil
	}
	cs := candidate.FilesystemIdentity.CaseSensitive
	candKey := platform.CanonicalComparePath(candidate.NativeRoot, cs)
	for _, ex := range existing {
		if ex.SourceID == candidate.SourceID || !ex.ContentPolicy.Enabled {
			continue
		}
		exKey := platform.CanonicalComparePath(ex.NativeRoot, ex.FilesystemIdentity.CaseSensitive)
		if candKey == exKey && candidate.ContentPolicy.ExplicitEncoding != ex.ContentPolicy.ExplicitEncoding {
			return model.NewError(model.ErrConflict,
				fmt.Sprintf("conflicting explicit encoding %q vs %q for overlapping root %q",
					candidate.ContentPolicy.ExplicitEncoding, ex.ContentPolicy.ExplicitEncoding, candidate.NativeRoot))
		}
	}
	return nil
}

// ComputeContentProfileHash fingerprints the effective content extraction parameters so any profile change
// invalidates old extracted documents (Spec TXT-003).
func ComputeContentProfileHash(p model.ContentPolicy) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "enc=%s|fg=%v|pr=%d|pt=%d|cr=%d|ct=%d",
		strings.ToLower(strings.TrimSpace(p.ExplicitEncoding)),
		p.FormatGroups,
		p.MaxPlainRawBytes,
		p.MaxPlainTextBytes,
		p.MaxContainerRawBytes,
		p.MaxContainerTextBytes,
	)
	return hex.EncodeToString(h.Sum(nil)[:12])
}

func MatchesAnyExclude(nativePath, root string, excludePaths, excludeGlobs []string, caseSensitive bool) bool {
	for _, ep := range excludePaths {
		if ep != "" && platform.PathUnderRoot(nativePath, ep, caseSensitive) {
			return true
		}
	}
	return MatchesAnyGlob(nativePath, root, excludeGlobs, caseSensitive)
}

func MatchesAnyGlob(nativePath, root string, globs []string, caseSensitive bool) bool {
	if len(globs) == 0 {
		return false
	}
	rel, err := filepath.Rel(root, nativePath)
	if err != nil {
		rel = nativePath
	}
	slashFull := filepath.ToSlash(nativePath)
	slashRel := filepath.ToSlash(rel)
	if !caseSensitive {
		slashFull = strings.ToLower(slashFull)
		slashRel = strings.ToLower(slashRel)
	}
	for _, g := range globs {
		if g == "" {
			continue
		}
		pat := strings.ReplaceAll(g, `\`, "/")
		if !caseSensitive {
			pat = strings.ToLower(pat)
		}
		if globMatch(pat, slashRel) || globMatch(pat, slashFull) {
			return true
		}
	}
	return false
}

// globMatch supports '*' (single segment), '?' (single char), and '**' (zero or more segments).
func globMatch(pattern, target string) bool {
	// Fast path for common "**/dir/**" or "**/a/b/c/**" patterns (single or multi-segment).
	if strings.HasPrefix(pattern, "**/") && strings.HasSuffix(pattern, "/**") {
		mid := strings.TrimSuffix(strings.TrimPrefix(pattern, "**/"), "/**")
		if mid != "" && !strings.ContainsAny(mid, "*?") {
			// Match complete segments, including at either end, without
			// allocating two slash-padded strings per pattern and path.
			for {
				i := strings.Index(target, mid)
				if i < 0 {
					return false
				}
				end := i + len(mid)
				if (i == 0 || target[i-1] == '/') && (end == len(target) || target[end] == '/') {
					return true
				}
				// Only a slash can start another segment. Keep overlapping
				// occurrences of multi-segment literals.
				next := strings.IndexByte(target[i:], '/')
				if next < 0 {
					return false
				}
				target = target[i+next+1:]
			}
		}
	}
	if !strings.Contains(pattern, "**") {
		if ok, _ := path.Match(pattern, target); ok {
			return true
		}
		// Also match basename for simple patterns without '/'.
		if !strings.Contains(pattern, "/") {
			if ok, _ := path.Match(pattern, path.Base(target)); ok {
				return true
			}
		}
		return false
	}
	pSegs := strings.Split(pattern, "/")
	tSegs := strings.Split(target, "/")
	return matchSegments(pSegs, tSegs)
}

func matchSegments(p, t []string) bool {
	for len(p) > 0 {
		if p[0] == "**" {
			// Skip consecutive **
			for len(p) > 1 && p[1] == "**" {
				p = p[1:]
			}
			if len(p) == 1 {
				return true
			}
			for i := 0; i <= len(t); i++ {
				if matchSegments(p[1:], t[i:]) {
					return true
				}
			}
			return false
		}
		if len(t) == 0 {
			return false
		}
		ok, _ := path.Match(p[0], t[0])
		if !ok {
			return false
		}
		p = p[1:]
		t = t[1:]
	}
	return len(t) == 0
}
