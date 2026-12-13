package core

import (
	"github.com/qiyuanhuakai/deziromenu/internal/engine/shared"
	"github.com/qiyuanhuakai/deziromenu/internal/model"
	"time"
)

type SearchCursor = shared.SearchCursor

func ComputeQueryHash(r model.SearchRequest) string { return shared.ComputeQueryHash(r) }
func EncodeCursor(c SearchCursor) string            { return shared.EncodeCursor(c) }
func DecodeAndValidateCursor(token string, r model.SearchRequest, gen, rev, epoch uint64, ttl time.Duration, now time.Time) (SearchCursor, *model.AppError) {
	return shared.DecodeAndValidateCursor(token, r, gen, rev, epoch, ttl, now)
}
