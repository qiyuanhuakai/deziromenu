package query

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// ParseOptions configures query parsing context (mainly clock & timezone for relative modified: ranges).
type ParseOptions struct {
	Now      time.Time
	Location *time.Location
}

// Parse parses a DeziroMenu query string into a canonical model.QueryAST (Spec §5 QRY-001..003).
// On syntax or validation errors it returns *model.AppError with exact character offset (rune index).
func Parse(input string) (model.QueryAST, error) {
	return ParseWithOptions(input, ParseOptions{})
}

// ParseWithOptions parses input using explicit reference time/timezone for deterministic modified: resolution.
func ParseWithOptions(input string, opts ParseOptions) (model.QueryAST, error) {
	loc := opts.Location
	if loc == nil {
		loc = time.Local
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now().In(loc)
	} else {
		now = now.In(loc)
	}

	ast := model.QueryAST{Raw: input}
	tokens, err := lex(input)
	if err != nil {
		return ast, err
	}

	// Collect terms/phrases/OR groups and filter clauses.
	type rawExpr struct {
		isPhrase bool
		isOR     bool
		isAND    bool
		text     string
		offset   int
	}
	var exprs []rawExpr

	for _, tok := range tokens {
		if tok.quoted {
			if tok.text != "" {
				exprs = append(exprs, rawExpr{isPhrase: true, text: tok.text, offset: tok.offset})
			}
			continue
		}

		// Handle standalone logical operators.
		if tok.text == "OR" {
			exprs = append(exprs, rawExpr{isOR: true, text: "OR", offset: tok.offset})
			continue
		}
		if tok.text == "AND" {
			exprs = append(exprs, rawExpr{isAND: true, text: "AND", offset: tok.offset})
			continue
		}

		// Check if token is a field:value filter (while disambiguating Windows drive paths & URLs).
		if field, val, valOffset, isFilter := splitFilterToken(tok.text, tok.offset); isFilter {
			if err := applyFilter(&ast.Filters, field, val, tok.offset, valOffset, now, loc); err != nil {
				return ast, err
			}
			continue
		}

		exprs = append(exprs, rawExpr{text: tok.text, offset: tok.offset})
	}

	// Resolve AND / OR sequences among text terms and phrases.
	i := 0
	for i < len(exprs) {
		cur := exprs[i]
		if cur.isAND {
			if i == 0 || i == len(exprs)-1 || exprs[i-1].isAND || exprs[i-1].isOR || exprs[i+1].isAND || exprs[i+1].isOR {
				return ast, model.NewOffsetError(model.ErrInvalidQuery, cur.offset, "unexpected logical operator AND")
			}
			i++
			continue
		}
		if cur.isOR {
			return ast, model.NewOffsetError(model.ErrInvalidQuery, cur.offset, "unexpected logical operator OR")
		}

		// Look ahead for `A OR B (OR C ...)` chains.
		if i+2 < len(exprs) && exprs[i+1].isOR {
			group := []string{cur.text}
			j := i + 1
			for j < len(exprs) && exprs[j].isOR {
				if j+1 >= len(exprs) || exprs[j+1].isOR || exprs[j+1].isAND {
					return ast, model.NewOffsetError(model.ErrInvalidQuery, exprs[j].offset, "OR operator requires a right-hand term")
				}
				group = append(group, exprs[j+1].text)
				j += 2
			}
			ast.OrGroups = append(ast.OrGroups, group)
			i = j
			continue
		}

		if cur.isPhrase {
			ast.Phrases = append(ast.Phrases, cur.text)
		} else {
			ast.Terms = append(ast.Terms, cur.text)
		}
		i++
	}

	return ast, nil
}

type lexToken struct {
	text   string
	quoted bool
	offset int // rune offset in original input
}

// lex splits input into whitespace-delimited tokens, supporting quoted phrases and filter:"quoted value".
func lex(input string) ([]lexToken, error) {
	var tokens []lexToken
	runes := []rune(input)
	n := len(runes)
	i := 0

	for i < n {
		for i < n && unicode.IsSpace(runes[i]) {
			i++
		}
		if i >= n {
			break
		}

		start := i
		if runes[i] == '"' {
			// Standalone quoted phrase.
			i++
			var sb strings.Builder
			closed := false
			for i < n {
				if runes[i] == '\\' && i+1 < n && (runes[i+1] == '"' || runes[i+1] == '\\') {
					sb.WriteRune(runes[i+1])
					i += 2
					continue
				}
				if runes[i] == '"' {
					closed = true
					i++
					break
				}
				sb.WriteRune(runes[i])
				i++
			}
			if !closed {
				return nil, model.NewOffsetError(model.ErrInvalidQuery, start, "unterminated quoted phrase")
			}
			tokens = append(tokens, lexToken{text: sb.String(), quoted: true, offset: start})
			continue
		}

		// Unquoted token, possibly containing embedded quotes like in:"C:/My Work".
		var sb strings.Builder
		for i < n && !unicode.IsSpace(runes[i]) {
			if runes[i] == '"' {
				quoteStart := i
				i++
				closed := false
				for i < n {
					if runes[i] == '\\' && i+1 < n && runes[i+1] == '"' {
						sb.WriteRune('"')
						i += 2
						continue
					}
					if runes[i] == '"' {
						closed = true
						i++
						break
					}
					sb.WriteRune(runes[i])
					i++
				}
				if !closed {
					return nil, model.NewOffsetError(model.ErrInvalidQuery, quoteStart, "unterminated quote in filter value")
				}
				continue
			}
			sb.WriteRune(runes[i])
			i++
		}
		tokens = append(tokens, lexToken{text: sb.String(), quoted: false, offset: start})
	}
	return tokens, nil
}

// splitFilterToken checks whether tok is a `field:value` filter.
// Explicitly disambiguates Windows drive paths (e.g. C:/Work, D:\Data, C:) and URL schemes (http://, file://).
func splitFilterToken(tok string, tokOffset int) (field, val string, valOffset int, isFilter bool) {
	colon := strings.IndexByte(tok, ':')
	if colon <= 0 {
		return "", "", 0, false
	}

	key := tok[:colon]
	rest := tok[colon+1:]

	// Disambiguate Windows drive letter paths: single ASCII letter + ':' followed by '/', '\', or end-of-token.
	if len(key) == 1 && isASCIILetter(key[0]) {
		if rest == "" || strings.HasPrefix(rest, "/") || strings.HasPrefix(rest, `\`) {
			return "", "", 0, false
		}
	}

	// Disambiguate URLs like https://example.com or file:///path.
	if strings.HasPrefix(rest, "//") {
		return "", "", 0, false
	}

	// Key must be an ASCII identifier ([A-Za-z][A-Za-z0-9_-]*) to be treated as a reserved field attempt.
	// This prevents tokens like "12:30" or "foo/bar:1" from throwing invalid-field errors.
	if !isFieldIdentifier(key) {
		return "", "", 0, false
	}

	keyRunes := utf8.RuneCountInString(key)
	return strings.ToLower(key), rest, tokOffset + keyRunes + 1, true
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isFieldIdentifier(s string) bool {
	if len(s) == 0 || !isASCIILetter(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		c := s[i]
		if !isASCIILetter(c) && (c < '0' || c > '9') && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func applyFilter(f *model.QueryFilters, field, rawVal string, fieldOffset, valOffset int, now time.Time, loc *time.Location) error {
	if rawVal == "" {
		return model.NewOffsetError(model.ErrInvalidQuery, valOffset, fmt.Sprintf("filter %q requires a value", field))
	}

	switch field {
	case "type":
		parts := strings.Split(rawVal, ",")
		curOffset := valOffset
		for _, p := range parts {
			pTrim := strings.TrimSpace(p)
			if pTrim == "" {
				return model.NewOffsetError(model.ErrInvalidQuery, curOffset, "empty type value")
			}
			tg, ok := ParseTypeGroup(pTrim)
			if !ok {
				return model.NewOffsetError(model.ErrInvalidQuery, curOffset, fmt.Sprintf("unknown type group %q", pTrim))
			}
			f.Types = appendUniqueType(f.Types, tg)
			curOffset += utf8.RuneCountInString(p) + 1
		}
		return nil

	case "ext":
		parts := strings.Split(rawVal, ",")
		curOffset := valOffset
		for _, p := range parts {
			ext := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(p), "."))
			if ext == "" {
				return model.NewOffsetError(model.ErrInvalidQuery, curOffset, "empty extension value")
			}
			if strings.ContainsAny(ext, `/\:*?"<>|`) {
				return model.NewOffsetError(model.ErrInvalidQuery, curOffset, fmt.Sprintf("invalid extension %q", p))
			}
			f.Extensions = appendUniqueString(f.Extensions, ext)
			curOffset += utf8.RuneCountInString(p) + 1
		}
		return nil

	case "kind":
		parts := strings.Split(rawVal, ",")
		curOffset := valOffset
		for _, p := range parts {
			switch strings.ToLower(strings.TrimSpace(p)) {
			case "file", "files", "文件":
				f.Kinds = appendUniqueKind(f.Kinds, model.EntryKindFile)
			case "folder", "folders", "dir", "directory", "文件夹", "目录":
				f.Kinds = appendUniqueKind(f.Kinds, model.EntryKindFolder)
			default:
				return model.NewOffsetError(model.ErrInvalidQuery, curOffset, fmt.Sprintf("invalid kind %q (expected file or folder)", p))
			}
			curOffset += utf8.RuneCountInString(p) + 1
		}
		return nil

	case "in":
		cleaned := strings.TrimSpace(rawVal)
		if cleaned == "" {
			return model.NewOffsetError(model.ErrInvalidQuery, valOffset, "empty path for in: filter")
		}
		f.InPaths = appendUniqueString(f.InPaths, cleaned)
		return nil

	case "size":
		sf, err := parseSizeFilter(rawVal, valOffset)
		if err != nil {
			return err
		}
		f.Sizes = append(f.Sizes, sf)
		return nil

	case "modified":
		tf, err := parseModifiedFilter(rawVal, valOffset, now, loc)
		if err != nil {
			return err
		}
		f.Modified = append(f.Modified, tf)
		return nil

	default:
		return model.NewOffsetError(model.ErrInvalidQuery, fieldOffset, fmt.Sprintf("unknown filter field %q", field))
	}
}

func parseSizeFilter(raw string, offset int) (model.SizeFilter, error) {
	sf := model.SizeFilter{RawExpr: raw}

	if idx := strings.Index(raw, ".."); idx >= 0 {
		left := strings.TrimSpace(raw[:idx])
		right := strings.TrimSpace(raw[idx+2:])
		if left == "" && right == "" {
			return sf, model.NewOffsetError(model.ErrInvalidQuery, offset, "empty size range")
		}
		if left != "" {
			v, err := parseByteSize(left, offset)
			if err != nil {
				return sf, err
			}
			sf.MinBytes = &v
		}
		if right != "" {
			v, err := parseByteSize(right, offset+utf8.RuneCountInString(raw[:idx+2]))
			if err != nil {
				return sf, err
			}
			sf.MaxBytes = &v
		}
		if sf.MinBytes != nil && sf.MaxBytes != nil && *sf.MinBytes > *sf.MaxBytes {
			return sf, model.NewOffsetError(model.ErrInvalidQuery, offset, "size range minimum exceeds maximum")
		}
		return sf, nil
	}

	switch {
	case strings.HasPrefix(raw, ">="):
		v, err := parseByteSize(raw[2:], offset+2)
		if err != nil {
			return sf, err
		}
		sf.MinBytes = &v
		return sf, nil
	case strings.HasPrefix(raw, "<="):
		v, err := parseByteSize(raw[2:], offset+2)
		if err != nil {
			return sf, err
		}
		sf.MaxBytes = &v
		return sf, nil
	case strings.HasPrefix(raw, ">"):
		v, err := parseByteSize(raw[1:], offset+1)
		if err != nil {
			return sf, err
		}
		sf.MinBytes = &v
		sf.MinExclusive = true
		return sf, nil
	case strings.HasPrefix(raw, "<"):
		v, err := parseByteSize(raw[1:], offset+1)
		if err != nil {
			return sf, err
		}
		sf.MaxBytes = &v
		sf.MaxExclusive = true
		return sf, nil
	default:
		v, err := parseByteSize(raw, offset)
		if err != nil {
			return sf, err
		}
		sf.MinBytes = &v
		sf.MaxBytes = &v
		return sf, nil
	}
}

func parseByteSize(raw string, offset int) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, model.NewOffsetError(model.ErrInvalidQuery, offset, "missing byte size value")
	}

	i := 0
	dotSeen := false
	for i < len(s) {
		c := s[i]
		if c >= '0' && c <= '9' {
			i++
			continue
		}
		if c == '.' && !dotSeen {
			dotSeen = true
			i++
			continue
		}
		break
	}
	if i == 0 {
		return 0, model.NewOffsetError(model.ErrInvalidQuery, offset, fmt.Sprintf("invalid size number %q", raw))
	}

	numStr := s[:i]
	unit := strings.ToLower(strings.TrimSpace(s[i:]))
	num, err := strconv.ParseFloat(numStr, 64)
	if err != nil || math.IsNaN(num) || math.IsInf(num, 0) || num < 0 {
		return 0, model.NewOffsetError(model.ErrInvalidQuery, offset, fmt.Sprintf("invalid size number %q", raw))
	}

	var mult float64
	switch unit {
	case "", "b":
		mult = 1
	case "k", "kib":
		mult = 1024
	case "kb":
		mult = 1000
	case "m", "mib":
		mult = 1024 * 1024
	case "mb":
		mult = 1000 * 1000
	case "g", "gib":
		mult = 1024 * 1024 * 1024
	case "gb":
		mult = 1000 * 1000 * 1000
	case "t", "tib":
		mult = 1024 * 1024 * 1024 * 1024
	case "tb":
		mult = 1000 * 1000 * 1000 * 1000
	default:
		return 0, model.NewOffsetError(model.ErrInvalidQuery, offset+i, fmt.Sprintf("unknown size unit %q", s[i:]))
	}

	total := math.Round(num * mult)
	if total > float64(math.MaxInt64) {
		return 0, model.NewOffsetError(model.ErrInvalidQuery, offset, "size value overflows int64")
	}
	return int64(total), nil
}

func parseModifiedFilter(raw string, offset int, now time.Time, loc *time.Location) (model.TimeRangeFilter, error) {
	tf := model.TimeRangeFilter{RawExpr: raw}
	lower := strings.ToLower(strings.TrimSpace(raw))

	// Preset keywords in user's local timezone (Spec QRY-003).
	startOfToday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	switch lower {
	case "today", "今天":
		a := startOfToday
		b := startOfToday.AddDate(0, 0, 1)
		tf.After = &a
		tf.Before = &b
		return tf, nil
	case "yesterday", "昨天":
		a := startOfToday.AddDate(0, 0, -1)
		b := startOfToday
		tf.After = &a
		tf.Before = &b
		return tf, nil
	}

	// Range syntax: YYYY-MM-DD..YYYY-MM-DD
	if idx := strings.Index(lower, ".."); idx >= 0 {
		left := strings.TrimSpace(lower[:idx])
		right := strings.TrimSpace(lower[idx+2:])
		if left == "" && right == "" {
			return tf, model.NewOffsetError(model.ErrInvalidQuery, offset, "empty modified date range")
		}
		if left != "" {
			t, err := parseDateBound(left, false, offset, loc)
			if err != nil {
				return tf, err
			}
			tf.After = &t
		}
		if right != "" {
			t, err := parseDateBound(right, true, offset+utf8.RuneCountInString(lower[:idx+2]), loc)
			if err != nil {
				return tf, err
			}
			tf.Before = &t
		}
		if tf.After != nil && tf.Before != nil && !tf.After.Before(*tf.Before) {
			return tf, model.NewOffsetError(model.ErrInvalidQuery, offset, "modified range start is after end")
		}
		return tf, nil
	}

	// Prefix comparisons >YYYY-MM-DD, >=YYYY-MM-DD, <YYYY-MM-DD, <=YYYY-MM-DD
	switch {
	case strings.HasPrefix(lower, ">="):
		t, err := parseDateBound(lower[2:], false, offset+2, loc)
		if err != nil {
			return tf, err
		}
		tf.After = &t
		return tf, nil
	case strings.HasPrefix(lower, ">"):
		t, err := parseDateBound(lower[1:], true, offset+1, loc)
		if err != nil {
			return tf, err
		}
		tf.After = &t
		return tf, nil
	case strings.HasPrefix(lower, "<="):
		t, err := parseDateBound(lower[2:], true, offset+2, loc)
		if err != nil {
			return tf, err
		}
		tf.Before = &t
		return tf, nil
	case strings.HasPrefix(lower, "<"):
		t, err := parseDateBound(lower[1:], false, offset+1, loc)
		if err != nil {
			return tf, err
		}
		tf.Before = &t
		return tf, nil
	}

	// Relative durations: 7d, 24h, 2w, 30m, 3mo, 1y
	if durStart, ok := parseRelativeDuration(lower, now); ok && durStart.Year() >= 1 && durStart.Before(now) {
		tf.After = &durStart
		return tf, nil
	}

	// Single calendar date: matches the whole local day [YYYY-MM-DD 00:00:00, next day 00:00:00)
	if dayStart, err := time.ParseInLocation("2006-01-02", lower, loc); err == nil && dayStart.Year() >= 1 && lower != "9999-12-31" {
		dayEnd := dayStart.AddDate(0, 0, 1)
		tf.After = &dayStart
		tf.Before = &dayEnd
		return tf, nil
	}

	return tf, model.NewOffsetError(model.ErrInvalidQuery, offset, fmt.Sprintf("invalid modified filter %q", raw))
}

// Filters use [after, before). Advance by one whole local day for a
// calendar bound, or by one nanosecond for an exact RFC3339 timestamp.
func parseDateBound(raw string, upperEdge bool, offset int, loc *time.Location) (time.Time, error) {
	t, err := time.ParseInLocation("2006-01-02", raw, loc)
	if err == nil {
		if upperEdge {
			t = t.AddDate(0, 0, 1)
		}
	} else {
		// Operators and preset values have already been case-folded.
		t, err = time.Parse(time.RFC3339Nano, strings.ToUpper(raw))
		if err == nil && upperEdge {
			t = t.Add(time.Nanosecond)
		}
	}
	if err == nil && t.Year() >= 1 && t.Year() <= 9999 {
		if _, err := t.MarshalText(); err == nil {
			return t, nil
		}
	}
	return time.Time{}, model.NewOffsetError(model.ErrInvalidQuery, offset, fmt.Sprintf("invalid date %q (expected YYYY-MM-DD or RFC3339)", raw))
}

func parseRelativeDuration(raw string, now time.Time) (time.Time, bool) {
	if len(raw) < 2 {
		return time.Time{}, false
	}
	// Check multi-char suffix "mo" first.
	if strings.HasSuffix(raw, "mo") {
		n, err := strconv.Atoi(raw[:len(raw)-2])
		if err != nil || n <= 0 || n >= now.Year()*12 {
			return time.Time{}, false
		}
		return now.AddDate(0, -n, 0), true
	}
	unit := raw[len(raw)-1]
	n, err := strconv.Atoi(raw[:len(raw)-1])
	if err != nil || n <= 0 {
		return time.Time{}, false
	}
	// Reject integer/duration overflow before it can wrap around and match
	// a completely different time window.
	if unit == 'm' && int64(n) > math.MaxInt64/int64(time.Minute) ||
		unit == 'h' && int64(n) > math.MaxInt64/int64(time.Hour) ||
		unit == 'y' && n >= now.Year() ||
		unit == 'w' && n > now.Year()*366/7 ||
		unit == 'd' && n > now.Year()*366 {
		return time.Time{}, false
	}
	switch unit {
	case 'm':
		return now.Add(-time.Duration(n) * time.Minute), true
	case 'h':
		return now.Add(-time.Duration(n) * time.Hour), true
	case 'd':
		return now.AddDate(0, 0, -n), true
	case 'w':
		return now.AddDate(0, 0, -n*7), true
	case 'y':
		return now.AddDate(-n, 0, 0), true
	default:
		return time.Time{}, false
	}
}

// CheckScopeCompatibility returns human-readable filter labels that cannot apply in scope (Spec §3.1).
// Callers keep the original query and filters intact so switching back preserves user intent.
func CheckScopeCompatibility(ast model.QueryAST, scope model.SearchScope) []string {
	var incompatible []string
	switch scope {
	case model.ScopeApps:
		if len(ast.Filters.Types) > 0 {
			incompatible = append(incompatible, "type")
		}
		if len(ast.Filters.Extensions) > 0 {
			incompatible = append(incompatible, "ext")
		}
		if len(ast.Filters.Kinds) > 0 {
			incompatible = append(incompatible, "kind")
		}
		if len(ast.Filters.InPaths) > 0 {
			incompatible = append(incompatible, "in")
		}
		if len(ast.Filters.Sizes) > 0 {
			incompatible = append(incompatible, "size")
		}
		if len(ast.Filters.Modified) > 0 {
			incompatible = append(incompatible, "modified")
		}
	case model.ScopeContent:
		for _, typ := range ast.Filters.Types {
			if typ == model.TypeGroupFolder {
				incompatible = append(incompatible, "type:folder")
				break
			}
		}
		for _, k := range ast.Filters.Kinds {
			if k == model.EntryKindFolder {
				incompatible = append(incompatible, "kind:folder")
				break
			}
		}
	}
	return incompatible
}

// WithoutIncompatible removes only actual filter tokens. Preserve quoting,
// escaped characters, path fragments and logical operators in all remaining
// terms. In particular, the quoted phrase "ext:txt" is not a filter.
func WithoutIncompatible(raw string, scope model.SearchScope) string {
	tokens, err := lex(raw)
	if err != nil || scope != model.ScopeApps && scope != model.ScopeContent {
		return raw
	}
	runes := []rune(raw)
	out := make([]string, 0, len(tokens))
	for i, tok := range tokens {
		end := len(runes)
		if i+1 < len(tokens) {
			end = tokens[i+1].offset
		}
		text := strings.TrimSpace(string(runes[tok.offset:end]))
		field, value, _, isFilter := splitFilterToken(tok.text, tok.offset)
		if tok.quoted || !isFilter {
			out = append(out, text)
			continue
		}
		if scope == model.ScopeApps {
			continue
		}
		if field != "kind" && field != "type" {
			out = append(out, text)
			continue
		}
		var keep []string
		for _, part := range strings.Split(value, ",") {
			var f model.QueryFilters
			if applyFilter(&f, field, strings.TrimSpace(part), 0, 0, time.Time{}, time.UTC) != nil {
				return raw
			}
			if len(CheckScopeCompatibility(model.QueryAST{Filters: f}, scope)) == 0 {
				keep = append(keep, strings.TrimSpace(part))
			}
		}
		if len(keep) > 0 {
			out = append(out, field+":"+strings.Join(keep, ","))
		}
	}
	return strings.Join(out, " ")
}

// MergeFilters merges UI chip filters into a parsed QueryAST without mutating the input AST (Spec QRY-003).
func MergeFilters(ast model.QueryAST, chips model.QueryFilters) model.QueryAST {
	out := ast
	out.Filters = model.QueryFilters{
		Types:      append([]model.TypeGroup(nil), ast.Filters.Types...),
		Extensions: append([]string(nil), ast.Filters.Extensions...),
		Kinds:      append([]model.EntryKindFilter(nil), ast.Filters.Kinds...),
		InPaths:    append([]string(nil), ast.Filters.InPaths...),
		Sizes:      append([]model.SizeFilter(nil), ast.Filters.Sizes...),
		Modified:   append([]model.TimeRangeFilter(nil), ast.Filters.Modified...),
	}
	for _, t := range chips.Types {
		out.Filters.Types = appendUniqueType(out.Filters.Types, t)
	}
	for _, e := range chips.Extensions {
		clean := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(e), "."))
		if clean != "" {
			out.Filters.Extensions = appendUniqueString(out.Filters.Extensions, clean)
		}
	}
	for _, k := range chips.Kinds {
		if k != "" {
			out.Filters.Kinds = appendUniqueKind(out.Filters.Kinds, k)
		}
	}
	for _, p := range chips.InPaths {
		if strings.TrimSpace(p) != "" {
			out.Filters.InPaths = appendUniqueString(out.Filters.InPaths, strings.TrimSpace(p))
		}
	}
	out.Filters.Sizes = append(out.Filters.Sizes, chips.Sizes...)
	out.Filters.Modified = append(out.Filters.Modified, chips.Modified...)
	return out
}

// CanonicalFilterKey builds a deterministic string key for history deduplication (Spec HIS-001).
func CanonicalFilterKey(f model.QueryFilters) string {
	var parts []string
	if len(f.Types) > 0 {
		s := make([]string, len(f.Types))
		for i, v := range f.Types {
			s[i] = string(v)
		}
		sort.Strings(s)
		parts = append(parts, "type="+strings.Join(s, ","))
	}
	if len(f.Extensions) > 0 {
		s := append([]string(nil), f.Extensions...)
		sort.Strings(s)
		parts = append(parts, "ext="+strings.Join(s, ","))
	}
	if len(f.Kinds) > 0 {
		s := make([]string, len(f.Kinds))
		for i, v := range f.Kinds {
			s[i] = string(v)
		}
		sort.Strings(s)
		parts = append(parts, "kind="+strings.Join(s, ","))
	}
	if len(f.InPaths) > 0 {
		s := append([]string(nil), f.InPaths...)
		sort.Strings(s)
		parts = append(parts, "in="+strings.Join(s, ","))
	}
	if len(f.Sizes) > 0 {
		s := make([]string, len(f.Sizes))
		for i, v := range f.Sizes {
			s[i] = v.RawExpr
			if s[i] == "" {
				num := func(n *int64) string {
					if n == nil {
						return ""
					}
					return strconv.FormatInt(*n, 10)
				}
				s[i] = fmt.Sprintf("%s(%t)..%s(%t)", num(v.MinBytes), v.MinExclusive, num(v.MaxBytes), v.MaxExclusive)
			}
		}
		sort.Strings(s)
		parts = append(parts, "size="+strings.Join(s, ","))
	}
	if len(f.Modified) > 0 {
		s := make([]string, len(f.Modified))
		for i, v := range f.Modified {
			s[i] = v.RawExpr
			if s[i] == "" {
				s[i] = fmt.Sprintf("%v..%v", v.After, v.Before)
			}
		}
		sort.Strings(s)
		parts = append(parts, "modified="+strings.Join(s, ","))
	}
	return strings.Join(parts, ";")
}

// FilterCandidate provides metadata for evaluating model.QueryFilters before top-K selection.
type FilterCandidate struct {
	Name          string
	NativePath    string
	IsDir         bool
	CaseSensitive bool
	SizeBytes     *int64
	ModTime       *time.Time
}

// MatchesFilters evaluates QueryFilters with OR within each dimension and AND across dimensions (Spec QRY-002).
// Folders NEVER match Size filters as 0-byte files.
func MatchesFilters(c FilterCandidate, f model.QueryFilters) bool {
	if len(f.Kinds) > 0 {
		matched := false
		for _, k := range f.Kinds {
			if (k == model.EntryKindFolder && c.IsDir) || (k == model.EntryKindFile && !c.IsDir) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	if len(f.Types) > 0 {
		fc := ClassifyFile(c.Name, c.IsDir)
		matched := false
		for _, tg := range f.Types {
			if fc.TypeGroup == tg {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	if len(f.Extensions) > 0 {
		if c.IsDir {
			return false
		}
		matched := false
		for _, ext := range f.Extensions {
			if MatchExtension(c.Name, false, ext) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	if len(f.InPaths) > 0 {
		matched := false
		for _, prefix := range f.InPaths {
			if pathUnderPrefix(c.NativePath, prefix, c.CaseSensitive) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	if len(f.Sizes) > 0 {
		// Folders MUST NOT be treated as 0-byte files (Spec QRY-002).
		if c.IsDir || c.SizeBytes == nil {
			return false
		}
		sz := *c.SizeBytes
		matched := false
		for _, sf := range f.Sizes {
			ok := true
			if sf.MinBytes != nil {
				if sf.MinExclusive {
					ok = ok && sz > *sf.MinBytes
				} else {
					ok = ok && sz >= *sf.MinBytes
				}
			}
			if sf.MaxBytes != nil {
				if sf.MaxExclusive {
					ok = ok && sz < *sf.MaxBytes
				} else {
					ok = ok && sz <= *sf.MaxBytes
				}
			}
			if ok {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	if len(f.Modified) > 0 {
		if c.ModTime == nil {
			return false
		}
		mt := *c.ModTime
		matched := false
		for _, tf := range f.Modified {
			ok := true
			if tf.After != nil {
				ok = ok && !mt.Before(*tf.After)
			}
			if tf.Before != nil {
				ok = ok && mt.Before(*tf.Before)
			}
			if ok {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	return true
}

func pathUnderPrefix(nativePath, prefix string, caseSensitive bool) bool {
	norm := func(s string) string {
		if !caseSensitive {
			s = strings.ReplaceAll(s, `\`, "/")
			s = strings.ToLower(s)
		}
		if len(s) > 1 {
			s = strings.TrimRight(s, "/")
		}
		return s
	}
	np := norm(nativePath)
	pp := norm(prefix)
	if pp == "" {
		return true
	}
	if np == pp {
		return true
	}
	if pp == "/" {
		return strings.HasPrefix(np, "/")
	}
	return len(np) > len(pp) && np[len(pp)] == '/' && strings.HasPrefix(np, pp)
}

func appendUniqueType(slice []model.TypeGroup, v model.TypeGroup) []model.TypeGroup {
	for _, x := range slice {
		if x == v {
			return slice
		}
	}
	return append(slice, v)
}

func appendUniqueKind(slice []model.EntryKindFilter, v model.EntryKindFilter) []model.EntryKindFilter {
	for _, x := range slice {
		if x == v {
			return slice
		}
	}
	return append(slice, v)
}

func appendUniqueString(slice []string, v string) []string {
	for _, x := range slice {
		if x == v {
			return slice
		}
	}
	return append(slice, v)
}

// LiteralName preserves the user's word order for exact-name scoring. Terms
// and quoted phrases are stored in separate AST arrays. Only use the raw
// text for their order, never to inject extra terms into a service query.
func LiteralName(a model.QueryAST) string {
	if len(a.OrGroups) > 0 {
		return ""
	}
	if len(a.Terms) == 0 {
		return strings.Join(a.Phrases, " ")
	}
	if len(a.Phrases) == 0 {
		return strings.Join(a.Terms, " ")
	}
	var words []string
	t, p := 0, 0
	if tokens, err := lex(a.Raw); err == nil {
		for _, v := range tokens {
			if v.quoted {
				if v.text == "" {
					continue
				}
				if p == len(a.Phrases) || a.Phrases[p] != v.text {
					return ""
				}
				p++
			} else {
				if v.text == "AND" {
					continue
				}
				if _, _, _, filter := splitFilterToken(v.text, v.offset); filter {
					continue
				}
				if t == len(a.Terms) || a.Terms[t] != v.text {
					return ""
				}
				t++
			}
			words = append(words, v.text)
		}
	}
	if t != len(a.Terms) || p != len(a.Phrases) {
		return ""
	}
	return strings.Join(words, " ")
}
