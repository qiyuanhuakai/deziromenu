package native

import (
	"github.com/egoist/mygo"
	_ "github.com/egoist/mygo/locales/zh-Hans"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// SetControlLanguage keeps built-in menus and Markdown controls in sync
// with the launcher's resolved language. SetLocale writes a second language
// preference, so offer just the current language to the native toolkit.
// MyGo supplies Chinese and English controls. Esperanto falls back to English.
func SetControlLanguage(lang model.Language) {
	tag := "en"
	if lang == model.LangZhCN {
		tag = "zh-Hans"
	}
	if current := mygo.App.Languages(); len(current) != 1 || current[0] != tag {
		mygo.App.SetLanguages(tag)
	}
}
