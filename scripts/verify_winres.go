//go:build ignore

// verify_winres.go parses one or more Windows PE (.exe) files with debug/pe and
// asserts that each contains a valid .rsrc section with RT_ICON (3), RT_GROUP_ICON (14),
// and RT_VERSION (16), plus IMAGE_SUBSYSTEM_WINDOWS_GUI (2) when -gui is specified.
//
// Usage: go run ./scripts/verify_winres.go [-gui deziromenu.exe] <exe1> [exe2 ...]
package main

import (
	"debug/pe"
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	rtIcon      uint32 = 3
	rtGroupIcon uint32 = 14
	rtVersion   uint32 = 16
)

func inspectPE(path string, expectGUI bool, arch string) error {
	f, err := pe.Open(path)
	if err != nil {
		return fmt.Errorf("pe.Open(%s): %w", path, err)
	}
	defer f.Close()
	if arch != "" {
		want := map[string]uint16{"amd64": pe.IMAGE_FILE_MACHINE_AMD64, "arm64": pe.IMAGE_FILE_MACHINE_ARM64}[arch]
		if want == 0 || f.Machine != want {
			return fmt.Errorf("%s: machine=%#x, want %s", path, f.Machine, arch)
		}
	}

	var subsys uint16
	switch oh := f.OptionalHeader.(type) {
	case *pe.OptionalHeader64:
		subsys = oh.Subsystem
	case *pe.OptionalHeader32:
		subsys = oh.Subsystem
	default:
		return fmt.Errorf("%s: missing optional header", path)
	}
	if expectGUI && subsys != 2 {
		return fmt.Errorf("%s: Subsystem=%d, want 2 (IMAGE_SUBSYSTEM_WINDOWS_GUI)", path, subsys)
	}

	rsrc := f.Section(".rsrc")
	if rsrc == nil {
		return fmt.Errorf("%s: missing .rsrc section", path)
	}
	data, err := rsrc.Data()
	if err != nil {
		return fmt.Errorf("%s: read .rsrc: %w", path, err)
	}
	if len(data) < 16 {
		return fmt.Errorf("%s: .rsrc too small (%d bytes)", path, len(data))
	}

	numNamed := int(binary.LittleEndian.Uint16(data[12:14]))
	numIDs := int(binary.LittleEndian.Uint16(data[14:16]))
	total := numNamed + numIDs
	if len(data) < 16+total*8 {
		return fmt.Errorf("%s: truncated .rsrc root directory", path)
	}

	found := map[uint32]bool{}
	for i := 0; i < total; i++ {
		off := 16 + i*8
		id := binary.LittleEndian.Uint32(data[off : off+4])
		if id&0x80000000 == 0 {
			found[id] = true
		}
	}

	for _, want := range []struct {
		id   uint32
		name string
	}{
		{rtIcon, "RT_ICON(3)"},
		{rtGroupIcon, "RT_GROUP_ICON(14)"},
		{rtVersion, "RT_VERSION(16)"},
	} {
		if !found[want.id] {
			return fmt.Errorf("%s: missing resource type %s (found=%v)", path, want.name, found)
		}
	}

	fmt.Printf("PASS %-48s machine=0x%04x subsys=%d .rsrc=%dB [RT_ICON,RT_GROUP_ICON,RT_VERSION]\n",
		path, f.Machine, subsys, len(data))
	return nil
}

func main() {
	guiName := flag.String("gui", "deziromenu.exe", "Basename that must have Subsystem=2 (WINDOWS_GUI)")
	arch := flag.String("arch", "", "optional expected architecture (amd64 or arm64)")
	flag.Parse()
	if flag.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: verify_winres.go [-gui deziromenu.exe] <exe>...")
		os.Exit(2)
	}
	failed := false
	for _, p := range flag.Args() {
		expectGUI := strings.EqualFold(filepath.Base(p), *guiName)
		if err := inspectPE(p, expectGUI, *arch); err != nil {
			fmt.Fprintf(os.Stderr, "FAIL %v\n", err)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}
