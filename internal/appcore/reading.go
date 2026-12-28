package appcore

import (
	_ "embed"
	"encoding/binary"
	"unicode"
)

// The launcher uses only the first toneless reading. Keep it in the
// executable's read-only mapping, with no per-process map or initialization.
// Generated from github.com/mozillazg/go-pinyin, see THIRD_PARTY_NOTICES.md.
//
//go:generate go run ../../scripts/gen_pinyin.go
//go:embed pinyin.bin
var readingTable string

func firstReading(r rune) string {
	if r < 0 || r > unicode.MaxRune {
		return ""
	}
	i := int(r) / 256 * 4
	page := int(binary.LittleEndian.Uint32([]byte(readingTable[i : i+4])))
	if page == 0 {
		return ""
	}
	j := page + int(r)%256*2
	pos := int(binary.LittleEndian.Uint16([]byte(readingTable[j : j+2])))
	if pos == 0 {
		return ""
	}
	return readingTable[pos+1 : pos+1+int(readingTable[pos])]
}
