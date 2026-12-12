package i18n

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// SupportedLocales returns the concrete locales backed by translation tables.
func SupportedLocales() []model.Language {
	return []model.Language{model.LangZhCN, model.LangEn, model.LangEo}
}

// ResolveLocale resolves a user preference (including "system") into a concrete locale.
// If envLocale is empty, it inspects LC_ALL, LC_MESSAGES, and LANG.
func ResolveLocale(pref model.Language, envLocale string) model.Language {
	switch pref {
	case model.LangZhCN, model.LangEn, model.LangEo:
		return pref
	}
	raw := strings.TrimSpace(envLocale)
	if raw == "" {
		for _, k := range []string{"DEZIROMENU_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
			if v := strings.TrimSpace(os.Getenv(k)); v != "" {
				raw = v
				break
			}
		}
	}
	low := strings.ToLower(raw)
	switch {
	case strings.HasPrefix(low, "zh"):
		return model.LangZhCN
	case strings.HasPrefix(low, "eo"):
		return model.LangEo
	case strings.HasPrefix(low, "en"):
		return model.LangEn
	default:
		// Default to Simplified Chinese when unspecified on Chinese systems, or English otherwise.
		if raw == "" {
			return model.LangZhCN
		}
		return model.LangEn
	}
}

// T looks up a localized message for key in locale, falling back to English then key itself.
func T(locale model.Language, key string) string {
	resolved := locale
	if resolved == "" || resolved == model.LangSystem {
		resolved = ResolveLocale(model.LangSystem, "")
	}
	if tbl, ok := catalogs[resolved]; ok {
		if val, found := tbl[key]; found && val != "" {
			return val
		}
	}
	if val, found := catalogs[model.LangEn][key]; found && val != "" {
		return val
	}
	return key
}

// Tf formats a localized message with fmt.Sprintf arguments.
func Tf(locale model.Language, key string, args ...any) string {
	return fmt.Sprintf(T(locale, key), args...)
}

// HasKey reports whether locale defines a non-empty translation for key.
func HasKey(locale model.Language, key string) bool {
	tbl, ok := catalogs[locale]
	if !ok {
		return false
	}
	val, found := tbl[key]
	return found && strings.TrimSpace(val) != ""
}

// AllKeys returns the sorted union of all keys across all supported locales.
func AllKeys() []string {
	seen := make(map[string]struct{})
	for _, loc := range SupportedLocales() {
		for k := range catalogs[loc] {
			seen[k] = struct{}{}
		}
	}
	keys := make([]string, 0, len(seen))
	for k := range seen {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Localizer is a convenience wrapper bound to a resolved concrete locale.
type Localizer struct {
	Locale model.Language
}

// New creates a Localizer resolved from user preference and optional system locale string.
func New(pref model.Language, envLocale string) Localizer {
	return Localizer{Locale: ResolveLocale(pref, envLocale)}
}

// T translates key.
func (l Localizer) T(key string) string { return T(l.Locale, key) }

// Tf translates and formats key.
func (l Localizer) Tf(key string, args ...any) string { return Tf(l.Locale, key, args...) }
