package extractor

import (
	"bytes"
	"path/filepath"
	"strings"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// Extractor version strings. Bumping an extractor version selectively invalidates only documents
// extracted by that extractor (Spec §17.1, TXT-005).
const (
	ExtractorIDText  = "deziromenu.text"
	ExtractorIDHTML  = "deziromenu.html"
	ExtractorIDPDF   = "deziromenu.pdf"
	ExtractorIDOOXML = "deziromenu.ooxml"

	ExtractorVerText  = "1.0.0"
	ExtractorVerHTML  = "1.0.0"
	ExtractorVerPDF   = "1.0.0"
	ExtractorVerOOXML = "1.0.0"
)

var plainTextExtensions = []string{
	".txt", ".md", ".markdown", ".rst", ".log", ".csv", ".tsv",
	".json", ".jsonl", ".ndjson", ".yaml", ".yml", ".toml", ".ini", ".cfg", ".conf", ".properties",
	".xml", ".xsd", ".xsl", ".sql", ".graphql", ".gql", ".proto",
	".go", ".mod", ".sum", ".rs", ".py", ".pyi", ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx",
	".java", ".kt", ".kts", ".scala", ".groovy", ".gradle",
	".c", ".h", ".cc", ".cpp", ".cxx", ".hpp", ".hh", ".cs", ".fs",
	".rb", ".php", ".pl", ".pm", ".lua", ".r", ".swift", ".m", ".mm", ".dart", ".zig", ".nim",
	".sh", ".bash", ".zsh", ".fish", ".ps1", ".psm1", ".psd1", ".bat", ".cmd",
	".css", ".scss", ".sass", ".less", ".vue", ".svelte",
	".tf", ".tfvars", ".hcl", ".nix", ".cmake", ".mk", ".makefile", ".dockerfile",
	".env", ".gitignore", ".gitattributes", ".editorconfig", ".npmrc",
	".tex", ".bib", ".org", ".adoc", ".diff", ".patch",
}

var htmlExtensions = []string{".html", ".htm", ".xhtml"}

var pdfExtensions = []string{".pdf"}

var ooxmlExtensions = []string{".docx", ".xlsx", ".pptx", ".docm", ".xlsm", ".pptm"}

var unsupportedArchiveExtensions = []string{
	".zip", ".7z", ".rar", ".tar", ".gz", ".tgz", ".bz2", ".xz", ".zst", ".cab", ".iso", ".jar", ".war", ".ear", ".apk", ".ipa",
}

var unsupportedLegacyOfficeExtensions = []string{
	".doc", ".xls", ".ppt", ".pps", ".dot", ".xlt", ".pot",
}

var unsupportedMediaExtensions = []string{
	// Images
	".png", ".jpg", ".jpeg", ".gif", ".bmp", ".webp", ".ico", ".tif", ".tiff", ".heic", ".avif", ".psd", ".raw",
	// Audio
	".mp3", ".wav", ".flac", ".aac", ".ogg", ".opus", ".m4a", ".wma", ".midi", ".mid",
	// Video
	".mp4", ".mkv", ".avi", ".mov", ".wmv", ".flv", ".webm", ".m4v", ".mpeg", ".mpg", ".3gp",
	// Executables / binaries / databases / fonts
	".exe", ".dll", ".so", ".dylib", ".sys", ".msi", ".deb", ".rpm", ".dmg", ".bin", ".obj", ".o", ".a", ".lib", ".pdb",
	".sqlite", ".sqlite3", ".db", ".mdb", ".accdb", ".wasm", ".pyc", ".class",
	".ttf", ".otf", ".woff", ".woff2", ".eot",
}

var unsupportedP1DocumentExtensions = []string{
	".odt", ".ods", ".odp", ".epub", ".rtf", ".eml", ".msg", ".mbox",
}

var knownTextBasenames = map[string]bool{
	"readme": true, "license": true, "licence": true, "notice": true, "authors": true,
	"changelog": true, "changes": true, "contributing": true, "makefile": true,
	"dockerfile": true, "vagrantfile": true, "gemfile": true, "rakefile": true,
	"procfile": true, "justfile": true, "cmakelists.txt": true,
}

var (
	registeredFormats []FormatSpec
	extToFormat       map[string]FormatSpec
)

func init() {
	registeredFormats = []FormatSpec{
		{
			FormatID:         "plain_text",
			Group:            "text",
			Extensions:       append([]string(nil), plainTextExtensions...),
			ExtractorID:      ExtractorIDText,
			ExtractorVersion: ExtractorVerText,
			Supported:        true,
			Container:        false,
			SupportsLines:    true,
			Notes:            "UTF-8, BOM UTF-8, BOM UTF-16 LE/BE, plus explicit directory-configured encodings; 1-based source line numbers",
		},
		{
			FormatID:         "html",
			Group:            "html",
			Extensions:       append([]string(nil), htmlExtensions...),
			ExtractorID:      ExtractorIDHTML,
			ExtractorVersion: ExtractorVerHTML,
			Supported:        true,
			Container:        false,
			SupportsLines:    false,
			Notes:            "Readable text only; strips scripts/styles/tags and decodes entities with zero script execution or network access",
		},
		{
			FormatID:         "pdf",
			Group:            "pdf",
			Extensions:       append([]string(nil), pdfExtensions...),
			ExtractorID:      ExtractorIDPDF,
			ExtractorVersion: ExtractorVerPDF,
			Supported:        true,
			Container:        true,
			SupportsLines:    false,
			Notes:            "Text layer only (no OCR); verifiable page numbers; classifies encrypted, scanned/image-only, corrupted, and undecodable files",
		},
		{
			FormatID:         "ooxml",
			Group:            "ooxml",
			Extensions:       append([]string(nil), ooxmlExtensions...),
			ExtractorID:      ExtractorIDOOXML,
			ExtractorVersion: ExtractorVerOOXML,
			Supported:        true,
			Container:        true,
			SupportsLines:    false,
			Notes:            "DOCX/XLSX/PPTX and macro-enabled DOCM/XLSM/PPTM XML text only (macros are never executed); verifiable sheet/slide/section metadata",
		},
		{
			FormatID:   "legacy_office",
			Group:      "unsupported",
			Extensions: append([]string(nil), unsupportedLegacyOfficeExtensions...),
			Supported:  false,
			Notes:      "Legacy binary Office formats (DOC/XLS/PPT) are not supported for content indexing in v1",
		},
		{
			FormatID:   "archives",
			Group:      "unsupported",
			Extensions: append([]string(nil), unsupportedArchiveExtensions...),
			Supported:  false,
			Notes:      "Arbitrary archives are never unpacked for content indexing",
		},
		{
			FormatID:   "media_and_binaries",
			Group:      "unsupported",
			Extensions: append([]string(nil), unsupportedMediaExtensions...),
			Supported:  false,
			Notes:      "Images, audio, video, fonts, databases, and binaries are filename-searchable only",
		},
		{
			FormatID:   "p1_documents",
			Group:      "unsupported",
			Extensions: append([]string(nil), unsupportedP1DocumentExtensions...),
			Supported:  false,
			Notes:      "ODF/EPUB/RTF/Email formats are deferred to P1",
		},
	}

	extToFormat = make(map[string]FormatSpec, 160)
	for _, spec := range registeredFormats {
		for _, ext := range spec.Extensions {
			extToFormat[strings.ToLower(ext)] = spec
		}
	}
}

// SupportedFormats returns a copy of the complete format registry (both supported P0 formats
// and explicitly declared unsupported categories) for capability reporting (Spec TXT-002).
func SupportedFormats() []FormatSpec {
	out := make([]FormatSpec, len(registeredFormats))
	for i, s := range registeredFormats {
		s.Extensions = append([]string(nil), s.Extensions...)
		out[i] = s
	}
	return out
}

// ModelFormatCapabilities converts the registry into model.FormatCapability entries for IPC hello.
func ModelFormatCapabilities() []model.FormatCapability {
	out := make([]model.FormatCapability, len(registeredFormats))
	for i, s := range registeredFormats {
		out[i] = s.ToModel()
	}
	return out
}

// LowerExtension extracts the lowercase final extension (including leading dot) from a path.
func LowerExtension(path string) string {
	base := filepath.Base(path)
	// Handle both separators on cross-platform paths.
	if idx := strings.LastIndexAny(base, `/\`); idx >= 0 {
		base = base[idx+1:]
	}
	dot := strings.LastIndexByte(base, '.')
	if dot <= 0 || dot == len(base)-1 {
		return ""
	}
	return strings.ToLower(base[dot:])
}

// LookupFormat resolves a file path (and optional sniff head) against the strict format registry.
// Arbitrary ZIPs, images, audio/video, legacy DOC/XLS/PPT, and unregistered binary files
// return (spec, false) with Supported=false so callers report StatusFormatUnsupported.
func LookupFormat(path string, head []byte, allowedGroups []string) (FormatSpec, bool) {
	ext := LowerExtension(path)
	if ext != "" {
		spec, ok := extToFormat[ext]
		if !ok {
			// Unknown extension: never unpack containers or binary blobs!
			if hasBinaryOrArchiveMagic(head) {
				return FormatSpec{
					FormatID:  "unknown_binary",
					Group:     "unsupported",
					Supported: false,
					Notes:     "unregistered binary or archive format",
				}, false
			}
			// If head is provided and clearly non-binary, or no head yet, check plain text only for
			// clearly textual unknown extensions? Spec TXT-002 requires explicit format registry;
			// unknown extensions that don't look binary can be treated as plain_text ONLY if head
			// is non-binary and text group is allowed, EXCEPT known binary/archive magic is blocked.
			if len(head) > 0 && !looksBinary(head) {
				spec = registeredFormats[0] // plain_text
			} else {
				return FormatSpec{
					FormatID:  "unknown",
					Group:     "unsupported",
					Supported: false,
					Notes:     "unregistered format",
				}, false
			}
		}
		if !spec.Supported {
			return spec, false
		}
		if !groupAllowed(spec.Group, allowedGroups) {
			spec.Supported = false
			spec.Notes = "format group disabled by policy"
			return spec, false
		}
		return spec, true
	}

	// Extensionless file: check known text basenames or safe non-binary text sniff.
	// NEVER sniff ZIP magic as OOXML for extensionless files (prevents unpacking arbitrary ZIPs).
	base := strings.ToLower(filepath.Base(path))
	if hasBinaryOrArchiveMagic(head) {
		return FormatSpec{
			FormatID:  "unknown_binary",
			Group:     "unsupported",
			Supported: false,
			Notes:     "binary or archive magic bytes without registered format",
		}, false
	}
	if knownTextBasenames[base] || (len(head) > 0 && !looksBinary(head)) {
		spec := registeredFormats[0] // plain_text
		if !groupAllowed(spec.Group, allowedGroups) {
			spec.Supported = false
			spec.Notes = "format group disabled by policy"
			return spec, false
		}
		return spec, true
	}
	return FormatSpec{
		FormatID:  "unknown",
		Group:     "unsupported",
		Supported: false,
		Notes:     "extensionless file with unsupported format",
	}, false
}

func groupAllowed(group string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, g := range allowed {
		if strings.EqualFold(strings.TrimSpace(g), group) {
			return true
		}
	}
	return false
}

// ValidateMagic verifies that a container's leading bytes match its registered format's magic number.
func ValidateMagic(spec FormatSpec, head []byte) bool {
	switch spec.FormatID {
	case "pdf":
		return bytes.HasPrefix(head, []byte("%PDF-"))
	case "ooxml":
		// ZIP local file header, empty archive EOCD, or spanned archive marker.
		return bytes.HasPrefix(head, []byte("PK\x03\x04")) ||
			bytes.HasPrefix(head, []byte("PK\x05\x06")) ||
			bytes.HasPrefix(head, []byte("PK\x07\x08"))
	default:
		return true
	}
}

func hasBinaryOrArchiveMagic(head []byte) bool {
	if len(head) < 2 {
		return false
	}
	magics := [][]byte{
		[]byte("PK\x03\x04"),             // ZIP
		[]byte("PK\x05\x06"),             // empty ZIP
		{0x1F, 0x8B},                     // GZIP
		[]byte("7z\xBC\xAF\x27\x1C"),     // 7z
		[]byte("Rar!\x1A\x07"),           // RAR
		[]byte("%PDF-"),                  // PDF without .pdf ext
		{0x89, 'P', 'N', 'G', '\r', '\n'}, // PNG
		{0xFF, 0xD8, 0xFF},               // JPEG
		[]byte("GIF87a"),
		[]byte("GIF89a"),
		[]byte("\x7FELF"),                // ELF
		[]byte("MZ"),                     // PE/EXE (only if binary follows; checked conservatively)
		{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}, // Legacy OLE/CFB (.doc/.xls/.ppt)
		[]byte("SQLite format 3\x00"),
	}
	for _, m := range magics {
		if bytes.Equal(m, []byte("MZ")) {
			// Avoid false positives on plain text starting with "MZ": require NUL in head too.
			if bytes.HasPrefix(head, m) && bytes.IndexByte(head, 0) >= 0 {
				return true
			}
			continue
		}
		if bytes.HasPrefix(head, m) {
			return true
		}
	}
	return false
}

func looksBinary(head []byte) bool {
	if _, n := sniffBOM(head); n > 0 {
		return false
	}
	limit := len(head)
	if limit > BinarySniffWindowBytes {
		limit = BinarySniffWindowBytes
	}
	for i := 0; i < limit; i++ {
		if head[i] == 0 {
			return true
		}
	}
	return false
}
