package lua

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // Offline IANA zones also on Windows without a zoneinfo installation.
)

// Named time zones only. A script cannot provide a path to zone data.
var tzName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+-]{0,47}(/[A-Za-z][A-Za-z0-9_+-]{0,47}){0,3}$`)

func location(name string) (*time.Location, error) {
	if !tzName.MatchString(name) {
		return nil, errors.New("invalid zone")
	}
	return time.LoadLocation(name)
}
func convertTime(value, unit, from, to string) result {
	target, e := location(strings.TrimSpace(to))
	if e != nil {
		return problem("zone")
	}
	value = strings.TrimSpace(value)
	var t time.Time
	switch unit {
	case "now":
		t = time.Now()
	case "s", "ms":
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return problem("stamp")
		}
		if unit == "ms" {
			t = time.UnixMilli(n)
		} else {
			t = time.Unix(n, 0)
		}
	case "date":
		source, err := location(strings.TrimSpace(from))
		if err != nil {
			return problem("zone")
		}
		// An explicit offset disambiguates fall-back hours. For local wall time,
		// reject both a skipped hour and an hour occurring twice.
		t, err = time.Parse(time.RFC3339Nano, value)
		if err != nil {
			value = strings.Replace(value, "T", " ", 1)
			plain, parseErr := time.Parse(time.DateTime, value)
			if parseErr != nil {
				plain, parseErr = time.Parse(time.DateOnly, value)
				if parseErr != nil {
					return problem("date")
				}
			}
			t = time.Date(plain.Year(), plain.Month(), plain.Day(), plain.Hour(), plain.Minute(), plain.Second(), plain.Nanosecond(), source)
			if t.Format(time.DateTime) != plain.Format(time.DateTime) {
				return problem("gap")
			}
			_, offset := t.Zone()
			for _, delta := range []time.Duration{-24 * time.Hour, 24 * time.Hour} {
				_, near := t.Add(delta).Zone()
				if near != offset && t.Add(time.Duration(offset-near)*time.Second).Format(time.DateTime) == t.Format(time.DateTime) {
					return problem("overlap")
				}
			}
		}
	default:
		return problem("arguments")
	}
	wall := t.In(target)
	if wall.Year() < 1 || wall.Year() > 9999 || t.UTC().Year() < 1 || t.UTC().Year() > 9999 {
		return problem("stamp")
	}
	return result{"display": wall.Format("2006-01-02 15:04:05.000 -07:00 MST"), "zone": target.String(), "utc": t.UTC().Format("2006-01-02 15:04:05.000Z"), "seconds": strconv.FormatInt(t.Unix(), 10), "milliseconds": strconv.FormatInt(t.UnixMilli(), 10)}
}
func dayGap(first, last string) result {
	start, e := time.Parse(time.DateOnly, strings.TrimSpace(first))
	end, other := time.Parse(time.DateOnly, strings.TrimSpace(last))
	if e != nil || other != nil || start.Year() < 1 || end.Year() < 1 {
		return problem("date")
	}
	// time.Duration saturates at about 292 years. Here both dates are
	// UTC midnights, so even a crossing of DST has an exact integral gap.
	return result{"days": int((end.Unix() - start.Unix()) / 86400)}
}
