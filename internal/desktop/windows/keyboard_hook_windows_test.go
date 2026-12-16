package windows

import (
	"fmt"
	"testing"

	"github.com/qiyuanhuakai/deziromenu/internal/desktop"
)

func TestGestureKeyNamesDoNotAllocateWhileTyping(t *testing.T) {
	for k := uint32('0'); k <= 'Z'; k++ {
		if k > '9' && k < 'A' {
			continue
		}
		key, name := mapVKToGestureKeyAndName(k)
		if key != desktop.GestureKeyOther || name != string(rune(k)) {
			t.Fatalf("unexpected key name for %d", k)
		}
	}
	for k := uint32(0x70); k <= 0x87; k++ {
		key, name := mapVKToGestureKeyAndName(k)
		if name != fmt.Sprintf("F%d", k-0x70+1) || key != desktop.GestureKey(name) {
			t.Fatalf("unexpected function key for %d", k)
		}
	}
	var keep string
	if n := testing.AllocsPerRun(32, func() {
		for k := uint32(0); k <= 255; k++ {
			_, keep = mapVKToGestureKeyAndName(k)
		}
	}); n != 0 || keep != "" {
		t.Fatalf("unexpected key lookup cost %f", n)
	}
}
