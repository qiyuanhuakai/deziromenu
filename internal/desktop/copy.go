package desktop

import (
	"fmt"
	"net/url"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// FormatCopyPayload produces the exact clipboard text for copy actions per Spec ACT-002:
//   - ActionCopyPath: raw native filesystem path with NO shell quotes; rejects non-UTF-8 native bytes cleanly.
//   - ActionCopyAppID: OS application identifier (e.g. Windows AppsFolder AUMID or Linux .desktop ID).
//   - ActionCopyURI: RFC 8089 file:// URI with percent-encoding.
//   - ActionCopyQuotedPath: explicitly quoted path when the user selects that menu option.
func FormatCopyPayload(action model.ActionKind, nativePath string, nativeBytes []byte, appID string) (string, error) {
	switch action {
	case model.ActionCopyAppID:
		id := strings.TrimSpace(appID)
		if id == "" {
			return "", model.NewError(model.ErrActionUnsupported, "target has no application identifier to copy")
		}
		return id, nil

	case model.ActionCopyPath:
		p, err := validatedUTF8Path(nativePath, nativeBytes)
		if err != nil {
			return "", err
		}
		if isVirtualAppsFolderPath(p) {
			return "", model.NewError(model.ErrActionUnsupported, "virtual AppsFolder entry has no filesystem path; use Copy App ID instead")
		}
		return p, nil

	case model.ActionCopyURI:
		p, err := validatedUTF8Path(nativePath, nativeBytes)
		if err != nil {
			return "", err
		}
		if isVirtualAppsFolderPath(p) {
			return "", model.NewError(model.ErrActionUnsupported, "virtual AppsFolder entry cannot be formatted as a file URI")
		}
		return pathToFileURI(p), nil

	case model.ActionCopyQuotedPath:
		p, err := validatedUTF8Path(nativePath, nativeBytes)
		if err != nil {
			return "", err
		}
		if isVirtualAppsFolderPath(p) {
			return "", model.NewError(model.ErrActionUnsupported, "virtual AppsFolder entry has no filesystem path; use Copy App ID instead")
		}
		return quoteNativePath(p), nil

	default:
		return "", model.NewError(model.ErrActionUnsupported, fmt.Sprintf("unsupported copy action %q", action))
	}
}

// validatedUTF8Path ensures non-UTF-8 Linux native paths are never silently corrupted into replacement characters (Spec ACT-002).
func validatedUTF8Path(nativePath string, nativeBytes []byte) (string, error) {
	if len(nativeBytes) > 0 {
		if !utf8.Valid(nativeBytes) {
			return "", model.NewError(model.ErrActionUnsupported,
				"native path contains non-UTF-8 bytes and cannot be losslessly copied as Unicode clipboard text")
		}
		return string(nativeBytes), nil
	}
	if nativePath == "" {
		return "", model.NewError(model.ErrActionUnsupported, "target has no filesystem path to copy")
	}
	if !utf8.ValidString(nativePath) {
		return "", model.NewError(model.ErrActionUnsupported,
			"native path is not valid UTF-8 and cannot be losslessly copied as Unicode clipboard text")
	}
	return nativePath, nil
}

func isVirtualAppsFolderPath(p string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(p)), "shell:appsfolder")
}

func pathToFileURI(p string) string {
	// Windows drive letter path (e.g. C:\Work\file.txt or C:/Work/file.txt -> file:///C:/Work/file.txt).
	// Explicitly normalize '\' to '/' here instead of relying on filepath.ToSlash (which is a no-op on Linux).
	if len(p) >= 2 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1] == ':' &&
		(len(p) == 2 || p[2] == '\\' || p[2] == '/') {
		slashPath := strings.ReplaceAll(p, `\`, "/")
		u := url.URL{Scheme: "file", Path: "/" + slashPath}
		return u.String()
	}
	// UNC path (\\server\share\file or //server/share/file).
	if strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") {
		slashPath := strings.ReplaceAll(p, `\`, "/")
		trimmed := strings.TrimPrefix(slashPath, "//")
		parts := strings.SplitN(trimmed, "/", 2)
		host := parts[0]
		rest := ""
		if len(parts) == 2 {
			rest = "/" + parts[1]
		}
		u := url.URL{Scheme: "file", Host: host, Path: rest}
		return u.String()
	}
	// POSIX paths: preserve literal backslashes in filenames (PORT-002 / AC-QRY-02).
	u := url.URL{Scheme: "file", Path: p}
	return u.String()
}

func quoteNativePath(p string) string {
	if runtime.GOOS == "windows" || (len(p) >= 2 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1] == ':') {
		escaped := strings.ReplaceAll(p, `"`, `\"`)
		return `"` + escaped + `"`
	}
	// POSIX single-quote escaping: safe against spaces, $, ;, quotes, leading dashes.
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}
