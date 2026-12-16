package seekfs

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// SeekFS 1.12 orders filenames alphabetically. Its sort:relevance is
// for content only. Look up the name prefix when a normal result set
// overflows instead of downloading every substring hit on each keystroke.
const nameWindow = 64

type nameRanking struct {
	literals []string
	clauses  [][]string
	probes   []nameProbe
}

type nameProbe struct{ prefix, anchor, stem string }

func rankNames(q model.QueryAST) nameRanking {
	var r nameRanking
	for _, word := range slices.Concat(q.Terms, q.Phrases) {
		r.clauses = append(r.clauses, []string{strings.ToLower(word)})
	}
	for _, group := range q.OrGroups {
		var clause []string
		for _, alt := range group {
			clause = append(clause, strings.ToLower(alt))
		}
		r.clauses = append(r.clauses, clause)
	}
	if len(r.clauses) == 1 {
		r.literals = r.clauses[0]
	} else if literal := query.LiteralName(q); literal != "" {
		r.literals = []string{strings.ToLower(literal)}
	}
	for _, literal := range r.literals {
		// Only strengthen plain names. Avoid request amplification for
		// arbitrarily long OR expressions or operator-like strings.
		if len(r.probes) >= 4 || literal == "" || strings.ContainsAny(literal, "\x00\r\n|\"\\/:*?") {
			continue
		}
		build := func(operator, prefix string) string {
			s, err := serviceQuery(model.QueryAST{Phrases: []string{prefix}, Filters: q.Filters}, false, "")
			if err != nil {
				return ""
			}
			// Keep our operator outside the quoted literal. Symbols
			// typed by a user must stay inside the quotes.
			return operator + s
		}
		if anchor := build("^", literal); anchor != "" {
			r.probes = append(r.probes, nameProbe{literal, anchor, build("^^", literal+".")})
		}
	}
	return r
}

// Keep the root, filters, deadline and access checks of the original
// request. A service cursor counts candidates, not the visible results
// in the launcher. Follow it past exclusions even on the first screen.
func (r nameRanking) promote(ctx context.Context, ep endpoint, in request, end, left int, accept func(serviceRow, int) bool) {
	in.Fuzzy, in.MatchPath = false, false
	// Finish each ranking window before returning it. A partial window
	// could reorder the last few rows on the next scroll.
	const maxProbe = 500 / nameWindow * nameWindow
	limit := min(maxProbe, nameWindow*(1+end/nameWindow))
	fetch := func(query, cursor string) response {
		if query == "" || ctx.Err() != nil || left <= 0 {
			return response{}
		}
		in.Query, in.Cursor, in.Limit = query, cursor, min(left, limit)
		if deadline, ok := ctx.Deadline(); ok {
			in.ClientTimeoutMS = max(1, int(time.Until(deadline).Milliseconds()))
			in.BudgetMS = in.ClientTimeoutMS
		}
		res, err := ep.call(ctx, in)
		if err != nil || res.CursorRestarted || res.BudgetExceeded {
			return response{}
		}
		left -= len(res.Rows)
		return res
	}
	walk := func(query string, res response, prefix string, stem bool) {
		visible, offset, last := 0, 0, ""
		for len(res.Rows) > 0 && ctx.Err() == nil {
			for i, row := range res.Rows {
				name := strings.ToLower(filepath.Base(row.Path))
				if !strings.HasPrefix(name, prefix) || stem && (row.IsDir || strings.TrimSuffix(name, filepath.Ext(name)) != prefix) {
					continue
				}
				if accept(row, (offset+i)/nameWindow) {
					visible++
				}
			}
			if visible > end || res.NextCursor == "" || res.NextCursor == last {
				return
			}
			offset += len(res.Rows)
			last = res.NextCursor
			res = fetch(query, last)
		}
	}
	for _, p := range r.probes {
		res := fetch(p.anchor, "")
		// "report--..." sorts before "report.pdf". If the first
		// prefix window stops before or inside the dot range, also
		// ask for the latter. Always check the same boundary, even
		// when a later request asks for a larger page.
		if len(res.Rows) > nameWindow || len(res.Rows) == nameWindow && res.NextCursor != "" {
			last := strings.ToLower(filepath.Base(res.Rows[nameWindow-1].Path))
			if last < p.prefix+"." || strings.HasPrefix(last, p.prefix+".") {
				walk(p.stem, fetch(p.stem, ""), p.prefix, true)
			}
		}
		walk(p.anchor, res, p.prefix, false)
	}
}

func (r nameRanking) score(it *model.SearchItem, window, prefixWindow int) {
	name := strings.ToLower(it.DisplayName)
	var tier float64
	pos, literal := -1, ""
	for _, alt := range r.literals {
		i := strings.Index(name, alt)
		var score float64
		switch {
		case name == alt:
			score = 100
		case i == 0 && it.Kind == model.ItemKindFile && strings.TrimSuffix(name, filepath.Ext(name)) == alt:
			score = 90
		case i == 0:
			score = 75
		case i > 0:
			score = 55
		}
		if score > tier {
			tier, pos, literal = score, i, alt
		}
	}
	if tier == 0 {
		tier = 35
		for _, group := range r.clauses {
			if !slices.ContainsFunc(group, func(w string) bool { return strings.Contains(name, w) }) {
				tier = 10
				path := strings.ToLower(it.DisplayPath)
				if slices.ContainsFunc(group, func(w string) bool { return strings.Contains(path, w) }) {
					it.MatchInfo.MatchedField = "path"
				}
				break
			}
		}
	}
	// Shorter, earlier matches win ties within a window. Further prefix
	// windows stay inside the same tier but cannot displace previously
	// shown rows, even with a change of page size.
	bonus := 8/(1+float64(utf8.RuneCountInString(name))) + 1/(1+float64(max(0, pos)))
	k := float64(prefixWindow)
	score := tier - 6 + (6+bonus/(k+1))/(1+k)
	if window > 0 {
		score = 1 / (float64(window) + 1 - score/110)
	}
	it.MatchInfo.Score = score
	if pos >= 0 {
		start := utf8.RuneCountInString(name[:pos])
		it.MatchInfo.NameHighlights = []model.TextRange{{Start: start, End: start + utf8.RuneCountInString(literal)}}
	}
}
