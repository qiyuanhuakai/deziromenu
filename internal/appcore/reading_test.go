package appcore

import (
	"testing"
	"unicode"

	"github.com/mozillazg/go-pinyin"
)

func TestEmbeddedReadingsMatchPinnedDictionary(t *testing.T) {
	args := pinyin.NewArgs()
	args.Style = pinyin.Normal
	for r := rune(0); r <= unicode.MaxRune; r++ {
		want := ""
		if _, ok := pinyin.PinyinDict[int(r)]; ok {
			if readings := pinyin.SinglePinyin(r, args); len(readings) > 0 {
				want = readings[0]
			}
		}
		if got := firstReading(r); got != want {
			t.Fatalf("%U: got %q, want %q; run go generate ./internal/appcore", r, got, want)
		}
	}
}
