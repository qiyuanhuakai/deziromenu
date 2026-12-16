package shared

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"slices"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// SearchCursor is a stateless, TTL-bounded pagination token.
// It NEVER holds an open index mapping or query lease (Spec QRY-005, AC-QRY-05, AC-QRY-08).
type SearchCursor struct {
	Version            int          `json:"v"`
	QueryHash          string       `json:"qh"`
	SnapshotGeneration uint64       `json:"gen"`
	PolicyRevision     uint64       `json:"pr"`
	ContentEpoch       uint64       `json:"ce"`
	Offset             int          `json:"off"`
	IssuedAtUnix       int64        `json:"ts"`
	Dates              []dateBounds `json:"dates,omitempty"`
}

type dateBounds struct {
	After  *time.Time `json:"a,omitempty"`
	Before *time.Time `json:"b,omitempty"`
}

// Bind the resolved bounds of expressions such as modified:7d to the first
// batch. CLI clients parse the same query anew on every request, sometimes
// even on the other side of midnight. Do not store search text in the token.
func (c SearchCursor) Bind(req model.SearchRequest) SearchCursor {
	c.QueryHash = ComputeQueryHash(req)
	c.Dates = nil
	for _, f := range req.Query.Filters.Modified {
		if f.RawExpr != "" {
			c.Dates = append(c.Dates, dateBounds{f.After, f.Before})
		}
	}
	return c
}

func (c SearchCursor) Resume(req model.SearchRequest) model.SearchRequest {
	if len(c.Dates) == 0 {
		return req
	}
	dates := slices.Clone(req.Query.Filters.Modified)
	j := 0
	for i, v := range dates {
		if v.RawExpr != "" && j < len(c.Dates) {
			dates[i].After, dates[i].Before = c.Dates[j].After, c.Dates[j].Before
			j++
		}
	}
	req.Query.Filters.Modified = dates
	return req
}

// ComputeQueryHash produces a stable fingerprint for (scope, AST, sort, includePath, fuzzy).
func ComputeQueryHash(req model.SearchRequest) string {
	// Delimiters in paths, phrases and OR groups are user data. Preserve
	// array boundaries, source order, and the exact numeric filter bounds.
	// A different page size is fine, a different ordering is not.
	b, _ := json.Marshal(struct {
		Scope       model.SearchScope
		Sort        model.SortOrder
		Path, Fuzzy bool
		Query       model.QueryAST
	}{req.Scope, req.Sort, req.IncludePathMatch, req.EnableFuzzy, req.Query})
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:16])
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
	if c.QueryHash != ComputeQueryHash(c.Resume(req)) {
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
