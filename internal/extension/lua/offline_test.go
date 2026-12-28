package lua

import (
	"strings"
	"testing"
)

func TestLocalFormats(t *testing.T) {
	for _, compact := range []bool{false, true} {
		r := formatJSON("{\n  \"键\": ?}", compact)
		if r["error"] != "json" || r["line"] != 2 || r["column"] != 8 {
			t.Fatal(r)
		}
		r = formatJSON(`{ "n": 1234567890123456789, "n": 0.00100 }`, compact)
		want := "{\n  \"n\": 1234567890123456789,\n  \"n\": 0.00100\n}"
		if compact {
			want = `{"n":1234567890123456789,"n":0.00100}`
		}
		if r["value"] != want {
			t.Fatal(r)
		}
		if formatJSON(strings.Repeat("[", 65)+strings.Repeat("]", 65), compact)["error"] != "limit" {
			t.Fatal("deep")
		}
	}
	ctx := t.Context()
	encoded := offline(ctx, "url.encode", []string{"a+b 你好/"})["value"]
	if encoded != "a%2Bb%20%E4%BD%A0%E5%A5%BD%2F" {
		t.Fatal(encoded)
	}
	for _, val := range []string{"%00", "%fe", "a%2"} {
		if offline(ctx, "url.decode", []string{val})["error"] != "url" {
			t.Fatal(val)
		}
	}
	if r := offline(ctx, "url.decode", []string{"%2B+"}); r["value"] != "++" {
		t.Fatal(r)
	}
	groups := matches("[0-9]+", "示例 123")["items"].([]any)
	if len(groups) != 1 || groups[0].(result)["start"] != 4 {
		t.Fatal(groups)
	}
	if matches("(", "abc")["error"] != "regex" || matches("a", strings.Repeat("a", 51))["truncated"] != true {
		t.Fatal("regex")
	}
	diff := lineDiff(ctx, "甲\r\n乙\r\n丙", "甲\n新\n乙\n丁")
	rows := diff["items"].([]any)
	if len(rows) != 2 || rows[0].(result)["after"] != "新" || rows[0].(result)["left"] != nil || rows[1].(result)["before"] != "丙" || rows[1].(result)["right"] != 4 {
		t.Fatal(diff)
	}
	if lineDiff(ctx, "a\r\nb", "a\nb")["changes"] != 0 {
		t.Fatal("CRLF")
	}
}
func TestCivilTimes(t *testing.T) {
	utc := "UTC"
	for _, tc := range []struct{ value, unit, zone, want string }{
		{"0", "s", "Asia/Shanghai", "1970-01-01 08:00:00.000"},
		{"-1", "ms", utc, "1969-12-31 23:59:59.999"},
		{"2024-02-29 12:23:44.123", "date", "Asia/Kathmandu", "2024-02-29 18:08:44.123"},
		{"2024-11-03T01:30:00-04:00", "date", utc, "2024-11-03 05:30:00.000"},
	} {
		r := convertTime(tc.value, tc.unit, utc, tc.zone)
		if display, _ := r["display"].(string); !strings.HasPrefix(display, tc.want) {
			t.Fatal(tc, r)
		}
	}
	for input, want := range map[string]string{"2024-03-10 02:30:00": "gap", "2024-11-03 01:30:00": "overlap", "2024-02-30": "date"} {
		if r := convertTime(input, "date", "America/New_York", utc); r["error"] != want {
			t.Fatal(input, r)
		}
	}
	if r := convertTime("0", "ms", utc, "../zones"); r["error"] != "zone" {
		t.Fatal(r)
	}
	if dayGap("2024-03-01", "2024-02-28")["days"] != -2 || dayGap("0001-01-01", "9999-12-31")["days"] != 3652058 {
		t.Fatal("gap")
	}
}
