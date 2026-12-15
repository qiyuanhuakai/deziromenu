package persistence

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// AppsState stores user application overrides, manual entries, flat categories,
// and Launchpad folders separately from system-discovered apps (Spec APP-004, §14.2, v0.1.3).
type AppsState struct {
	GridOrder     []string                     `json:"grid_order,omitempty"`
	SchemaVersion int                          `json:"schema_version"`
	Overrides     map[string]model.AppOverride `json:"overrides"`
	ManualApps    []model.AppEntry             `json:"manual_apps"`
	Categories    []model.AppCategory          `json:"categories"`
	Folders       []model.LaunchpadFolder      `json:"folders,omitempty"`
}

// NewAppsState returns an initialized empty AppsState at the current schema version.
func NewAppsState() AppsState {
	return AppsState{
		SchemaVersion: model.ConfigSchemaVersion,
		Overrides:     make(map[string]model.AppOverride),
		ManualApps:    nil,
		Categories:    nil,
		Folders:       nil,
	}
}

// LoadAppsState reads AppsState from path (returning an empty state if absent).
func LoadAppsState(path string) (AppsState, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return NewAppsState(), nil
		}
		return AppsState{}, fmt.Errorf("read apps state %q: %w", path, err)
	}
	var st AppsState
	if err := json.Unmarshal(raw, &st); err != nil {
		return AppsState{}, fmt.Errorf("decode apps state %q: %w", path, err)
	}
	if st.SchemaVersion > model.ConfigSchemaVersion {
		return AppsState{}, fmt.Errorf("apps state schema_version %d is newer than supported %d",
			st.SchemaVersion, model.ConfigSchemaVersion)
	}
	if st.SchemaVersion == 0 {
		st.SchemaVersion = model.ConfigSchemaVersion
	}
	if st.Overrides == nil {
		st.Overrides = make(map[string]model.AppOverride)
	}
	for i := range st.Folders {
		st.Folders[i].Size = model.NormalizeFolderSize(st.Folders[i].Size)
	}
	return st, nil
}

// SaveAppsState atomically persists AppsState to path.
func SaveAppsState(path string, st AppsState) error {
	if st.SchemaVersion == 0 {
		st.SchemaVersion = model.ConfigSchemaVersion
	}
	if st.SchemaVersion > model.ConfigSchemaVersion {
		return fmt.Errorf("apps state schema_version %d is newer than supported %d",
			st.SchemaVersion, model.ConfigSchemaVersion)
	}
	if st.Overrides == nil {
		st.Overrides = make(map[string]model.AppOverride)
	}
	for i := range st.Folders {
		st.Folders[i].Size = model.NormalizeFolderSize(st.Folders[i].Size)
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("encode apps state: %w", err)
	}
	return WriteFileAtomic(path, data, 0o600)
}
