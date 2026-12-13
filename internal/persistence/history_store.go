package persistence

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

const defaultMaxRankingStats = 500

// HistoryState is the bounded on-disk representation of search history, recent items, and usage stats (Spec §10).
// Content snippets and full extracted document text are NEVER persisted here.
type HistoryState struct {
	RecentAfter   int64                        `json:"recent_after_unix_nano,omitempty"`
	SchemaVersion int                          `json:"schema_version"`
	HistoryEpoch  uint64                       `json:"history_epoch"`
	Queries       []model.QueryHistoryEntry    `json:"queries"`
	RecentItems   []model.RecentItem           `json:"recent_items"`
	RankingStats  map[string]model.RankingStat `json:"ranking_stats"`
}

// HistoryStore manages bounded query history, recent items, and ranking stats with
// history_epoch fencing so stale async writes cannot resurrect cleared data (Spec HIS-001, HIS-002, AC-HIS-02).
type HistoryStore struct {
	mu             sync.RWMutex
	path           string
	maxQueries     int
	retentionDays  int
	maxRecentItems int
	maxRanking     int
	recording      bool
	incognito      bool
	state          HistoryState
}

// HistoryOptions configures bounds for HistoryStore.
type HistoryOptions struct {
	Path           string
	MaxQueries     int
	RetentionDays  int
	MaxRecentItems int
	Recording      bool
}

// OpenHistoryStore loads or initializes a HistoryStore.
func OpenHistoryStore(opts HistoryOptions) (*HistoryStore, error) {
	limits := model.DefaultResourceLimits()
	if opts.MaxQueries <= 0 {
		opts.MaxQueries = limits.HistoryMaxQueries
	}
	if opts.RetentionDays <= 0 {
		opts.RetentionDays = limits.HistoryRetentionDays
	}
	if opts.MaxRecentItems <= 0 {
		opts.MaxRecentItems = limits.HistoryMaxRecentItems
	}

	st := HistoryState{
		SchemaVersion: model.ConfigSchemaVersion,
		HistoryEpoch:  1,
		RankingStats:  make(map[string]model.RankingStat),
	}

	if opts.Path != "" {
		raw, err := os.ReadFile(opts.Path)
		if err != nil {
			if !os.IsNotExist(err) {
				return nil, fmt.Errorf("read history state %q: %w", opts.Path, err)
			}
		} else {
			if err := json.Unmarshal(raw, &st); err != nil {
				return nil, fmt.Errorf("decode history state %q: %w", opts.Path, err)
			}
			if st.SchemaVersion > model.ConfigSchemaVersion {
				return nil, fmt.Errorf("history state schema_version %d is newer than supported %d",
					st.SchemaVersion, model.ConfigSchemaVersion)
			}
			if st.SchemaVersion == 0 {
				st.SchemaVersion = model.ConfigSchemaVersion
			}
			if st.HistoryEpoch == 0 {
				st.HistoryEpoch = 1
			}
			if st.RankingStats == nil {
				st.RankingStats = make(map[string]model.RankingStat)
			}
		}
	}

	return &HistoryStore{
		path:           opts.Path,
		maxQueries:     opts.MaxQueries,
		retentionDays:  opts.RetentionDays,
		maxRecentItems: opts.MaxRecentItems,
		maxRanking:     defaultMaxRankingStats,
		recording:      opts.Recording,
		state:          st,
	}, nil
}

// Epoch returns the current history_epoch fencing token.
func (s *HistoryStore) Epoch() uint64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.HistoryEpoch
}

// SetIncognito toggles temporary session-only non-recording mode (Spec HIS-002).
// Entries during incognito are never backfilled when exiting incognito.
func (s *HistoryStore) SetIncognito(enabled bool) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if enabled && !s.incognito {
		s.state.HistoryEpoch++
	}
	s.incognito = enabled
	return s.state.HistoryEpoch
}

// IsIncognito reports whether temporary session non-recording mode is active.
func (s *HistoryStore) IsIncognito() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.incognito
}

// SetRecording enables or disables persistent history recording.
// Disabling increments history_epoch to fence any pending async writes (Spec HIS-002).
func (s *HistoryStore) SetRecording(enabled bool) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !enabled && s.recording {
		s.state.HistoryEpoch++
	}
	s.recording = enabled
	return s.state.HistoryEpoch
}

// RecordQuery records an executed query if epoch matches, recording is enabled, and not incognito.
// Deduplicates by (RawQuery + Scope + CanonicalFilterKey) and enforces max 200 / 30 days bounds (Spec HIS-001).
func (s *HistoryStore) RecordQuery(epoch uint64, entry model.QueryHistoryEntry, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.recording || s.incognito || epoch != s.state.HistoryEpoch {
		return false, nil
	}
	if strings.TrimSpace(entry.RawQuery) == "" && entry.CanonicalFilterKey == "" {
		return false, nil
	}
	if now.IsZero() {
		now = time.Now()
	}

	updated := false
	for i := range s.state.Queries {
		q := &s.state.Queries[i]
		if q.RawQuery == entry.RawQuery && q.Scope == entry.Scope && q.CanonicalFilterKey == entry.CanonicalFilterKey {
			q.UseCount++
			q.LastUsedAt = now
			q.Filters = entry.Filters
			updated = true
			break
		}
	}
	if !updated {
		if entry.ID == "" {
			entry.ID = fmt.Sprintf("qh-%d", now.UnixNano())
		}
		if entry.UseCount <= 0 {
			entry.UseCount = 1
		}
		entry.LastUsedAt = now
		s.state.Queries = append(s.state.Queries, entry)
	}

	s.pruneLocked(now)
	return true, s.saveLocked()
}

// RecordRecent records an acted-on target if epoch matches, recording is enabled, and not incognito.
// Enforces max 100 recent items cap (Spec HIS-001).
func (s *HistoryStore) RecordRecent(epoch uint64, item model.RecentItem, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.recording || s.incognito || epoch != s.state.HistoryEpoch {
		return false, nil
	}
	if item.ResultID == "" {
		return false, nil
	}
	if now.IsZero() {
		now = time.Now()
	}

	updated := false
	for i := range s.state.RecentItems {
		r := &s.state.RecentItems[i]
		if r.ResultID == item.ResultID {
			r.UseCount++
			r.LastUsedAt = now
			r.DisplayName = item.DisplayName
			r.DisplayPath = item.DisplayPath
			r.TargetRef = item.TargetRef
			r.Available = item.Available
			updated = true
			break
		}
	}
	if !updated {
		if item.UseCount <= 0 {
			item.UseCount = 1
		}
		item.LastUsedAt = now
		s.state.RecentItems = append(s.state.RecentItems, item)
	}

	s.pruneLocked(now)
	return true, s.saveLocked()
}

// RecordUsage updates bounded frequency/recency ranking stats (Spec HIS-001).
func (s *HistoryStore) RecordUsage(epoch uint64, targetKey string, now time.Time) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.recording || s.incognito || epoch != s.state.HistoryEpoch || targetKey == "" {
		return false, nil
	}
	if now.IsZero() {
		now = time.Now()
	}

	stat := s.state.RankingStats[targetKey]
	if stat.TargetKey == "" {
		stat.TargetKey = targetKey
	} else {
		// Exponential time decay (14-day half-life) before adding new interaction.
		days := now.Sub(stat.LastUsedAt).Hours() / 24.0
		if days > 0 {
			stat.DecayedScore *= math.Pow(0.5, days/14.0)
		}
	}
	stat.UseCount++
	stat.DecayedScore += 1.0
	stat.LastUsedAt = now
	s.state.RankingStats[targetKey] = stat

	s.pruneLocked(now)
	return true, s.saveLocked()
}

// DeleteQuery removes a single query history entry by ID.
func (s *HistoryStore) DeleteQuery(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	filtered := s.state.Queries[:0]
	for _, q := range s.state.Queries {
		if q.ID != id {
			filtered = append(filtered, q)
		}
	}
	s.state.Queries = filtered
	return s.saveLocked()
}

// ClearHistory clears query history and recent items, increments history_epoch to fence pending writes,
// and optionally resets usage ranking stats (Spec HIS-002).
func (s *HistoryStore) ClearHistory(resetUsageRanking bool) (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.HistoryEpoch++
	s.state.Queries = nil
	s.state.RecentItems = nil
	s.state.RecentAfter = time.Now().UnixNano()
	if resetUsageRanking {
		s.state.RankingStats = make(map[string]model.RankingStat)
	}
	return s.state.HistoryEpoch, s.saveLocked()
}

// ResetUsageRanking resets only usage ranking statistics without clearing manual apps or pins (Spec HIS-002).
func (s *HistoryStore) ResetUsageRanking() (uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.HistoryEpoch++
	s.state.RankingStats = make(map[string]model.RankingStat)
	return s.state.HistoryEpoch, s.saveLocked()
}

// Snapshot returns a safe copy of current history state, excluding hiddenAppIDs from recent items (Spec HIS-002).
func (s *HistoryStore) Snapshot(hiddenAppIDs map[string]bool) HistoryState {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := HistoryState{
		SchemaVersion: s.state.SchemaVersion,
		HistoryEpoch:  s.state.HistoryEpoch,
		RecentAfter:   s.state.RecentAfter,
		Queries:       append([]model.QueryHistoryEntry(nil), s.state.Queries...),
		RankingStats:  make(map[string]model.RankingStat, len(s.state.RankingStats)),
	}
	for _, r := range s.state.RecentItems {
		if r.Kind == model.ItemKindApp && hiddenAppIDs != nil && hiddenAppIDs[r.TargetRef.AppID] {
			continue
		}
		out.RecentItems = append(out.RecentItems, r)
	}
	for k, v := range s.state.RankingStats {
		out.RankingStats[k] = v
	}
	return out
}

func (s *HistoryStore) pruneLocked(now time.Time) {
	cutoff := now.AddDate(0, 0, -s.retentionDays)

	// Filter expired queries and sort newest first.
	keptQ := s.state.Queries[:0]
	for _, q := range s.state.Queries {
		if !q.LastUsedAt.Before(cutoff) {
			keptQ = append(keptQ, q)
		}
	}
	sort.SliceStable(keptQ, func(i, j int) bool {
		return keptQ[i].LastUsedAt.After(keptQ[j].LastUsedAt)
	})
	if len(keptQ) > s.maxQueries {
		keptQ = keptQ[:s.maxQueries]
	}
	s.state.Queries = keptQ

	// Sort recent items newest first and clamp to maxRecentItems.
	sort.SliceStable(s.state.RecentItems, func(i, j int) bool {
		return s.state.RecentItems[i].LastUsedAt.After(s.state.RecentItems[j].LastUsedAt)
	})
	if len(s.state.RecentItems) > s.maxRecentItems {
		s.state.RecentItems = s.state.RecentItems[:s.maxRecentItems]
	}

	// Bound ranking stats map.
	if len(s.state.RankingStats) > s.maxRanking {
		type kv struct {
			k string
			t time.Time
		}
		all := make([]kv, 0, len(s.state.RankingStats))
		for k, v := range s.state.RankingStats {
			all = append(all, kv{k: k, t: v.LastUsedAt})
		}
		sort.Slice(all, func(i, j int) bool {
			return all[i].t.After(all[j].t)
		})
		for _, drop := range all[s.maxRanking:] {
			delete(s.state.RankingStats, drop.k)
		}
	}
}

func (s *HistoryStore) saveLocked() error {
	if s.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode history state: %w", err)
	}
	return WriteFileAtomic(s.path, data, 0o600)
}
