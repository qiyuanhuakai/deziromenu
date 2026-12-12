package main

import "testing"

func TestParseFlags(t *testing.T) {
	f, err := parseFlags([]string{"--show", "--query", "年度报告 ext:pdf", "--portable"})
	if err != nil {
		t.Fatalf("parseFlags failed: %v", err)
	}
	if !f.show || !f.portable || f.toggle {
		t.Fatalf("unexpected flags: %+v", f)
	}
	if f.query != "年度报告 ext:pdf" {
		t.Fatalf("query = %q, want 年度报告 ext:pdf", f.query)
	}

	f2, err := parseFlags([]string{"--toggle"})
	if err != nil {
		t.Fatalf("parseFlags toggle failed: %v", err)
	}
	if !f2.toggle {
		t.Fatalf("expected toggle=true")
	}
}
