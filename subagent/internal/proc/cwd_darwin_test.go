//go:build !linux

package proc

import "testing"

func TestParseLsofCWD(t *testing.T) {
	raw := "" +
		"p10\nfcwd\nn/tmp/wt\\\\back\n" +
		"p11\nfcwd\nn/tmp/wt\\\\back/sub\n" +
		"p12\nfcwd\nn/tmp/wt\\nline\n" +
		"p13\nfcwd\nn/tmp/wt\\\\nline\n" +
		"p14\nfcwd\nn/tmp/wt\\\\back2\n"

	insideBS := parseLsofCWD(raw, `/tmp/wt\back`)
	if !insideBS[10] || !insideBS[11] || insideBS[12] || insideBS[13] || insideBS[14] {
		t.Fatalf("backslash match mismatch: %v", insideBS)
	}

	insideNL := parseLsofCWD(raw, "/tmp/wt\nline")
	if !insideNL[12] || insideNL[13] || insideNL[10] {
		t.Fatalf("newline match mismatch: %v", insideNL)
	}

	insideLit := parseLsofCWD(raw, `/tmp/wt\nline`)
	if !insideLit[13] || insideLit[12] {
		t.Fatalf("literal backslash-n match mismatch: %v", insideLit)
	}
}
