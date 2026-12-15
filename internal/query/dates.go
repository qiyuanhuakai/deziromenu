package query

import (
	"slices"
	"time"

	"github.com/qiyuanhuakai/deziromenu/internal/model"
)

// ResolveDates recalculates relative date expressions on every invocation,
// without altering stored expression text or chips held by previous snapshots.
func ResolveDates(f model.QueryFilters, now time.Time) (model.QueryFilters, error) {
	if len(f.Modified) == 0 {
		return f, nil
	}
	f.Modified = slices.Clone(f.Modified)
	for i, v := range f.Modified {
		if v.RawExpr == "" {
			if v.After == nil && v.Before == nil {
				return f, model.NewError(model.ErrInvalidQuery, "invalid date range")
			}
			continue
		}
		t, err := parseModifiedFilter(v.RawExpr, 0, now, now.Location())
		if err != nil {
			return f, err
		}
		f.Modified[i] = t
	}
	return f, nil
}
