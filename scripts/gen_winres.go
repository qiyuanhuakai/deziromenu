//go:build ignore

// gen_winres.go generates Windows PE/COFF resource object files (rsrc_windows_amd64.syso
// and rsrc_windows_arm64.syso) for every DeziroMenu Windows executable.
//
// Each .syso embeds:
//   - RT_ICON (type 3) + RT_GROUP_ICON (type 14, ID 1) from packaging/icons/deziromenu.ico
//     so Windows Explorer, Taskbar, and Task Manager show the DeziroMenu icon for EVERY process.
//   - RT_VERSION (type 16, ID 1) VS_VERSIONINFO metadata (ProductName, FileDescription,
//     FileVersion, ProductVersion, OriginalFilename, CompanyName, LegalCopyright).
//
// Pure Go standard library — zero external dependencies (no windres/rc.exe required).
// Usage: go run ./scripts/gen_winres.go [-version 0.1.3] [-icon packaging/icons/deziromenu.ico]
package main

import (
	"bytes"
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

const (
	rtIcon      uint32 = 3
	rtGroupIcon uint32 = 14
	rtVersion   uint32 = 16
	langEnUS    uint32 = 0x0409

	machineAMD64 uint16 = 0x8664
	machineARM64 uint16 = 0xAA64

	// COFF relocation types for RVA (image-base-relative 32-bit address):
	relAMD64Addr32NB uint16 = 0x0003
	relARM64Addr32NB uint16 = 0x0002
)

type binaryTarget struct {
	Dir              string
	InternalName     string
	OriginalFilename string
	Description      string
}

var targets = []binaryTarget{
	{
		Dir:              "cmd/deziromenu",
		InternalName:     "deziromenu",
		OriginalFilename: "deziromenu.exe",
		Description:      "DeziroMenu — Native Launchpad & Local Search",
	},
	{
		Dir:              "cmd/deziromenud",
		InternalName:     "deziromenud",
		OriginalFilename: "deziromenud.exe",
		Description:      "DeziroMenu Local Search & Index Engine Daemon",
	},
	{
		Dir:              "cmd/deziromenuctl",
		InternalName:     "deziromenuctl",
		OriginalFilename: "deziromenuctl.exe",
		Description:      "DeziroMenu Command-Line Control Tool",
	},
	{
		Dir:              "cmd/deziromenu-extractor",
		InternalName:     "deziromenu-extractor",
		OriginalFilename: "deziromenu-extractor.exe",
		Description:      "DeziroMenu Sandboxed Document Content Extractor",
	},
	{
		Dir:              "cmd/deziromenu-ntfs-helper",
		InternalName:     "deziromenu-ntfs-helper",
		OriginalFilename: "deziromenu-ntfs-helper.exe",
		Description:      "DeziroMenu NTFS Metadata Acceleration Helper",
	},
}

type archSpec struct {
	GoArch  string
	Machine uint16
	RelType uint16
}

var arches = []archSpec{
	{GoArch: "amd64", Machine: machineAMD64, RelType: relAMD64Addr32NB},
	{GoArch: "arm64", Machine: machineARM64, RelType: relARM64Addr32NB},
}

type icoImage struct {
	Width      uint8
	Height     uint8
	ColorCount uint8
	Reserved   uint8
	Planes     uint16
	BitCount   uint16
	Data       []byte
}

func parseICO(raw []byte) ([]icoImage, error) {
	if len(raw) < 6 {
		return nil, fmt.Errorf("ico too small (%d bytes)", len(raw))
	}
	reserved := binary.LittleEndian.Uint16(raw[0:2])
	typ := binary.LittleEndian.Uint16(raw[2:4])
	count := int(binary.LittleEndian.Uint16(raw[4:6]))
	if reserved != 0 || typ != 1 || count <= 0 {
		return nil, fmt.Errorf("invalid ico header: reserved=%d type=%d count=%d", reserved, typ, count)
	}
	if len(raw) < 6+count*16 {
		return nil, fmt.Errorf("ico truncated directory")
	}
	out := make([]icoImage, 0, count)
	for i := 0; i < count; i++ {
		off := 6 + i*16
		bytesInRes := binary.LittleEndian.Uint32(raw[off+8 : off+12])
		imgOffset := binary.LittleEndian.Uint32(raw[off+12 : off+16])
		if uint64(imgOffset)+uint64(bytesInRes) > uint64(len(raw)) {
			return nil, fmt.Errorf("ico entry %d out of bounds (off=%d len=%d file=%d)", i, imgOffset, bytesInRes, len(raw))
		}
		img := icoImage{
			Width:      raw[off],
			Height:     raw[off+1],
			ColorCount: raw[off+2],
			Reserved:   raw[off+3],
			Planes:     binary.LittleEndian.Uint16(raw[off+4 : off+6]),
			BitCount:   binary.LittleEndian.Uint16(raw[off+6 : off+8]),
			Data:       append([]byte(nil), raw[imgOffset:imgOffset+bytesInRes]...),
		}
		if img.Planes == 0 {
			img.Planes = 1
		}
		if img.BitCount == 0 {
			img.BitCount = 32
		}
		out = append(out, img)
	}
	return out, nil
}

func buildGroupIconData(imgs []icoImage) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))          // idReserved
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))          // idType = ICON
	_ = binary.Write(&buf, binary.LittleEndian, uint16(len(imgs)))  // idCount
	for i, img := range imgs {
		buf.WriteByte(img.Width)
		buf.WriteByte(img.Height)
		buf.WriteByte(img.ColorCount)
		buf.WriteByte(0)
		_ = binary.Write(&buf, binary.LittleEndian, img.Planes)
		_ = binary.Write(&buf, binary.LittleEndian, img.BitCount)
		_ = binary.Write(&buf, binary.LittleEndian, uint32(len(img.Data)))
		_ = binary.Write(&buf, binary.LittleEndian, uint16(i+1)) // RT_ICON ID
	}
	return buf.Bytes()
}

func parseVersionQuad(ver string) [4]uint16 {
	ver = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(ver), "v"), "V")
	if idx := strings.IndexAny(ver, "-+"); idx >= 0 {
		ver = ver[:idx]
	}
	parts := strings.Split(ver, ".")
	var out [4]uint16
	for i := 0; i < 4 && i < len(parts); i++ {
		if n, err := strconv.Atoi(parts[i]); err == nil && n >= 0 && n <= 65535 {
			out[i] = uint16(n)
		}
	}
	return out
}

func utf16Bytes(s string) []byte {
	u := utf16.Encode([]rune(s))
	u = append(u, 0)
	b := make([]byte, len(u)*2)
	for i, v := range u {
		binary.LittleEndian.PutUint16(b[i*2:], v)
	}
	return b
}

func pad4(buf *bytes.Buffer) {
	for buf.Len()%4 != 0 {
		buf.WriteByte(0)
	}
}

func buildVersionBlock(key string, wType uint16, wValueLen uint16, value []byte, children [][]byte) []byte {
	var buf bytes.Buffer
	// Reserve wLength, wValueLength, wType
	_ = binary.Write(&buf, binary.LittleEndian, uint16(0))
	_ = binary.Write(&buf, binary.LittleEndian, wValueLen)
	_ = binary.Write(&buf, binary.LittleEndian, wType)
	buf.Write(utf16Bytes(key))
	if len(value) > 0 {
		pad4(&buf)
		buf.Write(value)
	}
	if len(children) > 0 {
		pad4(&buf)
		for i, ch := range children {
			if i > 0 {
				pad4(&buf)
			}
			buf.Write(ch)
		}
	}
	b := buf.Bytes()
	binary.LittleEndian.PutUint16(b[0:2], uint16(len(b)))
	return b
}

func buildStringEntry(key, val string) []byte {
	vBytes := utf16Bytes(val)
	return buildVersionBlock(key, 1, uint16(len(vBytes)/2), vBytes, nil)
}

func buildVersionInfo(ver string, t binaryTarget) []byte {
	q := parseVersionQuad(ver)
	verDot := fmt.Sprintf("%d.%d.%d.%d", q[0], q[1], q[2], q[3])

	// VS_FIXEDFILEINFO (52 bytes)
	var fixed bytes.Buffer
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0xFEEF04BD))                      // dwSignature
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00010000))                      // dwStrucVersion
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(q[0])<<16|uint32(q[1]))           // dwFileVersionMS
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(q[2])<<16|uint32(q[3]))           // dwFileVersionLS
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(q[0])<<16|uint32(q[1]))           // dwProductVersionMS
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(q[2])<<16|uint32(q[3]))           // dwProductVersionLS
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x0000003F))                      // dwFileFlagsMask
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000000))                      // dwFileFlags
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00040004))                      // dwFileOS = VOS_NT_WINDOWS32
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000001))                      // dwFileType = VFT_APP
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000000))                      // dwFileSubtype
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000000))                      // dwFileDateMS
	_ = binary.Write(&fixed, binary.LittleEndian, uint32(0x00000000))                      // dwFileDateLS

	stringsBlock := buildVersionBlock("040904b0", 1, 0, nil, [][]byte{
		buildStringEntry("CompanyName", "Deziro Project"),
		buildStringEntry("FileDescription", t.Description),
		buildStringEntry("FileVersion", verDot),
		buildStringEntry("InternalName", t.InternalName),
		buildStringEntry("LegalCopyright", "Copyright (c) DeziroMenu Contributors (MIT License)"),
		buildStringEntry("OriginalFilename", t.OriginalFilename),
		buildStringEntry("ProductName", "DeziroMenu"),
		buildStringEntry("ProductVersion", ver),
	})
	sfi := buildVersionBlock("StringFileInfo", 1, 0, nil, [][]byte{stringsBlock})

	var trans bytes.Buffer
	_ = binary.Write(&trans, binary.LittleEndian, uint16(0x0409))
	_ = binary.Write(&trans, binary.LittleEndian, uint16(0x04B0))
	varEntry := buildVersionBlock("Translation", 0, uint16(trans.Len()), trans.Bytes(), nil)
	vfi := buildVersionBlock("VarFileInfo", 1, 0, nil, [][]byte{varEntry})

	return buildVersionBlock("VS_VERSION_INFO", 0, uint16(fixed.Len()), fixed.Bytes(), [][]byte{sfi, vfi})
}

type resLeaf struct {
	TypeID uint32
	NameID uint32
	LangID uint32
	Data   []byte
}

func buildRsrcCOFF(spec archSpec, leaves []resLeaf) []byte {
	// Organize 3-level resource directory tree: TypeID -> NameID -> LangID -> leaf
	typeMap := make(map[uint32]map[uint32]map[uint32]*resLeaf)
	for i := range leaves {
		l := &leaves[i]
		if typeMap[l.TypeID] == nil {
			typeMap[l.TypeID] = make(map[uint32]map[uint32]*resLeaf)
		}
		if typeMap[l.TypeID][l.NameID] == nil {
			typeMap[l.TypeID][l.NameID] = make(map[uint32]*resLeaf)
		}
		typeMap[l.TypeID][l.NameID][l.LangID] = l
	}

	sortedKeys := func(m any) []uint32 {
		var keys []uint32
		switch t := m.(type) {
		case map[uint32]map[uint32]map[uint32]*resLeaf:
			for k := range t {
				keys = append(keys, k)
			}
		case map[uint32]map[uint32]*resLeaf:
			for k := range t {
				keys = append(keys, k)
			}
		case map[uint32]*resLeaf:
			for k := range t {
				keys = append(keys, k)
			}
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
		return keys
	}

	typeIDs := sortedKeys(typeMap)

	// Calculate exact section offsets:
	//   [L1 dir]
	//   [L2 dirs...]
	//   [L3 dirs...]
	//   [IMAGE_RESOURCE_DATA_ENTRY entries...]
	//   [Raw data blobs (4-byte aligned)...]
	const dirHeaderSize = 16
	const dirEntrySize = 8
	const dataEntrySize = 16

	l1Size := dirHeaderSize + len(typeIDs)*dirEntrySize
	l2Offsets := make(map[uint32]uint32)
	cursor := uint32(l1Size)
	for _, tid := range typeIDs {
		l2Offsets[tid] = cursor
		nids := sortedKeys(typeMap[tid])
		cursor += uint32(dirHeaderSize + len(nids)*dirEntrySize)
	}

	type tnKey struct{ t, n uint32 }
	l3Offsets := make(map[tnKey]uint32)
	for _, tid := range typeIDs {
		for _, nid := range sortedKeys(typeMap[tid]) {
			l3Offsets[tnKey{tid, nid}] = cursor
			lids := sortedKeys(typeMap[tid][nid])
			cursor += uint32(dirHeaderSize + len(lids)*dirEntrySize)
		}
	}

	type tnlKey struct{ t, n, l uint32 }
	dataEntryOffsets := make(map[tnlKey]uint32)
	var orderedLeaves []*resLeaf
	for _, tid := range typeIDs {
		for _, nid := range sortedKeys(typeMap[tid]) {
			for _, lid := range sortedKeys(typeMap[tid][nid]) {
				dataEntryOffsets[tnlKey{tid, nid, lid}] = cursor
				orderedLeaves = append(orderedLeaves, typeMap[tid][nid][lid])
				cursor += dataEntrySize
			}
		}
	}

	dataBlobOffsets := make([]uint32, len(orderedLeaves))
	for i, l := range orderedLeaves {
		for cursor%4 != 0 {
			cursor++
		}
		dataBlobOffsets[i] = cursor
		cursor += uint32(len(l.Data))
	}
	for cursor%4 != 0 {
		cursor++
	}

	// Emit .rsrc section bytes
	var rsrc bytes.Buffer
	writeDirHeader := func(numIDEntries int) {
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0))                // Characteristics
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0))                // TimeDateStamp
		_ = binary.Write(&rsrc, binary.LittleEndian, uint16(0))                // MajorVersion
		_ = binary.Write(&rsrc, binary.LittleEndian, uint16(0))                // MinorVersion
		_ = binary.Write(&rsrc, binary.LittleEndian, uint16(0))                // NumberOfNamedEntries
		_ = binary.Write(&rsrc, binary.LittleEndian, uint16(numIDEntries))     // NumberOfIdEntries
	}

	// L1
	writeDirHeader(len(typeIDs))
	for _, tid := range typeIDs {
		_ = binary.Write(&rsrc, binary.LittleEndian, tid)
		_ = binary.Write(&rsrc, binary.LittleEndian, l2Offsets[tid]|0x80000000)
	}
	// L2
	for _, tid := range typeIDs {
		nids := sortedKeys(typeMap[tid])
		writeDirHeader(len(nids))
		for _, nid := range nids {
			_ = binary.Write(&rsrc, binary.LittleEndian, nid)
			_ = binary.Write(&rsrc, binary.LittleEndian, l3Offsets[tnKey{tid, nid}]|0x80000000)
		}
	}
	// L3
	for _, tid := range typeIDs {
		for _, nid := range sortedKeys(typeMap[tid]) {
			lids := sortedKeys(typeMap[tid][nid])
			writeDirHeader(len(lids))
			for _, lid := range lids {
				_ = binary.Write(&rsrc, binary.LittleEndian, lid)
				_ = binary.Write(&rsrc, binary.LittleEndian, dataEntryOffsets[tnlKey{tid, nid, lid}])
			}
		}
	}

	// IMAGE_RESOURCE_DATA_ENTRY + collect relocations
	var relocs []uint32
	for i, l := range orderedLeaves {
		relocs = append(relocs, uint32(rsrc.Len())) // offset of OffsetToData within .rsrc
		_ = binary.Write(&rsrc, binary.LittleEndian, dataBlobOffsets[i]) // OffsetToData (relocated by ADDR32NB)
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(len(l.Data)))
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0)) // CodePage
		_ = binary.Write(&rsrc, binary.LittleEndian, uint32(0)) // Reserved
	}

	// Raw resource blobs
	for _, l := range orderedLeaves {
		pad4(&rsrc)
		rsrc.Write(l.Data)
	}
	pad4(&rsrc)

	rsrcBytes := rsrc.Bytes()
	const coffHeaderSize = 20
	const sectHeaderSize = 40
	rawDataOffset := uint32(coffHeaderSize + sectHeaderSize)
	relocOffset := rawDataOffset + uint32(len(rsrcBytes))
	symtabOffset := relocOffset + uint32(len(relocs)*10)

	var out bytes.Buffer
	// COFF Header (20 bytes)
	_ = binary.Write(&out, binary.LittleEndian, spec.Machine)
	_ = binary.Write(&out, binary.LittleEndian, uint16(1))             // NumberOfSections
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))             // TimeDateStamp
	_ = binary.Write(&out, binary.LittleEndian, symtabOffset)          // PointerToSymbolTable
	_ = binary.Write(&out, binary.LittleEndian, uint32(1))             // NumberOfSymbols
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))             // SizeOfOptionalHeader
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))             // Characteristics

	// Section Header ".rsrc" (40 bytes)
	var name [8]byte
	copy(name[:], ".rsrc")
	out.Write(name[:])
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))               // VirtualSize
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))               // VirtualAddress
	_ = binary.Write(&out, binary.LittleEndian, uint32(len(rsrcBytes)))  // SizeOfRawData
	_ = binary.Write(&out, binary.LittleEndian, rawDataOffset)           // PointerToRawData
	_ = binary.Write(&out, binary.LittleEndian, relocOffset)             // PointerToRelocations
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))               // PointerToLinenumbers
	_ = binary.Write(&out, binary.LittleEndian, uint16(len(relocs)))     // NumberOfRelocations
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))               // NumberOfLinenumbers
	_ = binary.Write(&out, binary.LittleEndian, uint32(0x40000040))      // CNT_INITIALIZED_DATA | MEM_READ

	// Section data
	out.Write(rsrcBytes)

	// Relocations (10 bytes each)
	for _, rOff := range relocs {
		_ = binary.Write(&out, binary.LittleEndian, rOff)         // VirtualAddress
		_ = binary.Write(&out, binary.LittleEndian, uint32(0))    // SymbolTableIndex (.rsrc)
		_ = binary.Write(&out, binary.LittleEndian, spec.RelType) // Type (ADDR32NB)
	}

	// Symbol table: 1 symbol for ".rsrc" (18 bytes)
	out.Write(name[:])
	_ = binary.Write(&out, binary.LittleEndian, uint32(0)) // Value
	_ = binary.Write(&out, binary.LittleEndian, int16(1))  // SectionNumber (1-based)
	_ = binary.Write(&out, binary.LittleEndian, uint16(0)) // Type
	out.WriteByte(3)                                       // StorageClass = IMAGE_SYM_CLASS_STATIC
	out.WriteByte(0)                                       // NumberOfAuxSymbols

	// String table (empty: 4-byte size = 4)
	_ = binary.Write(&out, binary.LittleEndian, uint32(4))
	return out.Bytes()
}

func main() {
	version := flag.String("version", "0.1.4", "Product/File version (semver)")
	iconPath := flag.String("icon", filepath.Join("packaging", "icons", "deziromenu.ico"), "Path to .ico file")
	flag.Parse()

	icoRaw, err := os.ReadFile(*iconPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "read icon %q: %v\n", *iconPath, err)
		os.Exit(1)
	}
	imgs, err := parseICO(icoRaw)
	if err != nil {
		fmt.Fprintf(os.Stderr, "parse icon %q: %v\n", *iconPath, err)
		os.Exit(1)
	}
	groupIcon := buildGroupIconData(imgs)
	fmt.Printf("Loaded %s (%d icon frames)\n", *iconPath, len(imgs))

	for _, t := range targets {
		verInfo := buildVersionInfo(*version, t)
		leaves := make([]resLeaf, 0, len(imgs)+2)
		for i, img := range imgs {
			leaves = append(leaves, resLeaf{
				TypeID: rtIcon,
				NameID: uint32(i + 1),
				LangID: langEnUS,
				Data:   img.Data,
			})
		}
		leaves = append(leaves,
			resLeaf{TypeID: rtGroupIcon, NameID: 1, LangID: langEnUS, Data: groupIcon},
			resLeaf{TypeID: rtVersion, NameID: 1, LangID: langEnUS, Data: verInfo},
		)

		for _, a := range arches {
			coff := buildRsrcCOFF(a, leaves)
			outPath := filepath.Join(t.Dir, fmt.Sprintf("rsrc_windows_%s.syso", a.GoArch))
			if err := os.WriteFile(outPath, coff, 0o644); err != nil {
				fmt.Fprintf(os.Stderr, "write %s: %v\n", outPath, err)
				os.Exit(1)
			}
			fmt.Printf("  wrote %-52s (%d bytes)\n", outPath, len(coff))
		}
	}
	fmt.Printf("Generated %d Windows resource .syso files (version %s).\n", len(targets)*len(arches), *version)
}
