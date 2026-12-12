package extractor

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

type matchHit struct {
	startByte int
	endByte   int
	needleIdx int
	isPhrase  bool
}

type preparedNeedle struct {
	runes    []rune
	isPhrase bool
}

// BuildSnippets generates up to maxSnippets (clamped to [1, MaxSnippetsPerResult=2]) bounded
// Unicode snippets (~160-240 runes each) with accurate [Start, End) rune highlight ranges
// and truthful location metadata (Spec TXT-004):
//   - Plain text (res.HasVerifiedLines == true): populates 1-based LineNumber matching source lines.
//   - PDF/OOXML: NEVER fakes LineNumber (always nil); populates PageNumber (PDF) and/or Section
//     (e.g. "Page 2", "Sheet: Sales", "Slide 3", "Document") when verifiable from res.Sections.
//   - HTML: NEVER fakes LineNumber (always nil).
func BuildSnippets(res *ExtractResult, terms, phrases []string, maxSnippets int) []Snippet {
	if res == nil || len(res.Text) == 0 {
		return nil
	}
	if maxSnippets <= 0 || maxSnippets > MaxSnippetsPerResult {
		maxSnippets = MaxSnippetsPerResult
	}

	needles := prepareNeedles(terms, phrases)
	if len(needles) == 0 {
		// No search terms provided: return a single leading preview snippet if text exists.
		return []Snippet{buildWindowSnippet(res, 0, 0, nil)}
	}

	hits := findAllMatches(res.Text, needles, 256)
	if len(hits) == 0 {
		return nil
	}

	anchors := selectSnippetAnchors(hits, maxSnippets)
	out := make([]Snippet, 0, len(anchors))
	for _, anchor := range anchors {
		out = append(out, buildWindowSnippet(res, anchor.startByte, anchor.endByte, needles))
	}
	return out
}

func prepareNeedles(terms, phrases []string) []preparedNeedle {
	seen := make(map[string]bool, len(terms)+len(phrases))
	var out []preparedNeedle
	add := func(raw string, isPhrase bool) {
		s := strings.TrimSpace(raw)
		if s == "" {
			return
		}
		var lowered []rune
		for _, r := range s {
			lowered = append(lowered, unicode.ToLower(r))
		}
		key := string(lowered)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, preparedNeedle{runes: lowered, isPhrase: isPhrase})
	}
	// Phrases take priority over individual terms.
	for _, p := range phrases {
		add(p, true)
	}
	for _, t := range terms {
		add(t, false)
	}
	return out
}

// findAllMatches scans text rune-by-rune with zero full-document []rune allocation
// and collects up to maxHits case-insensitive matches preserving exact source byte spans.
func findAllMatches(text string, needles []preparedNeedle, maxHits int) []matchHit {
	if len(needles) == 0 || len(text) == 0 {
		return nil
	}
	// Index needles by their first lowercased rune for O(1) rejection at non-matching positions.
	byFirst := make(map[rune][]int, len(needles))
	for i, n := range needles {
		if len(n.runes) > 0 {
			byFirst[n.runes[0]] = append(byFirst[n.runes[0]], i)
		}
	}

	var hits []matchHit
	for byteOff := 0; byteOff < len(text) && len(hits) < maxHits; {
		r, sz := utf8.DecodeRuneInString(text[byteOff:])
		lr := unicode.ToLower(r)
		candidates := byFirst[lr]
		for _, idx := range candidates {
			n := needles[idx]
			if endByte, ok := matchNeedleAt(text, byteOff, n.runes); ok {
				hits = append(hits, matchHit{
					startByte: byteOff,
					endByte:   endByte,
					needleIdx: idx,
					isPhrase:  n.isPhrase,
				})
				if len(hits) >= maxHits {
					break
				}
			}
		}
		byteOff += sz
	}
	return hits
}

func matchNeedleAt(text string, startByte int, needle []rune) (int, bool) {
	pos := startByte
	for _, want := range needle {
		if pos >= len(text) {
			return 0, false
		}
		r, sz := utf8.DecodeRuneInString(text[pos:])
		if unicode.ToLower(r) != want {
			return 0, false
		}
		pos += sz
	}
	return pos, true
}

func selectSnippetAnchors(hits []matchHit, maxSnippets int) []matchHit {
	if len(hits) == 0 {
		return nil
	}
	// Score each hit by how many distinct needles (with bonus for phrases) fall within
	// a ~180-byte neighborhood around it, preferring earlier hits on ties.
	const clusterSpanBytes = 240
	type scoredHit struct {
		hit   matchHit
		score int
	}
	scored := make([]scoredHit, len(hits))
	for i, h := range hits {
		seen := map[int]bool{h.needleIdx: true}
		score := 10
		if h.isPhrase {
			score += 25
		}
		for j := i + 1; j < len(hits); j++ {
			if hits[j].startByte-h.startByte > clusterSpanBytes {
				break
			}
			if !seen[hits[j].needleIdx] {
				seen[hits[j].needleIdx] = true
				score += 15
				if hits[j].isPhrase {
					score += 20
				}
			}
		}
		scored[i] = scoredHit{hit: h, score: score}
	}

	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].hit.startByte < scored[j].hit.startByte
	})

	const minGapBytes = 260
	var chosen []matchHit
	for _, s := range scored {
		overlaps := false
		for _, prev := range chosen {
			diff := s.hit.startByte - prev.startByte
			if diff < 0 {
				diff = -diff
			}
			if diff < minGapBytes {
				overlaps = true
				break
			}
		}
		if overlaps {
			continue
		}
		chosen = append(chosen, s.hit)
		if len(chosen) >= maxSnippets {
			break
		}
	}

	// Present snippets in document order.
	sort.Slice(chosen, func(i, j int) bool {
		return chosen[i].startByte < chosen[j].startByte
	})
	return chosen
}

func buildWindowSnippet(res *ExtractResult, matchStartByte, matchEndByte int, needles []preparedNeedle) Snippet {
	text := res.Text
	if matchStartByte < 0 {
		matchStartByte = 0
	}
	if matchStartByte > len(text) {
		matchStartByte = len(text)
	}
	if matchEndByte < matchStartByte {
		matchEndByte = matchStartByte
	}
	if matchEndByte > len(text) {
		matchEndByte = len(text)
	}

	// Snap to valid UTF-8 rune boundaries.
	for matchStartByte > 0 && !utf8.RuneStart(text[matchStartByte]) {
		matchStartByte--
	}
	for matchEndByte < len(text) && !utf8.RuneStart(text[matchEndByte]) {
		matchEndByte++
	}

	const targetRunes = 200 // Right in the middle of Spec TXT-004's 160-240 rune target
	const maxRunes = DefaultSnippetMaxRunes
	const leadContextRunes = 70

	// Walk back up to leadContextRunes runes from matchStartByte.
	winStart := stepBackRunes(text, matchStartByte, leadContextRunes)
	trimmedLeft := winStart > 0
	if trimmedLeft {
		winStart = snapForwardToWordBoundary(text, winStart, matchStartByte, 16)
	}

	// Walk forward from winStart to fill targetRunes (up to maxRunes).
	matchRunes := utf8.RuneCountInString(text[matchStartByte:matchEndByte])
	wantRunes := targetRunes
	if matchRunes+40 > wantRunes {
		wantRunes = matchRunes + 40
	}
	if wantRunes > maxRunes {
		wantRunes = maxRunes
	}
	winEnd := stepForwardRunes(text, winStart, wantRunes)
	if winEnd < matchEndByte {
		// Always include the full match up to maxRunes from winStart.
		winEnd = stepForwardRunes(text, winStart, maxRunes)
	}
	trimmedRight := winEnd < len(text)
	if trimmedRight {
		winEnd = snapBackwardToWordBoundary(text, winEnd, matchEndByte, 16)
	}

	// If window ended short of targetRunes because we hit EOF, extend backwards if possible.
	if !trimmedRight && trimmedLeft {
		curRunes := utf8.RuneCountInString(text[winStart:winEnd])
		if curRunes < DefaultSnippetMinRunes {
			extra := DefaultSnippetMinRunes - curRunes
			winStart = stepBackRunes(text, winStart, extra)
			trimmedLeft = winStart > 0
			if trimmedLeft {
				winStart = snapForwardToWordBoundary(text, winStart, matchStartByte, 12)
			}
		}
	}

	// Normalize whitespace inside the extracted window while keeping clean display formatting.
	rawWin := text[winStart:winEnd]
	cleaned := normalizeSnippetWhitespace(rawWin)

	// Add ellipsis only when text was actually trimmed on that side, staying within maxRunes.
	prefix := ""
	suffix := ""
	if trimmedLeft {
		prefix = "…"
	}
	if trimmedRight {
		suffix = "…"
	}

	// Ensure final rune count respects maxRunes (240) including ellipses.
	budget := maxRunes - utf8.RuneCountInString(prefix) - utf8.RuneCountInString(suffix)
	if utf8.RuneCountInString(cleaned) > budget {
		cleaned = truncateRunes(cleaned, budget)
		if suffix == "" {
			suffix = "…"
			trimmedRight = true
		}
	}

	finalText := prefix + cleaned + suffix
	highlights := computeRuneHighlights(finalText, needles)

	sn := Snippet{
		Text:       finalText,
		Highlights: highlights,
		Truncated:  trimmedLeft || trimmedRight || res.Truncated,
	}

	// Populate truthful location metadata per Spec TXT-004.
	if res.HasVerifiedLines {
		lineNum := 1 + strings.Count(text[:matchStartByte], "\n")
		sn.LineNumber = &lineNum
	} else if sec, ok := findSectionForByte(res.Sections, matchStartByte); ok {
		sn.Section = sec.Label
		if sec.Page > 0 {
			p := sec.Page
			sn.PageNumber = &p
		}
	}

	return sn
}

func stepBackRunes(s string, fromByte, count int) int {
	pos := fromByte
	for i := 0; i < count && pos > 0; i++ {
		_, sz := utf8.DecodeLastRuneInString(s[:pos])
		if sz <= 0 {
			break
		}
		pos -= sz
	}
	return pos
}

func stepForwardRunes(s string, fromByte, count int) int {
	pos := fromByte
	for i := 0; i < count && pos < len(s); i++ {
		_, sz := utf8.DecodeRuneInString(s[pos:])
		if sz <= 0 {
			break
		}
		pos += sz
	}
	return pos
}

func snapForwardToWordBoundary(s string, pos, limit, maxScanRunes int) int {
	cur := pos
	for i := 0; i < maxScanRunes && cur < limit; i++ {
		r, sz := utf8.DecodeRuneInString(s[cur:])
		if unicode.IsSpace(r) {
			next := cur + sz
			for next < limit {
				r2, sz2 := utf8.DecodeRuneInString(s[next:])
				if !unicode.IsSpace(r2) {
					return next
				}
				next += sz2
			}
			return pos
		}
		cur += sz
	}
	return pos
}

func snapBackwardToWordBoundary(s string, pos, floor, maxScanRunes int) int {
	cur := pos
	for i := 0; i < maxScanRunes && cur > floor; i++ {
		r, sz := utf8.DecodeLastRuneInString(s[:cur])
		if unicode.IsSpace(r) {
			trimmed := cur - sz
			for trimmed > floor {
				r2, sz2 := utf8.DecodeLastRuneInString(s[:trimmed])
				if !unicode.IsSpace(r2) {
					return trimmed
				}
				trimmed -= sz2
			}
			return pos
		}
		cur -= sz
	}
	return pos
}

func normalizeSnippetWhitespace(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	inSpace := false
	for _, r := range s {
		if r == '\r' || r == '\n' || r == '\t' || r == '\f' || r == '\v' {
			if !inSpace && sb.Len() > 0 {
				sb.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		if r == ' ' {
			if !inSpace && sb.Len() > 0 {
				sb.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		sb.WriteRune(r)
		inSpace = false
	}
	return strings.TrimSpace(sb.String())
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	pos := 0
	count := 0
	for pos < len(s) && count < maxRunes {
		_, sz := utf8.DecodeRuneInString(s[pos:])
		pos += sz
		count++
	}
	return s[:pos]
}

func computeRuneHighlights(snippetText string, needles []preparedNeedle) []TextRange {
	if len(needles) == 0 || snippetText == "" {
		return nil
	}
	runes := []rune(snippetText)
	lower := make([]rune, len(runes))
	for i, r := range runes {
		lower[i] = unicode.ToLower(r)
	}

	var ranges []TextRange
	for _, n := range needles {
		nLen := len(n.runes)
		if nLen == 0 || nLen > len(lower) {
			continue
		}
		for i := 0; i <= len(lower)-nLen; i++ {
			matched := true
			for j := 0; j < nLen; j++ {
				if lower[i+j] != n.runes[j] {
					matched = false
					break
				}
			}
			if matched {
				ranges = append(ranges, TextRange{Start: i, End: i + nLen})
			}
		}
	}
	if len(ranges) == 0 {
		return nil
	}

	// Sort and merge overlapping highlight spans.
	sort.Slice(ranges, func(i, j int) bool {
		if ranges[i].Start != ranges[j].Start {
			return ranges[i].Start < ranges[j].Start
		}
		return ranges[i].End < ranges[j].End
	})
	merged := make([]TextRange, 0, len(ranges))
	cur := ranges[0]
	for _, r := range ranges[1:] {
		if r.Start <= cur.End {
			if r.End > cur.End {
				cur.End = r.End
			}
			continue
		}
		merged = append(merged, cur)
		cur = r
	}
	merged = append(merged, cur)
	return merged
}

func findSectionForByte(sections []SectionSpan, byteOff int) (SectionSpan, bool) {
	if len(sections) == 0 {
		return SectionSpan{}, false
	}
	for _, s := range sections {
		if byteOff >= s.StartByte && byteOff < s.EndByte {
			return s, true
		}
	}
	// If matchStartByte lands on a trailing newline/separator right after a section, pick nearest preceding section.
	var best SectionSpan
	found := false
	for _, s := range sections {
		if s.StartByte <= byteOff {
			best = s
			found = true
		}
	}
	if found {
		return best, true
	}
	return sections[0], true
}
