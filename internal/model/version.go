package model

import "runtime"

// Project identity constants fixed per M0 contract and bumped for v0.0.1 release.
const (
	AppName             = "DeziroMenu"
	AppID               = "io.deziro.DeziroMenu"
	LinuxXDGDirName     = "deziro-menu"
	WindowsDataDirName  = "DeziroMenu"
	AppVersion          = "0.1.4"
	ProtocolVersion     = 1
	ConfigSchemaVersion = 1
	IndexFormatVersion  = 2
	SeekfsBaseline      = "v1.12.1 (05bfa9e71b4e9c8cb0dc1dabffded9110f3431ef)"
	ForkVersion         = "deziromenu-fork-0.1"
)

// VersionInfo reports the three independently versioned schemas plus build/fork metadata (Spec §17.1).
type VersionInfo struct {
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
	return VersionInfo{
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
