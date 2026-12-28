//go:build ignore

// Generate the read-only launcher dictionary from go-pinyin (MIT).
// Run go generate ./internal/appcore after updating the dependency.
package main

import (
	"encoding/binary"
	"log"
	"math"
	"os"
	"slices"
	"unicode"

	"github.com/mozillazg/go-pinyin"
)

func main() {
	// Directory of 256-codepoint pages, length-prefixed syllables, then
	// populated pages of 16-bit offsets into the syllable pool. The two
	// offsets are absolute. Zero is reserved for an absent page or entry.
	data := make([]byte, (unicode.MaxRune/256+1)*4)
	keys := make([]int, 0, len(pinyin.PinyinDict))
	for k := range pinyin.PinyinDict {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	args := pinyin.NewArgs()
	args.Style = pinyin.Normal
	offsets := map[string]uint16{}
	pages := map[int][]byte{}
	for _, k := range keys {
		readings := pinyin.SinglePinyin(rune(k), args)
		if len(readings) == 0 || readings[0] == "" {
			continue
		}
		s := readings[0]
		off := offsets[s]
		if off == 0 {
			if len(data) > math.MaxUint16 || len(s) > math.MaxUint8 {
				log.Fatal("pinyin pool too large")
			}
			off = uint16(len(data))
			offsets[s] = off
			data = append(data, byte(len(s)))
			data = append(data, s...)
		}
		page := k / 256
		if pages[page] == nil {
			pages[page] = make([]byte, 256*2)
		}
		binary.LittleEndian.PutUint16(pages[page][k%256*2:], off)
	}
	for i := 0; i <= unicode.MaxRune/256; i++ {
		if p := pages[i]; p != nil {
			binary.LittleEndian.PutUint32(data[i*4:], uint32(len(data)))
			data = append(data, p...)
		}
	}
	if err := os.WriteFile("pinyin.bin", data, 0644); err != nil {
		log.Fatal(err)
	}
}
