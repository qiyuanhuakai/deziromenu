package model

import (
	"runtime"
	"strings"
)

// IndexFormatVersion is the local DZN2 schema version. The managed seekfs
// service owns its own on-disk version and migration policy.
const (
	AppName             = "DeziroMenu"
	AppID               = "io.deziro.DeziroMenu"
	LinuxXDGDirName     = "deziro-menu"
	WindowsDataDirName  = "DeziroMenu"
	AppVersion          = "0.2.0-alpha.11"
	ProtocolVersion     = 1
	ConfigSchemaVersion = 1
	IndexFormatVersion  = 2
	SeekfsBaseline      = "v1.12.1 (05bfa9e71b4e9c8cb0dc1dabffded9110f3431ef)"
	ForkVersion         = "deziromenu-fork-0.1"
)

// VersionInfo reports the three independently versioned schemas plus build/fork metadata (Spec §17.1).
type VersionInfo struct {
	Backend             string `json:"backend,omitempty"`
	AppName             string `json:"app_name"`
	AppID               string `json:"app_id"`
	AppVersion          string `json:"app_version"`
	ProtocolVersion     int    `json:"protocol_version"`
	ConfigSchemaVersion int    `json:"config_schema_version"`
	IndexFormatVersion  int    `json:"index_format_version"`
	SeekfsBaseline      string `json:"seekfs_baseline"`
	ForkVersion         string `json:"fork_version"`
	GoVersion           string `json:"go_version"`
	Platform            string `json:"platform"`
	Arch                string `json:"arch"`
}

// CurrentVersionInfo builds VersionInfo for the running binary.
func CurrentVersionInfo() VersionInfo {
	backend := "DZN2"
	if runtime.GOOS == "windows" {
		backend = "seekfs"
	}
	return VersionInfo{
		Backend:             backend,
		AppName:             AppName,
		AppID:               AppID,
		AppVersion:          AppVersion,
		ProtocolVersion:     ProtocolVersion,
		ConfigSchemaVersion: ConfigSchemaVersion,
		IndexFormatVersion:  IndexFormatVersion,
		SeekfsBaseline:      SeekfsBaseline,
		ForkVersion:         ForkVersion,
		GoVersion:           runtime.Version(),
		Platform:            runtime.GOOS,
		Arch:                runtime.GOARCH,
	}
}

// BackendLabel also works for a v1 peer that predates the backend field.
func (v VersionInfo) BackendLabel() string {
	if v.Backend == "seekfs" || v.Backend == "" && v.Platform == "windows" {
		return "seekfs " + strings.SplitN(v.SeekfsBaseline, " ", 2)[0]
	}
	return "DZN2"
}
