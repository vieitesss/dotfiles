package proc

import (
	"testing"
	"time"
)

func TestReapTimingsFromEnv(t *testing.T) {
	t.Setenv("SUBAGENT_REAP_GRACE_MS", "")
	t.Setenv("SUBAGENT_REAP_POLL_MS", "")
	grace, poll := ReapTimingsFromEnv()
	if grace != 3000*time.Millisecond || poll != 200*time.Millisecond {
		t.Fatalf("defaults = (%v, %v), want (3s, 200ms)", grace, poll)
	}

	t.Setenv("SUBAGENT_REAP_GRACE_MS", "50")
	t.Setenv("SUBAGENT_REAP_POLL_MS", "15")
	grace, poll = ReapTimingsFromEnv()
	if grace != 50*time.Millisecond || poll != 15*time.Millisecond {
		t.Fatalf("overrides = (%v, %v), want (50ms, 15ms)", grace, poll)
	}

	t.Setenv("SUBAGENT_REAP_GRACE_MS", "bad")
	t.Setenv("SUBAGENT_REAP_POLL_MS", "0")
	grace, poll = ReapTimingsFromEnv()
	if grace != 3000*time.Millisecond || poll != 200*time.Millisecond {
		t.Fatalf("invalid fallback = (%v, %v), want (3s, 200ms)", grace, poll)
	}
}

func TestPathInsideDir(t *testing.T) {
	cases := []struct {
		path string
		dir  string
		want bool
	}{
		{"/tmp/wt", "/tmp/wt", true},
		{"/tmp/wt/sub", "/tmp/wt", true},
		{"/tmp/wt2", "/tmp/wt", false},
		{"/tmp/wt\\back/sub", "/tmp/wt\\back", true},
		{"/tmp/wt\nline/sub", "/tmp/wt\nline", true},
		{"/tmp/wt\\nline", "/tmp/wt\nline", false},
		{"/tmp/wt\nline", "/tmp/wt\\nline", false},
		{"/anything", "/", true},
		{"/tmp/wt", "", false},
	}
	for _, tc := range cases {
		if got := pathInsideDir(tc.path, tc.dir); got != tc.want {
			t.Errorf("pathInsideDir(%q, %q) = %v, want %v", tc.path, tc.dir, got, tc.want)
		}
	}
}

func TestParseSnapshotPS(t *testing.T) {
	raw := "  100     1   100   100 Sat Dec 19 13:40:21 2026\n  200   100   100   100 Sat Dec 19 13:40:22 2026\n"
	procs, starts := parseSnapshotPS(raw, true)
	if len(procs) != 2 {
		t.Fatalf("len(procs) = %d, want 2", len(procs))
	}
	if procs[1].PID != 200 || procs[1].PPID != 100 || procs[1].PGID != 100 || procs[1].Sess != 100 {
		t.Fatalf("unexpected proc[1]: %+v", procs[1])
	}
	if starts[200] != "Sat Dec 19 13:40:22 2026" {
		t.Fatalf("starts[200] = %q", starts[200])
	}
}

func TestParseRexChildPIDStrict(t *testing.T) {
	if pid, ok := ParseRexChildPID([]byte(`{"child":{"pid":42}}`)); !ok || pid != 42 {
		t.Fatalf("valid pid got (%d, %v)", pid, ok)
	}
	for _, bad := range []string{`{"child":{"pid":null}}`, `{"child":{"pid":"42\n"}}`, `{"child":{"pid":true}}`, `{"child":{"pid":0}}`, `not json`} {
		if pid, ok := ParseRexChildPID([]byte(bad)); ok {
			t.Fatalf("expected false for %s, got (%d, %v)", bad, pid, ok)
		}
	}
}
