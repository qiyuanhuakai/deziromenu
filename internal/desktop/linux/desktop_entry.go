package linux

import (
	"bufio"
	"bytes"
	"path/filepath"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// ParsedDesktopEntry holds read-only metadata parsed from an XDG .desktop file (Spec APP-001, APP-004).
// Exec is parsed ONLY for read-only display metadata; execution of system .desktop entries is delegated to GIO.
type ParsedDesktopEntry struct {
	DesktopID        string
	FilePath         string
	Name             string
	GenericName      string
	Comment          string
	Icon             string
	ExecRaw          string
	ExecBinary       string
	TryExec          string
	WorkingDirectory string
	Categories       []string
	Keywords         []string
	OnlyShowIn       []string
	NotShowIn        []string
	Hidden           bool
	NoDisplay        bool
	Terminal         bool
	Type             string
}

// ParseDesktopEntry parses an XDG Desktop Entry file per the freedesktop Desktop Entry Specification.
// Returns (entry, visible) where visible enforces Type=Application, Hidden!=true, NoDisplay!=true,
// OnlyShowIn, and NotShowIn against currentDesktops (e.g. from XDG_CURRENT_DESKTOP).
func ParseDesktopEntry(desktopID, filePath string, data []byte, locale string, currentDesktops []string) (*ParsedDesktopEntry, bool) {
	entry := &ParsedDesktopEntry{
		DesktopID: desktopID,
		FilePath:  filePath,
	}

	localeCandidates := buildLocalePreference(locale)
	nameByLocale := make(map[string]string)
	genericByLocale := make(map[string]string)
	keywordsByLocale := make(map[string]string)

	inDesktopEntry := false
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section := line[1 : len(line)-1]
			inDesktopEntry = (section == "Desktop Entry")
			continue
		}
		if !inDesktopEntry {
			continue
		}
		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		rawKey := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])

		key, locTag := splitLocalizedKey(rawKey)
		switch key {
		case "Type":
			if locTag == "" {
				entry.Type = val
			}
		case "Name":
			nameByLocale[locTag] = unescapeDesktopString(val)
		case "GenericName":
			genericByLocale[locTag] = unescapeDesktopString(val)
		case "Comment":
			if locTag == "" && entry.Comment == "" {
				entry.Comment = unescapeDesktopString(val)
			}
		case "Icon":
			if locTag == "" {
				entry.Icon = val
			}
		case "Exec":
			if locTag == "" {
				entry.ExecRaw = val
				entry.ExecBinary = extractExecBinary(val)
			}
		case "TryExec":
			if locTag == "" {
				entry.TryExec = val
			}
		case "Path":
			if locTag == "" {
				entry.WorkingDirectory = val
			}
		case "Categories":
			if locTag == "" {
				entry.Categories = splitDesktopList(val)
			}
		case "Keywords":
			keywordsByLocale[locTag] = val
		case "OnlyShowIn":
			if locTag == "" {
				entry.OnlyShowIn = splitDesktopList(val)
			}
		case "NotShowIn":
			if locTag == "" {
				entry.NotShowIn = splitDesktopList(val)
			}
		case "Hidden":
			if locTag == "" {
				entry.Hidden = strings.EqualFold(val, "true")
			}
		case "NoDisplay":
			if locTag == "" {
				entry.NoDisplay = strings.EqualFold(val, "true")
			}
		case "Terminal":
			if locTag == "" {
				entry.Terminal = strings.EqualFold(val, "true")
			}
		}
	}

	entry.Name = pickLocalizedValue(nameByLocale, localeCandidates)
	entry.GenericName = pickLocalizedValue(genericByLocale, localeCandidates)
	if kwRaw := pickLocalizedValue(keywordsByLocale, localeCandidates); kwRaw != "" {
		entry.Keywords = splitDesktopList(kwRaw)
	}

	visible := isDesktopEntryVisible(entry, currentDesktops)
	return entry, visible
}

// ToAppEntry converts a parsed XDG .desktop entry into a model.AppEntry.
func (e *ParsedDesktopEntry) ToAppEntry() model.AppEntry {
	id := e.DesktopID
	if id == "" {
		id = filepath.Base(e.FilePath)
	}
	return model.AppEntry{
		AppID:       "xdg:" + id,
		SourceKind:  model.AppSourceSystem,
		Origin:      model.AppOriginLinux,
		PlatformID:  id,
		DisplayName: e.Name,
		LaunchTarget: model.LaunchTarget{
			Kind: model.LaunchTargetSystemApp,
			SystemApp: &model.SystemAppRef{
				PlatformID:   id,
				DesktopFile:  e.FilePath,
				SupportsArgs: false,
				SupportsCWD:  false,
			},
		},
		RequiresTerminal: e.Terminal,
		SystemCategories: append([]string(nil), e.Categories...),
		Keywords:         append([]string(nil), e.Keywords...),
		IconRef:          e.Icon,
		EntryPath:        e.FilePath,
		ExecutablePath:   e.ExecBinary,
		Available:        true,
	}
}

// ComputeDesktopID computes the canonical XDG Desktop File ID relative to an applications root
// (e.g. "/usr/share/applications/org/gnome/Nautilus.desktop" -> "org-gnome-Nautilus.desktop").
func ComputeDesktopID(appsRoot, filePath string) string {
	rel, err := filepath.Rel(appsRoot, filePath)
	if err != nil {
		return filepath.Base(filePath)
	}
	rel = filepath.ToSlash(rel)
	return strings.ReplaceAll(rel, "/", "-")
}

// ParseCurrentDesktops parses XDG_CURRENT_DESKTOP (colon-separated list).
func ParseCurrentDesktops(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ":")
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func isDesktopEntryVisible(e *ParsedDesktopEntry, currentDesktops []string) bool {
	if e.Type != "Application" {
		return false
	}
	if e.Hidden || e.NoDisplay {
		return false
	}
	if strings.TrimSpace(e.Name) == "" {
		return false
	}
	if len(e.OnlyShowIn) > 0 {
		if !desktopListsIntersect(e.OnlyShowIn, currentDesktops) {
			return false
		}
	}
	if len(e.NotShowIn) > 0 {
		if desktopListsIntersect(e.NotShowIn, currentDesktops) {
			return false
		}
	}
	return true
}

func desktopListsIntersect(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if strings.EqualFold(x, y) {
				return true
			}
		}
	}
	return false
}

func splitLocalizedKey(raw string) (key, locale string) {
	open := strings.IndexByte(raw, '[')
	if open < 0 || !strings.HasSuffix(raw, "]") {
		return raw, ""
	}
	return raw[:open], raw[open+1 : len(raw)-1]
}

// buildLocalePreference follows the XDG Desktop Entry locale matching order:
// lang_COUNTRY@MODIFIER, lang_COUNTRY, lang@MODIFIER, lang, default ("").
func buildLocalePreference(locale string) []string {
	loc := strings.TrimSpace(locale)
	// Strip encoding suffix like .UTF-8
	if dot := strings.IndexByte(loc, '.'); dot >= 0 {
		encodingRest := loc[dot:]
		if at := strings.IndexByte(encodingRest, '@'); at >= 0 {
			loc = loc[:dot] + encodingRest[at:]
		} else {
			loc = loc[:dot]
		}
	}
	if loc == "" || loc == "C" || loc == "POSIX" {
		return []string{""}
	}

	var modifier string
	if at := strings.IndexByte(loc, '@'); at >= 0 {
		modifier = loc[at+1:]
		loc = loc[:at]
	}
	lang := loc
	var country string
	if us := strings.IndexByte(loc, '_'); us >= 0 {
		lang = loc[:us]
		country = loc[us+1:]
	}

	var out []string
	add := func(s string) {
		for _, existing := range out {
			if existing == s {
				return
			}
		}
		out = append(out, s)
	}
	if lang != "" && country != "" && modifier != "" {
		add(lang + "_" + country + "@" + modifier)
	}
	if lang != "" && country != "" {
		add(lang + "_" + country)
	}
	if lang != "" && modifier != "" {
		add(lang + "@" + modifier)
	}
	if lang != "" {
		add(lang)
	}
	add("")
	return out
}

func pickLocalizedValue(byLocale map[string]string, prefs []string) string {
	for _, p := range prefs {
		if v, ok := byLocale[p]; ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func splitDesktopList(val string) []string {
	parts := strings.Split(val, ";")
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(unescapeDesktopString(p))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func unescapeDesktopString(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var sb strings.Builder
	sb.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			switch s[i+1] {
			case 's':
				sb.WriteByte(' ')
				i++
				continue
			case 'n':
				sb.WriteByte('\n')
				i++
				continue
			case 't':
				sb.WriteByte('\t')
				i++
				continue
			case 'r':
				sb.WriteByte('\r')
				i++
				continue
			case '\\':
				sb.WriteByte('\\')
				i++
				continue
			case ';':
				sb.WriteByte(';')
				i++
				continue
			}
		}
		sb.WriteByte(s[i])
	}
	return sb.String()
}

// extractExecBinary extracts the executable token from an XDG Exec string for read-only display metadata only.
// Never used to execute system apps (GIO handles Exec natively per Spec APP-004).
func extractExecBinary(execLine string) string {
	s := strings.TrimSpace(execLine)
	if s == "" {
		return ""
	}
	if s[0] == '"' {
		var sb strings.Builder
		for i := 1; i < len(s); i++ {
			if s[i] == '\\' && i+1 < len(s) {
				sb.WriteByte(s[i+1])
				i++
				continue
			}
			if s[i] == '"' {
				return sb.String()
			}
			sb.WriteByte(s[i])
		}
		return sb.String()
	}
	// Skip leading env VAR=VAL assignments if present (e.g. `env FOO=1 /usr/bin/app`).
	fields := strings.Fields(s)
	for i, f := range fields {
		if i == 0 && f == "env" {
			continue
		}
		if strings.Contains(f, "=") && !strings.HasPrefix(f, "/") && !strings.HasPrefix(f, ".") {
			continue
		}
		return f
	}
	return ""
}
