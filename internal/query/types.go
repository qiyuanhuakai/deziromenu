package query

import (
	"path"
	"sort"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// TypeRegistryVersion tracks revisions of the extension-to-TypeGroup table (Spec QRY-002).
const TypeRegistryVersion = 2

// FileClassification holds both the longest-registered compound extension and the final single extension.
type FileClassification struct {
	TypeGroup   model.TypeGroup
	CompoundExt string // Longest registered suffix (e.g. "tar.gz"), lowercase without leading dot
	LastExt     string // Final single suffix (e.g. "gz"), lowercase without leading dot
}

// typeExtTable maps lowercase extensions (including compound suffixes) to TypeGroup.
var typeExtTable = map[string]model.TypeGroup{
	// Compound extensions (longest match wins for classification)
	"tar.gz":   model.TypeGroupArchive,
	"tar.bz2":  model.TypeGroupArchive,
	"tar.xz":   model.TypeGroupArchive,
	"tar.zst":  model.TypeGroupArchive,
	"tar.lz4":  model.TypeGroupArchive,
	"tar.lz":   model.TypeGroupArchive,
	"tar.lzma": model.TypeGroupArchive,
	"d.ts":     model.TypeGroupCode,
	"d.mts":    model.TypeGroupCode,
	"d.cts":    model.TypeGroupCode,
	"spec.ts":  model.TypeGroupCode,
	"test.ts":  model.TypeGroupCode,
	"spec.js":  model.TypeGroupCode,
	"test.js":  model.TypeGroupCode,

	// Documents
	"txt":      model.TypeGroupDocument,
	"md":       model.TypeGroupDocument,
	"markdown": model.TypeGroupDocument,
	"mdown":    model.TypeGroupDocument,
	"mdwn":     model.TypeGroupDocument,
	"mkd":      model.TypeGroupDocument,
	"typ":      model.TypeGroupDocument,
	"typst":    model.TypeGroupDocument,
	"rst":      model.TypeGroupDocument,
	"adoc":     model.TypeGroupDocument,
	"pdf":      model.TypeGroupDocument,
	"doc":      model.TypeGroupDocument,
	"docx":     model.TypeGroupDocument,
	"docm":     model.TypeGroupDocument,
	"xls":      model.TypeGroupDocument,
	"xlsx":     model.TypeGroupDocument,
	"xlsm":     model.TypeGroupDocument,
	"ppt":      model.TypeGroupDocument,
	"pptx":     model.TypeGroupDocument,
	"pptm":     model.TypeGroupDocument,
	"odt":      model.TypeGroupDocument,
	"ods":      model.TypeGroupDocument,
	"odp":      model.TypeGroupDocument,
	"rtf":      model.TypeGroupDocument,
	"csv":      model.TypeGroupDocument,
	"tsv":      model.TypeGroupDocument,
	"epub":     model.TypeGroupDocument,
	"log":      model.TypeGroupDocument,
	"org":      model.TypeGroupDocument,
	"tex":      model.TypeGroupDocument,

	// Images
	"png":  model.TypeGroupImage,
	"jpg":  model.TypeGroupImage,
	"jpeg": model.TypeGroupImage,
	"gif":  model.TypeGroupImage,
	"webp": model.TypeGroupImage,
	"bmp":  model.TypeGroupImage,
	"svg":  model.TypeGroupImage,
	"ico":  model.TypeGroupImage,
	"tif":  model.TypeGroupImage,
	"tiff": model.TypeGroupImage,
	"avif": model.TypeGroupImage,
	"heic": model.TypeGroupImage,
	"heif": model.TypeGroupImage,
	"psd":  model.TypeGroupImage,
	"raw":  model.TypeGroupImage,
	"cr2":  model.TypeGroupImage,
	"nef":  model.TypeGroupImage,

	// Audio
	"mp3":  model.TypeGroupAudio,
	"wav":  model.TypeGroupAudio,
	"flac": model.TypeGroupAudio,
	"aac":  model.TypeGroupAudio,
	"ogg":  model.TypeGroupAudio,
	"opus": model.TypeGroupAudio,
	"m4a":  model.TypeGroupAudio,
	"wma":  model.TypeGroupAudio,
	"aiff": model.TypeGroupAudio,
	"mid":  model.TypeGroupAudio,
	"midi": model.TypeGroupAudio,

	// Video
	"mp4":  model.TypeGroupVideo,
	"mkv":  model.TypeGroupVideo,
	"avi":  model.TypeGroupVideo,
	"mov":  model.TypeGroupVideo,
	"wmv":  model.TypeGroupVideo,
	"flv":  model.TypeGroupVideo,
	"webm": model.TypeGroupVideo,
	"m4v":  model.TypeGroupVideo,
	"mpg":  model.TypeGroupVideo,
	"mpeg": model.TypeGroupVideo,
	"ts":   model.TypeGroupCode, // TypeScript is primary for .ts; video transport streams use .m2ts/.mts
	"m2ts": model.TypeGroupVideo,
	"3gp":  model.TypeGroupVideo,

	// Code & Config
	"go":     model.TypeGroupCode,
	"rs":     model.TypeGroupCode,
	"py":     model.TypeGroupCode,
	"pyw":    model.TypeGroupCode,
	"js":     model.TypeGroupCode,
	"mjs":    model.TypeGroupCode,
	"cjs":    model.TypeGroupCode,
	"jsx":    model.TypeGroupCode,
	"tsx":    model.TypeGroupCode,
	"mts":    model.TypeGroupCode,
	"cts":    model.TypeGroupCode,
	"c":      model.TypeGroupCode,
	"h":      model.TypeGroupCode,
	"cc":     model.TypeGroupCode,
	"cpp":    model.TypeGroupCode,
	"cxx":    model.TypeGroupCode,
	"hpp":    model.TypeGroupCode,
	"hh":     model.TypeGroupCode,
	"cs":     model.TypeGroupCode,
	"java":   model.TypeGroupCode,
	"kt":     model.TypeGroupCode,
	"kts":    model.TypeGroupCode,
	"swift":  model.TypeGroupCode,
	"rb":     model.TypeGroupCode,
	"php":    model.TypeGroupCode,
	"lua":    model.TypeGroupCode,
	"zig":    model.TypeGroupCode,
	"sh":     model.TypeGroupCode,
	"bash":   model.TypeGroupCode,
	"zsh":    model.TypeGroupCode,
	"fish":   model.TypeGroupCode,
	"ps1":    model.TypeGroupCode,
	"psm1":   model.TypeGroupCode,
	"bat":    model.TypeGroupCode,
	"cmd":    model.TypeGroupCode,
	"html":   model.TypeGroupCode,
	"htm":    model.TypeGroupCode,
	"css":    model.TypeGroupCode,
	"scss":   model.TypeGroupCode,
	"sass":   model.TypeGroupCode,
	"less":   model.TypeGroupCode,
	"xml":    model.TypeGroupCode,
	"json":   model.TypeGroupCode,
	"jsonc":  model.TypeGroupCode,
	"jsonl":  model.TypeGroupCode,
	"yaml":   model.TypeGroupCode,
	"yml":    model.TypeGroupCode,
	"toml":   model.TypeGroupCode,
	"ini":    model.TypeGroupCode,
	"cfg":    model.TypeGroupCode,
	"conf":   model.TypeGroupCode,
	"sql":    model.TypeGroupCode,
	"proto":  model.TypeGroupCode,
	"vue":    model.TypeGroupCode,
	"svelte": model.TypeGroupCode,
	"dart":   model.TypeGroupCode,
	"r":      model.TypeGroupCode,
	"scala":  model.TypeGroupCode,
	"ex":     model.TypeGroupCode,
	"exs":    model.TypeGroupCode,
	"erl":    model.TypeGroupCode,
	"hs":     model.TypeGroupCode,
	"ml":     model.TypeGroupCode,
	"cmake":  model.TypeGroupCode,
	"mk":     model.TypeGroupCode,

	// Archives
	"zip":  model.TypeGroupArchive,
	"tar":  model.TypeGroupArchive,
	"gz":   model.TypeGroupArchive,
	"tgz":  model.TypeGroupArchive,
	"bz2":  model.TypeGroupArchive,
	"tbz2": model.TypeGroupArchive,
	"xz":   model.TypeGroupArchive,
	"txz":  model.TypeGroupArchive,
	"zst":  model.TypeGroupArchive,
	"7z":   model.TypeGroupArchive,
	"rar":  model.TypeGroupArchive,
	"cab":  model.TypeGroupArchive,
	"iso":  model.TypeGroupArchive,
	"deb":  model.TypeGroupArchive,
	"rpm":  model.TypeGroupArchive,
	"apk":  model.TypeGroupArchive,
	"jar":  model.TypeGroupArchive,
	"war":  model.TypeGroupArchive,

	// Application entries / executables / shortcuts
	"exe":      model.TypeGroupApp,
	"msi":      model.TypeGroupApp,
	"msix":     model.TypeGroupApp,
	"appx":     model.TypeGroupApp,
	"lnk":      model.TypeGroupApp,
	"desktop":  model.TypeGroupApp,
	"appimage": model.TypeGroupApp,
	"com":      model.TypeGroupApp,
	"scr":      model.TypeGroupApp,
}

// Only try compounds with the observed final extension, longest first.
var compoundByLast = make(map[string][]string)

func init() {
	var compoundExtsOrdered []string
	for ext := range typeExtTable {
		if strings.Contains(ext, ".") {
			compoundExtsOrdered = append(compoundExtsOrdered, ext)
		}
	}
	sort.Slice(compoundExtsOrdered, func(i, j int) bool {
		if len(compoundExtsOrdered[i]) != len(compoundExtsOrdered[j]) {
			return len(compoundExtsOrdered[i]) > len(compoundExtsOrdered[j])
		}
		return compoundExtsOrdered[i] < compoundExtsOrdered[j]
	})
	for _, ext := range compoundExtsOrdered {
		last := ext[strings.LastIndexByte(ext, '.')+1:]
		compoundByLast[last] = append(compoundByLast[last], ext)
	}
}

// ParseTypeGroup parses English or Chinese type group aliases into a canonical model.TypeGroup.
func ParseTypeGroup(raw string) (model.TypeGroup, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "document", "doc", "docs", "文档":
		return model.TypeGroupDocument, true
	case "image", "img", "images", "pic", "picture", "图片":
		return model.TypeGroupImage, true
	case "audio", "sound", "music", "音频":
		return model.TypeGroupAudio, true
	case "video", "movie", "视频":
		return model.TypeGroupVideo, true
	case "code", "src", "source", "代码":
		return model.TypeGroupCode, true
	case "archive", "zip", "compressed", "压缩包":
		return model.TypeGroupArchive, true
	case "app", "application", "apps", "应用", "应用入口":
		return model.TypeGroupApp, true
	case "folder", "dir", "directory", "文件夹":
		return model.TypeGroupFolder, true
	case "other", "misc", "其他":
		return model.TypeGroupOther, true
	default:
		return "", false
	}
}

// ClassifyFile classifies a filename (or full path) using case-insensitive extension lookup
// without mutating path identity. Longest registered compound extension wins (e.g. tar.gz),
// while LastExt retains the final segment (e.g. gz) for explicit ext: queries (Spec QRY-002).
func ClassifyFile(nameOrPath string, isDir bool) FileClassification {
	if isDir {
		return FileClassification{TypeGroup: model.TypeGroupFolder}
	}
	base := extractBaseName(nameOrPath)
	// Leading-dot dotfiles with no other dot (e.g. ".gitignore") have no extension.
	if base == "" || base == "." || base == ".." {
		return FileClassification{TypeGroup: model.TypeGroupOther}
	}
	// Locate separators before lowercasing. A long or mixed-case basename
	// need not be copied just to look up a short suffix.
	base = strings.TrimPrefix(base, ".")
	dotIdx := strings.LastIndexByte(base, '.')
	if dotIdx < 0 || dotIdx == len(base)-1 {
		return FileClassification{TypeGroup: model.TypeGroupOther}
	}

	lastExt := strings.ToLower(base[dotIdx+1:])

	// Check only compounds ending with this extension, longest first.
	for _, cext := range compoundByLast[lastExt] {
		if hasCompoundSuffix(base, cext) {
			return FileClassification{
				TypeGroup:   typeExtTable[cext],
				CompoundExt: cext,
				LastExt:     lastExt,
			}
		}
	}

	if tg, ok := typeExtTable[lastExt]; ok {
		return FileClassification{
			TypeGroup:   tg,
			CompoundExt: lastExt,
			LastExt:     lastExt,
		}
	}
	return FileClassification{
		TypeGroup:   model.TypeGroupOther,
		CompoundExt: lastExt,
		LastExt:     lastExt,
	}
}

// MatchExtension reports whether nameOrPath matches requestedExt (case-insensitive, with or without leading dot).
// Matches either the compound extension (e.g. "tar.gz") or the final single extension (e.g. "gz") per Spec QRY-002.
func MatchExtension(nameOrPath string, isDir bool, requestedExt string) bool {
	if isDir {
		return false
	}
	want := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(requestedExt), "."))
	if want == "" {
		return false
	}
	base := strings.TrimPrefix(extractBaseName(nameOrPath), ".")
	dot := strings.LastIndexByte(base, '.')
	if dot < 0 || dot == len(base)-1 {
		return false
	}
	if strings.Contains(want, ".") {
		return hasCompoundSuffix(base, want)
	}
	return strings.ToLower(base[dot+1:]) == want
}

// Use dot boundaries instead of measuring the folded suffix in bytes.
// Unicode lowercasing can change its width (e.g. İ).
func hasCompoundSuffix(base, want string) bool {
	dot := len(base)
	for n := strings.Count(want, "."); n >= 0; n-- {
		dot = strings.LastIndexByte(base[:dot], '.')
		if dot <= 0 {
			return false
		}
	}
	return strings.ToLower(base[dot+1:]) == want
}

// extractBaseName splits on '/' and '\' only for extension inspection without rewriting original paths.
func extractBaseName(p string) string {
	idx := strings.LastIndexAny(p, `/\`)
	if idx >= 0 {
		return p[idx+1:]
	}
	return path.Base(p)
}

// CandidateExtensions returns a superset of the final extensions for a
// group selection. A nil result means no safe extension restriction.
// Compound suffixes and dotfiles are always verified by MatchesFilters.
func CandidateExtensions(groups []model.TypeGroup) []string {
	if len(groups) == 0 {
		return nil
	}
	allowed := map[model.TypeGroup]bool{}
	for _, g := range groups {
		if g == model.TypeGroupFolder || g == model.TypeGroupOther {
			return nil
		}
		allowed[g] = true
	}
	seen := map[string]bool{}
	var out []string
	for name, g := range typeExtTable {
		if !allowed[g] {
			continue
		}
		ext := name[strings.LastIndexByte(name, '.')+1:]
		if !seen[ext] {
			out = append(out, ext)
			seen[ext] = true
		}
	}
	sort.Strings(out)
	return out
}
