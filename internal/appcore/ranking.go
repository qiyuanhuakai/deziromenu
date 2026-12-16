package appcore

import (
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// Text match tier base scores (Spec APP-004, QRY-004).
// Gaps between major tiers (>= 100) are strictly larger than the maximum combined
// pin + usage boost (75), guaranteeing history NEVER overpowers a clearly stronger
// exact/prefix name match!
const (
	tierExactName    = 1000.0
	tierPrefixName   = 800.0
	tierAliasExact   = 700.0
	tierAliasPrefix  = 620.0
	tierSubstring    = 500.0
	tierPinyinExact  = 420.0
	tierPinyinPrefix = 360.0
	tierPinyinSubstr = 300.0
	tierFuzzy        = 180.0

	maxPinBoost   = 40.0
	maxUsageBoost = 35.0
)

// SearchApps evaluates visible catalog apps against ast using the Spec APP-004 & QRY-004 ranking ladder:
// exact name > prefix > alias > substring > precomputed Pinyin (full/initials) > bounded fuzzy,
// then pin/frequency/recency boost capped below tier gaps, with stable tie-breakers.
func (c *AppCatalog) SearchApps(ast model.QueryAST, stats map[string]model.RankingStat, sortOrder model.SortOrder) []model.SearchItem {
	c.ensureIndex()

	// Collect all required query clauses (AND across terms/phrases, OR within each OrGroup).
	clauses := buildAppQueryClauses(ast)
	if len(clauses) == 0 {
		return nil
	}

	type scoredApp struct {
		item  model.SearchItem
		order int
		score float64
	}
	var matched []scoredApp
	literal := strings.ToLower(query.LiteralName(ast))

	for _, ia := range c.indexedCache {
		if ia.override.Hidden {
			continue
		}

		totalTier := 0.0
		var bestHighlights []model.TextRange
		matchedField := ""
		allMatched := true

		for _, clause := range clauses {
			clauseScore := -1.0
			var clauseHL []model.TextRange
			clauseField := ""

			for _, alt := range clause {
				sc, field, hl := matchSingleAppTerm(ia, alt)
				if sc > clauseScore {
					clauseScore = sc
					clauseField = field
					clauseHL = hl
				}
			}
			if clauseScore < 0 {
				allMatched = false
				break
			}
			totalTier += clauseScore
			if matchedField == "" {
				matchedField = clauseField
			}
			bestHighlights = append(bestHighlights, clauseHL...)
		}
		if !allMatched {
			continue
		}

		avgTier := totalTier / float64(len(clauses))
		// SearchItem.DisplayName may be the user alias. A multi-word
		// literal bonus belongs to the real catalog name only.
		if literal != "" && len(clauses) > 1 {
			switch {
			case ia.nameLower == literal:
				avgTier = tierExactName
			case strings.HasPrefix(ia.nameLower, literal):
				avgTier = tierPrefixName
			default:
				avgTier = min(avgTier, tierAliasExact)
			}
		}
		boost := computeBoundedUsageBoost(ia.entry.AppID, ia.override.Pinned, stats)
		finalScore := avgTier + boost

		mi := model.MatchInfo{
			Score:          finalScore,
			MatchedField:   matchedField,
			NameHighlights: mergeTextRanges(bestHighlights),
		}
		item := appEntryToSearchItem(ia.entry, ia.override, mi)
		matched = append(matched, scoredApp{
			item:  item,
			order: ia.override.Order,
			score: finalScore,
		})
	}

	sort.SliceStable(matched, func(i, j int) bool {
		switch sortOrder {
		case model.SortNameAsc:
			li := strings.ToLower(matched[i].item.DisplayName)
			lj := strings.ToLower(matched[j].item.DisplayName)
			if li != lj {
				return li < lj
			}
		case model.SortNameDesc:
			li := strings.ToLower(matched[i].item.DisplayName)
			lj := strings.ToLower(matched[j].item.DisplayName)
			if li != lj {
				return li > lj
			}
		default:
			if matched[i].score != matched[j].score {
				return matched[i].score > matched[j].score
			}
			if matched[i].order != matched[j].order {
				return matched[i].order < matched[j].order
			}
			li := strings.ToLower(matched[i].item.DisplayName)
			lj := strings.ToLower(matched[j].item.DisplayName)
			if li != lj {
				return li < lj
			}
		}
		return matched[i].item.ResultID < matched[j].item.ResultID
	})

	out := make([]model.SearchItem, len(matched))
	for i, m := range matched {
		out[i] = m.item
	}
	return out
}

func buildAppQueryClauses(ast model.QueryAST) [][]string {
	var clauses [][]string
	for _, t := range ast.Terms {
		if s := strings.ToLower(strings.TrimSpace(t)); s != "" {
			clauses = append(clauses, []string{s})
		}
	}
	for _, p := range ast.Phrases {
		if s := strings.ToLower(strings.TrimSpace(p)); s != "" {
			clauses = append(clauses, []string{s})
		}
	}
	for _, g := range ast.OrGroups {
		var alts []string
		for _, t := range g {
			if s := strings.ToLower(strings.TrimSpace(t)); s != "" {
				alts = append(alts, s)
			}
		}
		if len(alts) > 0 {
			clauses = append(clauses, alts)
		}
	}
	return clauses
}

func matchSingleAppTerm(ia indexedApp, term string) (float64, string, []model.TextRange) {
	// 1. Exact display name match
	if ia.nameLower == term {
		return tierExactName, "name", []model.TextRange{{Start: 0, End: utf8.RuneCountInString(ia.entry.DisplayName)}}
	}
	// 2. Prefix display name match
	if strings.HasPrefix(ia.nameLower, term) {
		return tierPrefixName, "name", []model.TextRange{{Start: 0, End: utf8.RuneCountInString(term)}}
	}
	// 3. Alias exact or prefix match
	aliasPrefix := false
	for _, al := range ia.aliasesLower {
		if al == term {
			return tierAliasExact, "alias", nil
		}
		aliasPrefix = aliasPrefix || strings.HasPrefix(al, term)
	}
	if aliasPrefix {
		return tierAliasPrefix, "alias", nil
	}
	// 4. Display name substring match
	if idx := strings.Index(ia.nameLower, term); idx >= 0 {
		startRune := utf8.RuneCountInString(ia.nameLower[:idx])
		endRune := startRune + utf8.RuneCountInString(term)
		return tierSubstring, "name", []model.TextRange{{Start: startRune, End: endRune}}
	}
	// Alias / keyword substring match
	for _, al := range ia.aliasesLower {
		if strings.Contains(al, term) {
			return tierSubstring - 15, "alias", nil
		}
	}
	for _, kw := range ia.keywordsLow {
		if kw == term {
			return tierSubstring - 20, "keyword", nil
		}
		if strings.Contains(kw, term) {
			return tierSubstring - 35, "keyword", nil
		}
	}

	// 5. Precomputed Pinyin (full + initials) — ASCII letters only
	if isASCIIAlphaNum(term) {
		if sc := matchPinyinIndex(ia.namePinyin, term); sc > 0 {
			return sc, "pinyin", nil
		}
		for _, ap := range ia.aliasPinyins {
			if sc := matchPinyinIndex(ap, term); sc > 0 {
				return sc - 10, "alias_pinyin", nil
			}
		}
	}

	// 6. Bounded fuzzy subsequence match on display name (require >= 2 runes & bounded gap)
	if score, ranges, ok := boundedFuzzyMatch(ia.nameLower, term); ok {
		return tierFuzzy + score, "fuzzy", ranges
	}

	return -1, "", nil
}

func matchPinyinIndex(py pinyinIndex, term string) float64 {
	if py.full == "" && py.initials == "" {
		return 0
	}
	if py.full == term || py.initials == term {
		return tierPinyinExact
	}
	if strings.HasPrefix(py.initials, term) || strings.HasPrefix(py.full, term) {
		return tierPinyinPrefix
	}
	if len(term) >= 2 && (strings.Contains(py.initials, term) || strings.Contains(py.full, term)) {
		return tierPinyinSubstr
	}
	return 0
}

// boundedFuzzyMatch checks ordered rune subsequence matching with strict density bounds
// so short queries do not match arbitrary unrelated app names (Spec APP-004).
func boundedFuzzyMatch(haystack, needle string) (float64, []model.TextRange, bool) {
	hRunes := []rune(haystack)
	nRunes := []rune(needle)
	if len(nRunes) < 2 || len(nRunes) > len(hRunes) {
		return 0, nil, false
	}

	positions := make([]int, 0, len(nRunes))
	hi := 0
	for _, nr := range nRunes {
		found := false
		for hi < len(hRunes) {
			if hRunes[hi] == nr {
				positions = append(positions, hi)
				hi++
				found = true
				break
			}
			hi++
		}
		if !found {
			return 0, nil, false
		}
	}

	span := positions[len(positions)-1] - positions[0] + 1
	// Reject overly sparse subsequence matches (span > 2.5 * needle length + 2).
	if span > len(nRunes)*2+len(nRunes)/2+2 {
		return 0, nil, false
	}
	density := float64(len(nRunes)) / float64(span) // (0, 1]
	ranges := make([]model.TextRange, len(positions))
	for i, pos := range positions {
		ranges[i] = model.TextRange{Start: pos, End: pos + 1}
	}
	return density * 30.0, mergeTextRanges(ranges), true
}

func computeBoundedUsageBoost(appID string, pinned bool, stats map[string]model.RankingStat) float64 {
	boost := 0.0
	if pinned {
		boost += maxPinBoost
	}
	if stats != nil {
		if st, ok := stats["app:"+appID]; ok && st.DecayedScore > 0 {
			// Smooth log saturation: approaches maxUsageBoost (35) without ever exceeding it.
			boost += maxUsageBoost * (1.0 - math.Exp(-st.DecayedScore/6.0))
		}
	}
	return boost
}

func isASCIIAlphaNum(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')) {
			return false
		}
	}
	return true
}

func mergeTextRanges(in []model.TextRange) []model.TextRange {
	if len(in) <= 1 {
		return in
	}
	cp := append([]model.TextRange(nil), in...)
	sort.Slice(cp, func(i, j int) bool {
		if cp[i].Start != cp[j].Start {
			return cp[i].Start < cp[j].Start
		}
		return cp[i].End < cp[j].End
	})
	out := []model.TextRange{cp[0]}
	for _, r := range cp[1:] {
		last := &out[len(out)-1]
		if r.Start <= last.End {
			if r.End > last.End {
				last.End = r.End
			}
		} else {
			out = append(out, r)
		}
	}
	return out
}

// FoldDuplicateAppShortcuts implements Spec QRY-004 duplicate app/shortcut folding in ScopeAll:
// when a file result in "all" scope points to the exact EntryPath or ExecutablePath of an app
// already present in appItems, fold the file entry onto the app row (FoldedFileRef + file actions)
// instead of showing a duplicate row. ScopeFiles is NEVER folded.
func FoldDuplicateAppShortcuts(appItems []model.SearchItem, fileItems []model.SearchItem, catalog *AppCatalog) ([]model.SearchItem, []model.SearchItem) {
	if len(appItems) == 0 || len(fileItems) == 0 || catalog == nil {
		return appItems, fileItems
	}

	pathToAppIdx := make(map[string]int, len(appItems)*2)
	appsOut := append([]model.SearchItem(nil), appItems...)

	for i, item := range appsOut {
		ent, _, ok := catalog.Get(item.AppID)
		if !ok {
			continue
		}
		if ent.EntryPath != "" && !strings.HasPrefix(strings.ToLower(ent.EntryPath), "shell:") {
			pathToAppIdx[normalizePathKey(ent.EntryPath)] = i
		}
		if ent.ExecutablePath != "" {
			pathToAppIdx[normalizePathKey(ent.ExecutablePath)] = i
		}
	}

	if len(pathToAppIdx) == 0 {
		return appsOut, fileItems
	}

	filesOut := make([]model.SearchItem, 0, len(fileItems))
	for _, f := range fileItems {
		p := f.NativePath
		if p == "" && f.TargetRef.FileRef != nil {
			p = f.TargetRef.FileRef.CurrentNativePath
		}
		if p == "" {
			filesOut = append(filesOut, f)
			continue
		}
		if appIdx, dup := pathToAppIdx[normalizePathKey(p)]; dup {
			// Fold onto the matching app row while preserving the underlying FileRef and file actions.
			if f.TargetRef.FileRef != nil && appsOut[appIdx].FoldedFileRef == nil {
				fr := *f.TargetRef.FileRef
				appsOut[appIdx].FoldedFileRef = &fr
			}
			if appsOut[appIdx].NativePath == "" {
				appsOut[appIdx].NativePath = p
			}
			appsOut[appIdx].AvailableActions = ensureActionKinds(appsOut[appIdx].AvailableActions,
				model.ActionReveal, model.ActionCopyPath)
			continue
		}
		filesOut = append(filesOut, f)
	}
	return appsOut, filesOut
}

func ensureActionKinds(existing []model.ActionKind, extras ...model.ActionKind) []model.ActionKind {
	seen := make(map[model.ActionKind]bool, len(existing))
	out := append([]model.ActionKind(nil), existing...)
	for _, a := range existing {
		seen[a] = true
	}
	for _, e := range extras {
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	return out
}
