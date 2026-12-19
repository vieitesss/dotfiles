package subagent_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type waitResponse struct {
	Window      string `json:"window"`
	Name        string `json:"name"`
	Report      string `json:"report"`
	Reason      string `json:"reason"`
	EnvProblems int    `json:"env_problems"`
	Line        string `json:"line,omitempty"`
}

func parseWaitJSON(t *testing.T, stdout string) waitResponse {
	t.Helper()
	var resp waitResponse
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("unmarshal wait JSON %q: %v", stdout, err)
	}
	return resp
}

func launchLocalForWait(t *testing.T, f *fixture, item string) launchResponse {
	t.Helper()
	stdout, stderr, code := f.runWithStdin("Build "+item+".\n",
		"launch", "--host", "local", "--stage", "build", "--item", item)
	if code != 0 {
		t.Fatalf("launch exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	return parseLaunchJSON(t, stdout)
}

func seedWaitRecord(t *testing.T, f *fixture, item string) (window, block, name, report string) {
	t.Helper()
	window = "win-1"
	block = "blk-1"
	name = "subagent-build-" + item
	report = filepath.Join(f.repoDir, ".agents", "reports", item+"-build.md")
	if err := os.MkdirAll(filepath.Dir(report), 0o755); err != nil {
		t.Fatal(err)
	}
	f.seedRecord("", stateRecord{
		Window:    window,
		Block:     block,
		Name:      name,
		Stage:     "build",
		Item:      item,
		Caller:    "recado://local/manager",
		CWD:       f.repoDir,
		Host:      "local",
		Report:    report,
		BriefRead: true,
	})
	return window, block, name, report
}

func waitForCondition(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out after %s waiting for %s", timeout, desc)
}

func TestWaitExitsOnInboxExitedIdleAndNoReportFailure(t *testing.T) {
	t.Parallel()

	t.Run("unknown window fails", func(t *testing.T) {
		f := newFixture(t)
		_ = launchLocalForWait(t, f, "watch")
		_, stderr, code := f.run("wait", "win-unknown")
		if code == 0 {
			t.Fatalf("expected non-zero exit for unknown window")
		}
		assertContains(t, stderr, "unknown window")
	})

	t.Run("exited without report fails", func(t *testing.T) {
		f := newFixture(t)
		launched := launchLocalForWait(t, f, "watch")
		f.setRexProcessBlock(launched.Block, `{"last_exit":0}`)
		_, stderr, code := f.run("wait", launched.Window)
		if code == 0 {
			t.Fatalf("expected non-zero exit when exited without report")
		}
		assertContains(t, stderr, "exited without writing report")
	})

	t.Run("report exists and exited returns exited without line", func(t *testing.T) {
		f := newFixture(t)
		launched := launchLocalForWait(t, f, "watch")
		f.setRexProcessBlock(launched.Block, `{"last_exit":0}`)
		if err := os.WriteFile(launched.Report, []byte("Summary\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, code := f.run("wait", launched.Window)
		if code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		resp := parseWaitJSON(t, stdout)
		if resp.Window != launched.Window || resp.Name != launched.Name || resp.Report != launched.Report || resp.Reason != "exited" {
			t.Fatalf("unexpected wait response: %+v", resp)
		}
		assertNotContains(t, stdout, `"line":`)
	})

	t.Run("resolve by subagent name", func(t *testing.T) {
		f := newFixture(t)
		launched := launchLocalForWait(t, f, "watch")
		f.setRexProcessBlock(launched.Block, `{"last_exit":0}`)
		if err := os.WriteFile(launched.Report, []byte("Summary\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, code := f.run("wait", launched.Name)
		if code != 0 {
			t.Fatalf("wait by name exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		resp := parseWaitJSON(t, stdout)
		if resp.Window != launched.Window || resp.Reason != "exited" {
			t.Fatalf("unexpected wait response: %+v", resp)
		}
	})

	t.Run("report exists and inbox complete outranks exited and returns inbox", func(t *testing.T) {
		f := newFixture(t)
		launched := launchLocalForWait(t, f, "watch")
		f.setRexProcessBlock(launched.Block, `{"last_exit":0}`)
		if err := os.WriteFile(launched.Report, []byte("Summary\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.writeFixtureFile("recado-inbox.json", fmt.Sprintf(
			`{"messages":[{"from":"recado://local/%s","kind":"complete","meta":{"report":%q}}]}`,
			launched.Name, launched.Report,
		))
		stdout, stderr, code := f.run("wait", launched.Window)
		if code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		resp := parseWaitJSON(t, stdout)
		if resp.Reason != "inbox" {
			t.Fatalf("reason = %q, want inbox", resp.Reason)
		}
	})

	t.Run("report exists and agent idle for N seconds returns idle", func(t *testing.T) {
		f := newFixture(t)
		launched := launchLocalForWait(t, f, "watch")
		if err := os.WriteFile(launched.Report, []byte("Summary\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.writeFixtureFile("recado-agents.json", fmt.Sprintf(
			`{"agents":[{"name":%q,"address":"recado://local/%s","state":"idle"}]}`,
			launched.Name, launched.Name,
		))
		stdout, stderr, code := f.run("wait", launched.Window, "--idle-seconds", "1")
		if code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		resp := parseWaitJSON(t, stdout)
		if resp.Reason != "idle" {
			t.Fatalf("reason = %q, want idle", resp.Reason)
		}
	})

	t.Run("idle-seconds 0 returns idle immediately", func(t *testing.T) {
		f := newFixture(t)
		window, _, name, report := seedWaitRecord(t, f, "idle0")
		if err := os.WriteFile(report, []byte("Summary\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.writeFixtureFile("recado-agents.json", fmt.Sprintf(
			`{"agents":[{"name":%q,"address":"recado://local/%s","state":"idle"}]}`,
			name, name,
		))
		stdout, stderr, code := f.run("wait", window, "--idle-seconds=0")
		if code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		resp := parseWaitJSON(t, stdout)
		if resp.Reason != "idle" {
			t.Fatalf("reason = %q, want idle", resp.Reason)
		}
	})
}

func TestWaitHarnessErrors(t *testing.T) {
	t.Parallel()

	t.Run("agy quota error returns harness-error", func(t *testing.T) {
		f := newFixture(t)
		window, _, name, _ := seedWaitRecord(t, f, "watch")
		f.writeFixtureFile("rex-capture", "Gemini Models\n\nquota has been exceeded. Please try again later.\n")
		stdout, stderr, code := f.run("wait", window)
		if code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		resp := parseWaitJSON(t, stdout)
		if resp.Reason != "harness-error" {
			t.Fatalf("reason = %q, want harness-error", resp.Reason)
		}
		if resp.Line != "quota has been exceeded. Please try again later." {
			t.Fatalf("line = %q", resp.Line)
		}
		if resp.Name != name {
			t.Fatalf("name = %q, want %q", resp.Name, name)
		}
	})

	t.Run("claude folder trust prompt returns harness-error", func(t *testing.T) {
		f := newFixture(t)
		window, _, _, _ := seedWaitRecord(t, f, "watch")
		f.writeFixtureFile("rex-capture", "Do you trust this folder?\n 1. Yes, proceed\n 2. No, exit\n")
		stdout, stderr, code := f.run("wait", window)
		if code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		resp := parseWaitJSON(t, stdout)
		if resp.Reason != "harness-error" || resp.Line != "Do you trust this folder?" {
			t.Fatalf("unexpected resp: %+v", resp)
		}
	})

	t.Run("test name containing pattern words keeps polling", func(t *testing.T) {
		f := newFixture(t)
		window, _, _, _ := seedWaitRecord(t, f, "watch")
		f.writeFixtureFile("rex-capture", "PASS test_retries_when_rate_limited\nPASS test_api_error_mapping (API Error 500 fixture)\nRunning 40 more tests...\n")
		f.writeFixtureFile("rex-alive-polls", "3\n")
		stdout, stderr, code := f.run("wait", window)
		if code == 0 {
			t.Fatalf("expected non-zero exit when exited without report; stdout:\n%s", stdout)
		}
		assertNotContains(t, stdout, "harness-error")
		assertContains(t, stderr, "exited without writing report")
		calls := strings.TrimSpace(f.readLog("rex-calls"))
		if calls != "4" {
			t.Fatalf("expected 4 block calls, got %q", calls)
		}
	})

	t.Run("grep hit containing pattern word keeps polling", func(t *testing.T) {
		f := newFixture(t)
		window, _, _, _ := seedWaitRecord(t, f, "watch")
		f.writeFixtureFile("rex-capture", "grep -n overloaded src/\nsrc/fn.ts:12: function is overloaded\nthinking...\n")
		f.writeFixtureFile("rex-alive-polls", "2\n")
		stdout, stderr, code := f.run("wait", window)
		if code == 0 {
			t.Fatalf("expected non-zero exit; stdout:\n%s", stdout)
		}
		assertNotContains(t, stdout, "harness-error")
		assertContains(t, stderr, "exited without writing report")
	})

	t.Run("framed API Error returns harness-error", func(t *testing.T) {
		f := newFixture(t)
		window, _, _, _ := seedWaitRecord(t, f, "watch")
		f.writeFixtureFile("rex-capture", "Working...\nAPI Error: 529 {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\"}}\n")
		stdout, stderr, code := f.run("wait", window)
		if code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		resp := parseWaitJSON(t, stdout)
		if resp.Reason != "harness-error" || !strings.HasPrefix(resp.Line, "API Error: 529") {
			t.Fatalf("unexpected resp: %+v", resp)
		}
	})

	t.Run("ordinary work screen plus exit fails without report", func(t *testing.T) {
		f := newFixture(t)
		window, block, _, _ := seedWaitRecord(t, f, "watch")
		f.writeFixtureFile("rex-capture", "Reading agents/skills/subagents/scripts/subagent\n1500 lines\nbuilding the payload\n")
		f.setRexProcessBlock(block, `{"last_exit":0}`)
		_, stderr, code := f.run("wait", window)
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "exited without writing report")
	})

	t.Run("scrolled off error line beyond 20 lines is ignored", func(t *testing.T) {
		f := newFixture(t)
		window, block, _, _ := seedWaitRecord(t, f, "watch")
		var b strings.Builder
		b.WriteString("quota exceeded\n")
		for i := 1; i <= 30; i++ {
			fmt.Fprintf(&b, "line %d\n", i)
		}
		b.WriteString("reading\n")
		f.writeFixtureFile("rex-capture", b.String())
		f.setRexProcessBlock(block, `{"last_exit":0}`)
		_, stderr, code := f.run("wait", window)
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "exited without writing report")
	})
}

func TestWaitEnvProblemsCounting(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		body string
		want int
	}{
		{
			name: "counts only lines under Environment problems",
			body: "# env build report\n\nVerdict: done.\n\n## Environment problems\n\n`bun install` timed out after 300s: exit 124.\nrex window new failed: daemon unreachable.\n\n## Choices made\n\n- counted the counter itself.\n",
			want: 2,
		},
		{
			name: "none counts 0",
			body: "Verdict: done.\n\n## Environment problems\n\nnone\n",
			want: 0,
		},
		{
			name: "missing heading counts 0",
			body: "Verdict: done.\n\n## Pre-existing\n\n- flaky fixture.\n",
			want: 0,
		},
		{
			name: "none.",
			body: "Verdict: done.\n\n## Environment problems\n\nnone.\n",
			want: 0,
		},
		{
			name: "None found.",
			body: "Verdict: done.\n\n## Environment problems\n\nNone found.\n",
			want: 0,
		},
		{
			name: "_none_",
			body: "Verdict: done.\n\n## Environment problems\n\n_none_\n",
			want: 0,
		},
		{
			name: "no problems",
			body: "Verdict: done.\n\n## Environment problems\n\nno problems\n",
			want: 0,
		},
		{
			name: "- none",
			body: "Verdict: done.\n\n## Environment problems\n\n- none\n",
			want: 0,
		},
		{
			name: "- None",
			body: "Verdict: done.\n\n## Environment problems\n\n- None\n",
			want: 0,
		},
		{
			name: "fenced none",
			body: "Verdict: done.\n\n## Environment problems\n\n```\nnone\n```\n",
			want: 0,
		},
		{
			name: "real problem line counts 1",
			body: "Verdict: done.\n\n## Environment problems\n\nbun install timed out after 300s: exit 124.\n",
			want: 1,
		},
		{
			name: "crlf report counts 0",
			body: "Verdict: done.\r\n\r\n## Environment problems\r\n\r\n- none\r\n",
			want: 0,
		},
		{
			name: "heading on last line counts 0",
			body: "Verdict: done.\n\n## Environment problems\n",
			want: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			window, _, name, report := seedWaitRecord(t, f, "env")
			f.writeFixtureFile("recado-inbox.json", fmt.Sprintf(
				`{"messages":[{"from":"recado://local/%s","kind":"complete","meta":{"report":%q}}]}`,
				name, report,
			))
			if err := os.WriteFile(report, []byte(tc.body), 0o644); err != nil {
				t.Fatal(err)
			}
			stdout, stderr, code := f.run("wait", window)
			if code != 0 {
				t.Fatalf("wait exit = %d, want 0; stderr:\n%s", code, stderr)
			}
			resp := parseWaitJSON(t, stdout)
			if resp.EnvProblems != tc.want {
				t.Fatalf("env_problems = %d, want %d; stdout:\n%s", resp.EnvProblems, tc.want, stdout)
			}
		})
	}
}

func TestWaitSingleFailedRexCallKeepsPolling(t *testing.T) {
	t.Parallel()

	t.Run("single rex failure without report keeps polling until report and exit", func(t *testing.T) {
		f := newFixture(t)
		window, block, _, report := seedWaitRecord(t, f, "flakyrex")
		f.writeFixtureFile("rex-block-fail-once", "1")
		f.writeFixtureFile("rex-alive-polls", "2\n")

		type result struct {
			stdout string
			stderr string
			code   int
		}
		done := make(chan result, 1)
		go func() {
			out, errOut, code := f.run("wait", window)
			done <- result{out, errOut, code}
		}()

		waitForCondition(t, 3*time.Second, "at least 2 block calls in rex.log", func() bool {
			return strings.Count(f.readLog("rex.log"), "block call -b "+block+" process") >= 2
		})
		if err := os.WriteFile(report, []byte("Done.\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		res := <-done
		if res.code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", res.code, res.stderr)
		}
		resp := parseWaitJSON(t, res.stdout)
		if resp.Reason != "exited" {
			t.Fatalf("reason = %q, want exited", resp.Reason)
		}
	})

	t.Run("single rex failure with report does not falsely return exited", func(t *testing.T) {
		f := newFixture(t)
		window, block, _, report := seedWaitRecord(t, f, "flakyreport")
		if err := os.WriteFile(report, []byte("Done.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.writeFixtureFile("rex-block-fail-once", "1")
		f.setRexProcessBlock(block, `{"last_exit":null}`)

		type result struct {
			stdout string
			stderr string
			code   int
		}
		done := make(chan result, 1)
		go func() {
			out, errOut, code := f.run("wait", window)
			done <- result{out, errOut, code}
		}()

		waitForCondition(t, 3*time.Second, "at least 3 block calls after failed call", func() bool {
			return strings.Count(f.readLog("rex.log"), "block call -b "+block+" process") >= 3
		})
		f.setRexProcessBlock(block, `{"last_exit":0}`)

		res := <-done
		if res.code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", res.code, res.stderr)
		}
		resp := parseWaitJSON(t, res.stdout)
		if resp.Reason != "exited" {
			t.Fatalf("reason = %q, want exited", resp.Reason)
		}
	})

	t.Run("block gone error from rex is treated as exited", func(t *testing.T) {
		f := newFixture(t)
		window, block, _, report := seedWaitRecord(t, f, "gone")
		if err := os.WriteFile(report, []byte("Done.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.writeFixtureFile("rex-block-err-"+block, fmt.Sprintf("Error: block target %q not found\n", block))
		stdout, stderr, code := f.run("wait", window)
		if code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		resp := parseWaitJSON(t, stdout)
		if resp.Reason != "exited" {
			t.Fatalf("reason = %q, want exited", resp.Reason)
		}
	})
}

func TestWaitStallDetectionGitignoreAndTrackedFiles(t *testing.T) {
	t.Parallel()

	t.Run("file ignored by git that keeps changing does not hide a stall", func(t *testing.T) {
		f := newFixture(t)
		f.setEnv("SUBAGENT_WAIT_POLL_MS", "25")
		f.setEnv("SUBAGENT_STALL_CHECK_MS", "50")
		if err := os.WriteFile(filepath.Join(f.repoDir, ".gitignore"), []byte("ignored.log\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(f.repoDir, "tracked.txt"), []byte("hello\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("git", "-C", f.repoDir, "add", ".gitignore", "tracked.txt").CombinedOutput(); err != nil {
			t.Fatalf("git add: %v\n%s", err, out)
		}
		if out, err := exec.Command(
			"git", "-C", f.repoDir,
			"-c", "user.email=subagent@test",
			"-c", "user.name=subagent",
			"commit", "-q", "-m", "add tracked and gitignore",
		).CombinedOutput(); err != nil {
			t.Fatalf("git commit: %v\n%s", err, out)
		}

		window, _, _, _ := seedWaitRecord(t, f, "stallignored")

		stop := make(chan struct{})
		writerDone := make(chan struct{})
		go func() {
			defer close(writerDone)
			ignoredPath := filepath.Join(f.repoDir, "ignored.log")
			i := 0
			for {
				_ = os.WriteFile(ignoredPath, []byte(fmt.Sprintf("tick %d\n", i)), 0o644)
				i++
				select {
				case <-stop:
					return
				case <-time.After(20 * time.Millisecond):
				}
			}
		}()

		stdout, stderr, code := f.run("wait", window, "--stall-seconds", "1")
		close(stop)
		<-writerDone

		if code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		resp := parseWaitJSON(t, stdout)
		if resp.Reason != "stalled" {
			t.Fatalf("reason = %q, want stalled; stdout:\n%s", resp.Reason, stdout)
		}
	})

	t.Run("tracked file that changes prevents stall", func(t *testing.T) {
		f := newFixture(t)
		f.setEnv("SUBAGENT_WAIT_POLL_MS", "25")
		f.setEnv("SUBAGENT_STALL_CHECK_MS", "50")
		trackedPath := filepath.Join(f.repoDir, "tracked.txt")
		if err := os.WriteFile(trackedPath, []byte("init\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("git", "-C", f.repoDir, "add", "tracked.txt").CombinedOutput(); err != nil {
			t.Fatalf("git add: %v\n%s", err, out)
		}
		if out, err := exec.Command(
			"git", "-C", f.repoDir,
			"-c", "user.email=subagent@test",
			"-c", "user.name=subagent",
			"commit", "-q", "-m", "add tracked",
		).CombinedOutput(); err != nil {
			t.Fatalf("git commit: %v\n%s", err, out)
		}

		window, block, _, report := seedWaitRecord(t, f, "stalltracked")

		type result struct {
			stdout string
			stderr string
			code   int
		}
		done := make(chan result, 1)
		go func() {
			out, errOut, code := f.run("wait", window, "--stall-seconds", "1")
			done <- result{out, errOut, code}
		}()

		waitForCondition(t, 3*time.Second, "first block poll in rex.log", func() bool {
			return strings.Contains(f.readLog("rex.log"), "block call -b "+block+" process")
		})

		activeStart := time.Now()
		i := 0
		for time.Since(activeStart) < 1250*time.Millisecond {
			if err := os.WriteFile(trackedPath, []byte(fmt.Sprintf("edit %d\n", i)), 0o644); err != nil {
				t.Fatal(err)
			}
			i++
			select {
			case res := <-done:
				t.Fatalf("wait exited early while tracked file kept changing: code=%d stdout=%s stderr=%s", res.code, res.stdout, res.stderr)
			case <-time.After(30 * time.Millisecond):
			}
		}

		if err := os.WriteFile(report, []byte("Completed after edits.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.setRexProcessBlock(block, `{"last_exit":0}`)

		res := <-done
		if res.code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", res.code, res.stderr)
		}
		resp := parseWaitJSON(t, res.stdout)
		if resp.Reason != "exited" {
			t.Fatalf("reason = %q, want exited", resp.Reason)
		}
	})

	t.Run("stall-seconds 0 disables stall detection", func(t *testing.T) {
		f := newFixture(t)
		window, block, _, report := seedWaitRecord(t, f, "stalloff")
		f.writeFixtureFile("rex-alive-polls", "3\n")

		type result struct {
			stdout string
			stderr string
			code   int
		}
		done := make(chan result, 1)
		go func() {
			out, errOut, code := f.run("wait", window, "--stall-seconds", "0")
			done <- result{out, errOut, code}
		}()

		waitForCondition(t, 3*time.Second, "2 block calls", func() bool {
			return strings.Count(f.readLog("rex.log"), "block call -b "+block+" process") >= 2
		})
		if err := os.WriteFile(report, []byte("Done.\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		res := <-done
		if res.code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", res.code, res.stderr)
		}
		resp := parseWaitJSON(t, res.stdout)
		if resp.Reason != "exited" {
			t.Fatalf("reason = %q, want exited", resp.Reason)
		}
	})
}

func TestWaitRemoteHostAndValidation(t *testing.T) {
	t.Parallel()

	t.Run("remote host record exits non-zero with not built yet", func(t *testing.T) {
		f := newFixture(t)
		f.seedRecord("win-rpi.json", stateRecord{
			Window: "win-rpi-1",
			Block:  "blk-rpi-1",
			Name:   "subagent-build-remote",
			Stage:  "build",
			Item:   "remote",
			Caller: "recado://local/manager",
			CWD:    f.repoDir,
			Host:   "rpi",
			Report: filepath.Join(f.repoDir, ".agents", "reports", "remote-build.md"),
		})
		_, stderr, code := f.run("wait", "win-rpi-1")
		if code == 0 {
			t.Fatalf("expected non-zero exit for remote wait")
		}
		assertContains(t, stderr, "not built yet")
		lines := strings.Split(strings.TrimSpace(stderr), "\n")
		if len(lines) != 1 {
			t.Fatalf("expected one-line error, got:\n%s", stderr)
		}
	})

	t.Run("validation errors and help", func(t *testing.T) {
		f := newFixture(t)

		stdout, stderr, code := f.run("wait", "--help")
		if code != 0 || !strings.Contains(stdout, "subagent wait") {
			t.Fatalf("wait --help failed: code=%d stdout=%q stderr=%q", code, stdout, stderr)
		}

		cases := []struct {
			args []string
			want string
		}{
			{[]string{"wait"}, "wait needs a WINDOW"},
			{[]string{"wait", "--idle-seconds"}, "wait: --idle-seconds needs a value"},
			{[]string{"wait", "--idle-seconds", "-1", "win-1"}, "wait: --idle-seconds takes a non-negative integer, not -1"},
			{[]string{"wait", "--stall-seconds", "abc", "win-1"}, "wait: --stall-seconds takes a non-negative integer, not abc"},
			{[]string{"wait", "--bogus", "win-1"}, "wait: unexpected option: --bogus"},
			{[]string{"wait", "win-1", "extra"}, "wait: unexpected argument: extra"},
		}
		for _, tc := range cases {
			_, stderr, code := f.run(tc.args...)
			if code == 0 {
				t.Fatalf("args %v unexpectedly succeeded", tc.args)
			}
			assertContains(t, stderr, tc.want)
		}
	})

	t.Run("incomplete window state fails", func(t *testing.T) {
		f := newFixture(t)
		f.seedRecord("win-bad.json", stateRecord{
			Window: "win-bad",
			Name:   "subagent-build-bad",
			Host:   "local",
		})
		_, stderr, code := f.run("wait", "win-bad")
		if code == 0 {
			t.Fatalf("expected non-zero exit for incomplete state")
		}
		assertContains(t, stderr, "incomplete window state for win-bad")
	})
}
