package persistence

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// ExportBundle packages user configuration, manual apps, categories, overrides, and source policies
// for backup/portability (Spec §14.3).
// By design, history and indexed content text are NEVER included in ExportBundle.
type ExportBundle struct {
	SchemaVersion int                          `json:"schema_version"`
	ExportedAt    time.Time                    `json:"exported_at"`
	OriginOS      string                       `json:"origin_os"`
	AppVersion    string                       `json:"app_version"`
	Config        Config                       `json:"config"`
	Overrides     map[string]model.AppOverride `json:"overrides,omitempty"`
	ManualApps    []model.AppEntry             `json:"manual_apps,omitempty"`
	Categories    []model.AppCategory          `json:"categories,omitempty"`
	Sources       []model.Source               `json:"sources,omitempty"`
}

// ImportResult holds the normalized imported structures and counts of items marked pending-repair.
type ImportResult struct {
	Config              Config
	AppsState           AppsState
	Sources             []model.Source
	PendingRepairApps   int
	PendingRepairSource int
	CrossOSImport       bool
}

// BuildExportBundle serializes an ExportBundle to indented JSON without history or content bodies.
func BuildExportBundle(originOS string, cfg Config, apps AppsState, sources []model.Source) ([]byte, error) {
	if originOS == "" {
		originOS = runtime.GOOS
	}
	bundle := ExportBundle{
		SchemaVersion: model.ConfigSchemaVersion,
		ExportedAt:    time.Now().UTC(),
		OriginOS:      originOS,
		AppVersion:    model.AppVersion,
		Config:        cfg,
		Overrides:     apps.Overrides,
		ManualApps:    apps.ManualApps,
		Categories:    apps.Categories,
		Sources:       sources,
	}
	return json.MarshalIndent(bundle, "", "  ")
}

// ImportExportBundle parses a JSON ExportBundle for targetOS.
// On cross-OS imports (e.g. Windows -> Linux or Linux -> Windows), OS-specific paths and targets
// that cannot be resolved natively are marked PendingRepair=true and Available=false rather than
// silently reinterpreting Windows paths as Linux commands (Spec §14.3).
func ImportExportBundle(data []byte, targetOS string) (ImportResult, error) {
	if targetOS == "" {
		targetOS = runtime.GOOS
	}
	var bundle ExportBundle
	if err := json.Unmarshal(data, &bundle); err != nil {
		return ImportResult{}, fmt.Errorf("decode export bundle: %w", err)
	}
	if bundle.SchemaVersion > model.ConfigSchemaVersion {
		return ImportResult{}, fmt.Errorf("export bundle schema_version %d is newer than supported %d",
			bundle.SchemaVersion, model.ConfigSchemaVersion)
	}
	if err := bundle.Config.Validate(); err != nil {
		return ImportResult{}, fmt.Errorf("invalid config in export bundle: %w", err)
	}

	crossOS := bundle.OriginOS != "" && bundle.OriginOS != targetOS
	res := ImportResult{
		Config: bundle.Config,
		AppsState: AppsState{
			SchemaVersion: model.ConfigSchemaVersion,
			Overrides:     bundle.Overrides,
			Categories:    bundle.Categories,
		},
		CrossOSImport: crossOS,
	}
	if res.AppsState.Overrides == nil {
		res.AppsState.Overrides = make(map[string]model.AppOverride)
	}

	for _, app := range bundle.ManualApps {
		cp := app
		cp.LaunchTarget = app.LaunchTarget.Clone()
		if crossOS || isPathForeignToOS(targetPathForApp(cp), targetOS) {
			cp.Available = false
			cp.PendingRepair = true
			cp.UnavailableReason = fmt.Sprintf("imported from %s; target requires repair on %s", bundle.OriginOS, targetOS)
			res.PendingRepairApps++
		}
		res.AppsState.ManualApps = append(res.AppsState.ManualApps, cp)
	}

	for _, src := range bundle.Sources {
		cp := src
		if crossOS || isPathForeignToOS(cp.NativeRoot, targetOS) {
			cp.PendingRepair = true
			res.PendingRepairSource++
		}
		res.Sources = append(res.Sources, cp)
	}

	return res, nil
}

func targetPathForApp(a model.AppEntry) string {
	switch a.LaunchTarget.Kind {
	case model.LaunchTargetExecutable:
		if a.LaunchTarget.Executable != nil {
			return a.LaunchTarget.Executable.Path
		}
	case model.LaunchTargetShortcut:
		if a.LaunchTarget.Shortcut != nil {
			return a.LaunchTarget.Shortcut.Path
		}
	case model.LaunchTargetSystemApp:
		if a.LaunchTarget.SystemApp != nil {
			return a.LaunchTarget.SystemApp.DesktopFile
		}
	}
	return a.ExecutablePath
}

func isPathForeignToOS(p, targetOS string) bool {
	p = strings.TrimSpace(p)
	if p == "" {
		return false
	}
	looksWindows := (len(p) >= 2 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1] == ':') ||
		strings.HasPrefix(p, `\\`) ||
		strings.Contains(p, `\`)
	looksPOSIX := strings.HasPrefix(p, "/")

	if targetOS == "windows" {
		return looksPOSIX && !looksWindows
	}
	return looksWindows
}

// RedactPath replaces the user's home directory or username segments with placeholders (Spec HIS-002, §17.3).
func RedactPath(p, homeDir, username string) string {
	out := p
	if homeDir != "" {
		normHome := strings.TrimRight(homeDir, `/\`)
		if strings.HasPrefix(strings.ToLower(out), strings.ToLower(normHome)) {
			out = "<USER_HOME>" + out[len(normHome):]
		}
	}
	if username != "" && len(username) >= 2 {
		out = strings.ReplaceAll(out, `\`+username+`\`, `\<USER>\`)
		out = strings.ReplaceAll(out, `/`+username+`/`, `/<USER>/`)
	}
	return out
}

// SanitizeDiagnostics returns a privacy-safe copy of DiagnosticsSummary (Spec HIS-002, §17.3).
// Strips personal paths/queries from reasons/hints while preserving counts, states, versions, and budgets.
func SanitizeDiagnostics(in model.DiagnosticsSummary, homeDir, username string) model.DiagnosticsSummary {
	out := in
	out.Sanitized = true
	if len(in.Sources) > 0 {
		out.Sources = make([]model.IndexStatus, len(in.Sources))
		for i, st := range in.Sources {
			cp := st
			cp.Reason = RedactPath(cp.Reason, homeDir, username)
			cp.Coverage.Hint = RedactPath(cp.Coverage.Hint, homeDir, username)
			out.Sources[i] = cp
		}
	}
	if in.RecentErrorCounts != nil {
		out.RecentErrorCounts = make(map[model.ErrorCode]int, len(in.RecentErrorCounts))
		for k, v := range in.RecentErrorCounts {
			out.RecentErrorCounts[k] = v
		}
	}
	return out
}
