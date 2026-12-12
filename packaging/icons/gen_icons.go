//go:build ignore

// Generator for DeziroMenu multi-resolution Windows .ico and Linux hicolor PNG icons.
// Run via: go run -tags mygo_nowebview ./packaging/icons/gen_icons.go
package main

import (
	"fmt"
	"os"
	"path/filepath"

	mygoui "github.com/qiyuanhuakai/deziromenu/internal/ui/mygo"
)

func main() {
	outDir := filepath.Join("packaging", "icons")
	hicolorDir := filepath.Join(outDir, "hicolor")
	if err := os.MkdirAll(hicolorDir, 0o755); err != nil {
		panic(err)
	}

	icoBytes := mygoui.EncodeWindowsICO([]int{16, 24, 32, 48, 64, 128, 256})
	icoPath := filepath.Join(outDir, "deziromenu.ico")
	if err := os.WriteFile(icoPath, icoBytes, 0o644); err != nil {
		panic(err)
	}
	fmt.Printf("wrote %s (%d bytes)\n", icoPath, len(icoBytes))

	for _, sz := range []int{64, 128, 256, 512} {
		pngBytes := mygoui.RenderDeziroIconPNG(sz)
		p := filepath.Join(hicolorDir, fmt.Sprintf("%dx%d.png", sz, sz))
		if err := os.WriteFile(p, pngBytes, 0o644); err != nil {
			panic(err)
		}
		fmt.Printf("wrote %s (%d bytes)\n", p, len(pngBytes))
	}
}
