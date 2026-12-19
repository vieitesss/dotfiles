package wait

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"subagent/internal/rex"
)

func TestDecidePrecedenceAndTimeouts(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	baseCfg := Config{
		Name:                  "subagent-build-watch",
		Window:                "win-1",
		Report:                "/tmp/watch-build.md",
		IdleTimeout:           60 * time.Second,
		StallTimeout:          1200 * time.Second,
		RexUnreachableTimeout: 60 * time.Second,
		HasWorktree:           true,
	}

	t.Run("harness error outranks exited without report", func(t *testing.T) {
		dec, _ := Decide(t0, Observation{
			ReportPresent: false,
			Process:       rex.StatusExited,
			ErrorLine:     "quota has been exceeded. Please try again later.",
		}, State{StallSince: t0}, baseCfg)
		if !dec.Done || dec.Err != nil || dec.Reason != "harness-error" {
			t.Fatalf("got %+v, want harness-error", dec)
		}
		if dec.Line != "quota has been exceeded. Please try again later." {
			t.Fatalf("line = %q", dec.Line)
		}
	})

	t.Run("exited without report errors only when certain", func(t *testing.T) {
		dec, _ := Decide(t0, Observation{
			ReportPresent: false,
			Process:       rex.StatusExited,
		}, State{StallSince: t0}, baseCfg)
		if !dec.Done || dec.Err == nil || !strings.Contains(dec.Err.Error(), "exited without writing report") {
			t.Fatalf("got %+v, want exited-without-report error", dec)
		}
	})

	t.Run("single unknown rex status does not exit and resets on recovery", func(t *testing.T) {
		st := State{StallSince: t0}
		dec, st := Decide(t0, Observation{ReportPresent: false, Process: rex.StatusUnknown}, st, baseCfg)
		if dec.Done {
			t.Fatalf("unexpected done at t0: %+v", dec)
		}
		dec, st = Decide(t0.Add(59*time.Second), Observation{ReportPresent: false, Process: rex.StatusUnknown}, st, baseCfg)
		if dec.Done {
			t.Fatalf("unexpected done at 59s: %+v", dec)
		}
		// Recovery resets the 60s uninterrupted unreachable window.
		dec, st = Decide(t0.Add(59*time.Second+500*time.Millisecond), Observation{ReportPresent: false, Process: rex.StatusRunning}, st, baseCfg)
		if dec.Done || !st.RexUnreachableSince.IsZero() {
			t.Fatalf("expected reset on running, got dec=%+v st=%+v", dec, st)
		}
		// New outage at 60s starts a fresh 60s clock.
		outageStart := t0.Add(60 * time.Second)
		dec, st = Decide(outageStart, Observation{ReportPresent: false, Process: rex.StatusUnknown}, st, baseCfg)
		if dec.Done {
			t.Fatalf("unexpected done at start of second outage: %+v", dec)
		}
		dec, st = Decide(outageStart.Add(59*time.Second), Observation{ReportPresent: false, Process: rex.StatusUnknown}, st, baseCfg)
		if dec.Done {
			t.Fatalf("unexpected done at 59s of second outage: %+v", dec)
		}
		dec, _ = Decide(outageStart.Add(60*time.Second), Observation{ReportPresent: false, Process: rex.StatusUnknown}, st, baseCfg)
		if !dec.Done || dec.Err == nil || !strings.Contains(dec.Err.Error(), "rex unreachable") {
			t.Fatalf("expected rex unreachable error at 60s, got %+v", dec)
		}
	})

	t.Run("unknown rex status with report present does not falsely return exited", func(t *testing.T) {
		st := State{StallSince: t0}
		dec, st := Decide(t0, Observation{ReportPresent: true, Process: rex.StatusUnknown}, st, baseCfg)
		if dec.Done {
			t.Fatalf("expected keep polling on StatusUnknown with report, got %+v", dec)
		}
		dec, _ = Decide(t0.Add(60*time.Second), Observation{ReportPresent: true, Process: rex.StatusUnknown}, st, baseCfg)
		if !dec.Done || dec.Err == nil {
			t.Fatalf("expected rex unreachable error after 60s with report, got %+v", dec)
		}
	})

	t.Run("report present precedence: inbox > exited > idle", func(t *testing.T) {
		dec, _ := Decide(t0, Observation{
			ReportPresent: true,
			InboxComplete: true,
			Process:       rex.StatusExited,
			AgentIdle:     true,
		}, State{}, baseCfg)
		if !dec.Done || dec.Reason != "inbox" {
			t.Fatalf("got %+v, want inbox", dec)
		}

		dec, _ = Decide(t0, Observation{
			ReportPresent: true,
			InboxComplete: false,
			Process:       rex.StatusExited,
			AgentIdle:     true,
		}, State{}, baseCfg)
		if !dec.Done || dec.Reason != "exited" {
			t.Fatalf("got %+v, want exited", dec)
		}
	})

	t.Run("idle timer resets when agent becomes active again", func(t *testing.T) {
		st := State{}
		dec, st := Decide(t0, Observation{ReportPresent: true, Process: rex.StatusRunning, AgentIdle: true}, st, baseCfg)
		if dec.Done {
			t.Fatalf("unexpected done at idle start")
		}
		dec, st = Decide(t0.Add(45*time.Second), Observation{ReportPresent: true, Process: rex.StatusRunning, AgentIdle: false}, st, baseCfg)
		if dec.Done || !st.IdleSince.IsZero() {
			t.Fatalf("expected idle reset, got dec=%+v st=%+v", dec, st)
		}
		dec, st = Decide(t0.Add(50*time.Second), Observation{ReportPresent: true, Process: rex.StatusRunning, AgentIdle: true}, st, baseCfg)
		if dec.Done {
			t.Fatalf("unexpected done right after reset")
		}
		dec, _ = Decide(t0.Add(110*time.Second), Observation{ReportPresent: true, Process: rex.StatusRunning, AgentIdle: true}, st, baseCfg)
		if !dec.Done || dec.Reason != "idle" {
			t.Fatalf("expected idle at 60s after reset, got %+v", dec)
		}
	})

	t.Run("zero idle seconds triggers immediately", func(t *testing.T) {
		cfg := baseCfg
		cfg.IdleTimeout = 0
		dec, _ := Decide(t0, Observation{ReportPresent: true, Process: rex.StatusRunning, AgentIdle: true}, State{}, cfg)
		if !dec.Done || dec.Reason != "idle" {
			t.Fatalf("got %+v, want idle", dec)
		}
	})

	t.Run("stall detection resets on newer worktree change and stalls without changes", func(t *testing.T) {
		initial := t0.Add(-1 * time.Hour)
		st := State{StallSince: t0, LastChangeSeen: initial}

		dec, st := Decide(t0.Add(600*time.Second), Observation{
			ReportPresent:      false,
			Process:            rex.StatusRunning,
			WorktreeChecked:    true,
			LastWorktreeChange: initial,
		}, st, baseCfg)
		if dec.Done {
			t.Fatalf("unexpected stall at 600s: %+v", dec)
		}

		// File changed at t0+610s, checked at t0+630s -> resets StallSince to t0+630s.
		dec, st = Decide(t0.Add(630*time.Second), Observation{
			ReportPresent:      false,
			Process:            rex.StatusRunning,
			WorktreeChecked:    true,
			LastWorktreeChange: t0.Add(610 * time.Second),
		}, st, baseCfg)
		if dec.Done {
			t.Fatalf("unexpected stall after file change: %+v", dec)
		}

		// At t0+1200s (only 570s after t0+630s), must NOT stall yet.
		dec, st = Decide(t0.Add(1200*time.Second), Observation{
			ReportPresent:      false,
			Process:            rex.StatusRunning,
			WorktreeChecked:    true,
			LastWorktreeChange: t0.Add(610 * time.Second),
		}, st, baseCfg)
		if dec.Done {
			t.Fatalf("stalled too early after change: %+v", dec)
		}

		// At t0+1830s (1200s after t0+630s), stalls.
		dec, _ = Decide(t0.Add(1830*time.Second), Observation{
			ReportPresent:      false,
			Process:            rex.StatusRunning,
			WorktreeChecked:    true,
			LastWorktreeChange: t0.Add(610 * time.Second),
		}, st, baseCfg)
		if !dec.Done || dec.Reason != "stalled" {
			t.Fatalf("expected stalled at 1830s, got %+v", dec)
		}
	})

	t.Run("stall timeout 0 disables stall detection", func(t *testing.T) {
		cfg := baseCfg
		cfg.StallTimeout = 0
		st := State{StallSince: t0}
		dec, _ := Decide(t0.Add(10*time.Hour), Observation{
			ReportPresent:   false,
			Process:         rex.StatusRunning,
			WorktreeChecked: true,
		}, st, cfg)
		if dec.Done {
			t.Fatalf("unexpected stall when StallTimeout=0: %+v", dec)
		}
	})
}

func TestHarnessErrorLine(t *testing.T) {
	cases := []struct {
		name string
		text string
		want string
	}{
		{
			name: "agy quota exceeded",
			text: "Gemini Models\n\nquota has been exceeded. Please try again later.\n",
			want: "quota has been exceeded. Please try again later.",
		},
		{
			name: "claude trust prompt",
			text: "Do you trust this folder?\n 1. Yes, proceed\n",
			want: "Do you trust this folder?",
		},
		{
			name: "api error overloaded",
			text: "Working...\nAPI Error: 529 {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\"}}\n",
			want: "API Error: 529 {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\"}}",
		},
		{
			name: "test name ignored",
			text: "PASS test_retries_when_rate_limited\nPASS test_api_error_mapping (API Error 500 fixture)\nRunning 40 more tests...\n",
			want: "",
		},
		{
			name: "grep hit ignored",
			text: "grep -n overloaded src/\nsrc/fn.ts:12: function is overloaded\nthinking...\n",
			want: "",
		},
		{
			name: "scrolled off beyond 20 lines ignored",
			text: "quota exceeded\n" + strings.Repeat("line\n", 20) + "reading\n",
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := HarnessErrorLine(tc.text)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCountEnvProblems(t *testing.T) {
	cases := []struct {
		name    string
		content string
		want    int
	}{
		{
			name:    "two problems stop at next heading",
			content: "# env build report\n\n## Environment problems\n\n`bun install` timed out.\nrex window new failed.\n\n## Choices made\n\n- counted.\n",
			want:    2,
		},
		{
			name:    "none variants",
			content: "## Environment problems\n\nnone.\nNone found.\n_none_\nno problems\n- none\n- None\n```\nnone\n```\n",
			want:    0,
		},
		{
			name:    "missing heading",
			content: "## Pre-existing\n\n- flaky fixture.\n",
			want:    0,
		},
		{
			name:    "crlf and heading at eof",
			content: "Verdict: done.\r\n\r\n## Environment problems\r\n\r\n- none\r\n",
			want:    0,
		},
		{
			name:    "heading on last line",
			content: "Verdict: done.\n\n## Environment problems\n",
			want:    0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CountEnvProblems(tc.content); got != tc.want {
				t.Fatalf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func TestLatestWorktreeChange(t *testing.T) {
	t.Run("git repo skips gitignored, .git, and node_modules while tracking tracked files", func(t *testing.T) {
		dir := t.TempDir()
		runGit := func(args ...string) {
			t.Helper()
			cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		runGit("init", "-q")

		tracked := filepath.Join(dir, "tracked.txt")
		ignored := filepath.Join(dir, "ignored.log")
		ignoredDirFile := filepath.Join(dir, "build", "out.o")
		nmFile := filepath.Join(dir, "node_modules", "pkg", "index.js")
		gitignore := filepath.Join(dir, ".gitignore")

		if err := os.MkdirAll(filepath.Dir(ignoredDirFile), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(nmFile), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(gitignore, []byte("ignored.log\nbuild/\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(tracked, []byte("v1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit("add", ".gitignore", "tracked.txt")

		oldTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		newTime := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
		if err := os.Chtimes(gitignore, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(tracked, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}

		// Write newer timestamps to ignored, ignored dir, node_modules, and .git.
		for _, p := range []string{ignored, ignoredDirFile, nmFile, filepath.Join(dir, ".git", "test-stamp")} {
			if err := os.WriteFile(p, []byte("new\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(p, newTime, newTime); err != nil {
				t.Fatal(err)
			}
		}

		got := LatestWorktreeChange(context.Background(), dir)
		if !got.Equal(oldTime) {
			t.Fatalf("LatestWorktreeChange = %v, want %v (ignored files should not advance)", got, oldTime)
		}

		// Updating the tracked file advances LatestWorktreeChange.
		if err := os.Chtimes(tracked, newTime, newTime); err != nil {
			t.Fatal(err)
		}
		got = LatestWorktreeChange(context.Background(), dir)
		if !got.Equal(newTime) {
			t.Fatalf("LatestWorktreeChange = %v, want %v", got, newTime)
		}

		// Force-tracked file matching .gitignore still counts as a tracked file.
		forceTracked := filepath.Join(dir, "forced.log")
		if err := os.WriteFile(gitignore, []byte("ignored.log\nforced.log\nbuild/\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(gitignore, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(tracked, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(forceTracked, []byte("tracked despite gitignore\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit("add", "-f", "forced.log")
		if err := os.Chtimes(forceTracked, newTime, newTime); err != nil {
			t.Fatal(err)
		}
		got = LatestWorktreeChange(context.Background(), dir)
		if !got.Equal(newTime) {
			t.Fatalf("LatestWorktreeChange = %v, want %v for force-tracked ignored file", got, newTime)
		}
	})

	t.Run("copes with files deleted during walk", func(t *testing.T) {
		dir := t.TempDir()
		stable := filepath.Join(dir, "stable.txt")
		stableTime := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
		if err := os.WriteFile(stable, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(stable, stableTime, stableTime); err != nil {
			t.Fatal(err)
		}

		stop := make(chan struct{})
		done := make(chan struct{})
		go func() {
			defer close(done)
			ephemeralDir := filepath.Join(dir, "ephemeral")
			_ = os.MkdirAll(ephemeralDir, 0o755)
			ephemeralFile := filepath.Join(ephemeralDir, "tmp.txt")
			for {
				_ = os.WriteFile(ephemeralFile, []byte("x"), 0o644)
				_ = os.Remove(ephemeralFile)
				select {
				case <-stop:
					return
				default:
				}
			}
		}()

		for i := 0; i < 10; i++ {
			got := LatestWorktreeChange(context.Background(), dir)
			if got.IsZero() {
				close(stop)
				<-done
				t.Fatalf("LatestWorktreeChange returned zero time during concurrent deletes")
			}
		}
		close(stop)
		<-done
	})

	t.Run("non-git directory works and skips .git and node_modules", func(t *testing.T) {
		dir := t.TempDir()
		oldTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		newTime := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

		plain := filepath.Join(dir, "main.txt")
		gitFile := filepath.Join(dir, ".git", "config")
		nmFile := filepath.Join(dir, "node_modules", "a.js")
		for _, p := range []string{gitFile, nmFile} {
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(p, newTime, newTime); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(plain, []byte("plain"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(plain, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}

		got := LatestWorktreeChange(context.Background(), dir)
		if !got.Equal(oldTime) {
			t.Fatalf("LatestWorktreeChange = %v, want %v", got, oldTime)
		}
	})
}

func TestInboxAndAgentIdleJSONParsing(t *testing.T) {
	if !InboxComplete([]byte(`{"messages":[{"from":"recado://local/subagent-build-x","kind":"complete"}]}`), "subagent-build-x", "/r.md") {
		t.Fatalf("expected InboxComplete true for kind=complete")
	}
	if !InboxComplete([]byte(`[{"sender":"subagent-build-x","meta":{"report":"/r.md"}}]`), "subagent-build-x", "/r.md") {
		t.Fatalf("expected InboxComplete true for bare array + meta.report")
	}
	if InboxComplete([]byte(`{"messages":[{"from_name":"other","kind":"complete"}]}`), "subagent-build-x", "/r.md") {
		t.Fatalf("unexpected InboxComplete for different sender")
	}
	if InboxComplete([]byte(`{not json`), "subagent-build-x", "/r.md") {
		t.Fatalf("unexpected InboxComplete for bad json")
	}

	if !AgentIdle([]byte(`{"agents":[{"address":"recado://local/subagent-build-x","state":"idle"}]}`), "subagent-build-x") {
		t.Fatalf("expected AgentIdle true")
	}
	if !AgentIdle([]byte(`[{"name":"subagent-build-x","state":"idle"}]`), "subagent-build-x") {
		t.Fatalf("expected AgentIdle true for bare array")
	}
	if AgentIdle([]byte(`{"agents":[{"name":"subagent-build-x","state":"busy"}]}`), "subagent-build-x") {
		t.Fatalf("unexpected AgentIdle for busy agent")
	}
}
