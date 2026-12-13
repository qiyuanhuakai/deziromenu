package shared

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"github.com/qiyuanhuakai/deziromenu/internal/query"
)

// SearchCursor is a stateless, TTL-bounded pagination token.
// It NEVER holds an open index mapping or query lease (Spec QRY-005, AC-QRY-05, AC-QRY-08).
type SearchCursor struct {
	Version            int    `json:"v"`
	QueryHash          string `json:"qh"`
	SnapshotGeneration uint64 `json:"gen"`
	PolicyRevision     uint64 `json:"pr"`
	ContentEpoch       uint64 `json:"ce"`
	Offset             int    `json:"off"`
	IssuedAtUnix       int64  `json:"ts"`
}

// ComputeQueryHash produces a stable fingerprint for (scope, AST, sort, includePath, fuzzy).
func ComputeQueryHash(req model.SearchRequest) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "scope=%s|sort=%s|path=%v|fuzzy=%v|terms=%v|phrases=%v|or=%v|filters=%s",
		req.Scope,
		req.Sort,
		req.IncludePathMatch,
		req.EnableFuzzy,
		req.Query.Terms,
		req.Query.Phrases,
		req.Query.OrGroups,
		query.CanonicalFilterKey(req.Query.Filters),
	)
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// EncodeCursor serializes a SearchCursor into an opaque URL-safe base64 token.
func EncodeCursor(c SearchCursor) string {
	c.Version = 1
	b, err := json.Marshal(c)
	if err != nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// DecodeAndValidateCursor validates a cursor against the current snapshot generation, policy revision,
// content epoch, query hash, and 60s TTL. Any mismatch returns *model.AppError(ErrCursorExpired) (Spec QRY-005).
func DecodeAndValidateCursor(
	token string,
	req model.SearchRequest,
	currentGen, currentPolicyRev, currentContentEpoch uint64,
	ttl time.Duration,
	now time.Time,
) (SearchCursor, *model.AppError) {
	if ttl <= 0 {
		ttl = 60 * time.Second
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return SearchCursor{}, model.NewError(model.ErrCursorExpired, "malformed pagination cursor")
	}
	var c SearchCursor
	if err := json.Unmarshal(raw, &c); err != nil || c.Version != 1 {
		return SearchCursor{}, model.NewError(model.ErrCursorExpired, "invalid pagination cursor")
	}
	if c.Offset < 0 {
		return SearchCursor{}, model.NewError(model.ErrCursorExpired, "invalid cursor offset")
	}
	issued := time.Unix(c.IssuedAtUnix, 0)
	if now.Sub(issued) > ttl || now.Before(issued.Add(-5*time.Second)) {
		return SearchCursor{}, model.NewError(model.ErrCursorExpired, "pagination cursor expired (60s TTL exceeded)")
	}
	if c.QueryHash != ComputeQueryHash(req) {
		return SearchCursor{}, model.NewError(model.ErrCursorExpired, "pagination cursor does not match current query or sort order")
	}
	if c.SnapshotGeneration != currentGen {
		return SearchCursor{}, model.NewError(model.ErrCursorExpired, "index generation changed; please restart search")
	}
	if c.PolicyRevision != currentPolicyRev {
		return SearchCursor{}, model.NewError(model.ErrCursorExpired, "source policy changed; please restart search")
	}
	if req.Scope == model.ScopeContent && c.ContentEpoch != currentContentEpoch {
		return SearchCursor{}, model.NewError(model.ErrCursorExpired, "content epoch changed; please restart search")
	}
	return c, nil
}
