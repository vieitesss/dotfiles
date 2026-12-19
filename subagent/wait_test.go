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
	return seedWaitRecordInDir(t, f, item, f.repoDir)
}

func seedWaitRecordInDir(t *testing.T, f *fixture, item, worktree string) (window, block, name, report string) {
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
		CWD:       worktree,
		Host:      "local",
		Report:    report,
		BriefRead: true,
	})
	return window, block, name, report
}

func makeInboxJSON(t *testing.T, from, kind, report string) string {
	t.Helper()
	payload := struct {
		Messages []struct {
			ID       string `json:"id"`
			Short    string `json:"short"`
			State    string `json:"state"`
			Text     string `json:"text"`
			Envelope struct {
				V       int               `json:"v"`
				ID      string            `json:"id"`
				TS      string            `json:"ts"`
				From    string            `json:"from"`
				To      string            `json:"to"`
				Kind    string            `json:"kind"`
				Body    string            `json:"body"`
				ReplyTo string            `json:"reply_to"`
				Meta    map[string]string `json:"meta"`
			} `json:"envelope"`
		} `json:"messages"`
	}{}
	msg := struct {
		ID       string `json:"id"`
		Short    string `json:"short"`
		State    string `json:"state"`
		Text     string `json:"text"`
		Envelope struct {
			V       int               `json:"v"`
			ID      string            `json:"id"`
			TS      string            `json:"ts"`
			From    string            `json:"from"`
			To      string            `json:"to"`
			Kind    string            `json:"kind"`
			Body    string            `json:"body"`
			ReplyTo string            `json:"reply_to"`
			Meta    map[string]string `json:"meta"`
		} `json:"envelope"`
	}{
		ID:    "01MA0000000000000000000001",
		Short: "0001",
		State: "stored",
		Text:  "[recado] from " + from,
	}
	msg.Envelope.V = 1
	msg.Envelope.ID = msg.ID
	msg.Envelope.TS = "2026-12-19T12:00:00Z"
	msg.Envelope.From = from
	msg.Envelope.To = "recado://local/manager"
	msg.Envelope.Kind = kind
	msg.Envelope.Body = "TASK COMPLETE"
	msg.Envelope.Meta = map[string]string{"report": report}
	payload.Messages = append(payload.Messages, msg)

	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal inbox payload: %v", err)
	}
	return string(data)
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

	t.Run("report exists and inbox complete outranks exited and idle and uses --peek", func(t *testing.T) {
		f := newFixture(t)
		launched := launchLocalForWait(t, f, "watch")
		f.setRexProcessBlock(launched.Block, `{"last_exit":0}`)
		if err := os.WriteFile(launched.Report, []byte("Summary\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.writeFixtureFile("recado-inbox.json", makeInboxJSON(t, "recado://local/"+launched.Name, "complete", launched.Report))
		f.writeFixtureFile("recado-agents.json", fmt.Sprintf(
			`{"agents":[{"id":%q,"address":"recado://local/%s","name":"watch","state":"idle"}]}`,
			launched.Name, launched.Name,
		))
		stdout, stderr, code := f.run("wait", launched.Window, "--idle-seconds=0")
		if code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		resp := parseWaitJSON(t, stdout)
		if resp.Reason != "inbox" {
			t.Fatalf("reason = %q, want inbox", resp.Reason)
		}
		assertContains(t, f.readLog("recado.log"), "inbox --peek --as recado://local/manager --json")
	})

	t.Run("inbox matches meta.report, handles null messages, and ignores other senders", func(t *testing.T) {
		f := newFixture(t)
		window, block, name, report := seedWaitRecord(t, f, "inboxshapes")
		if err := os.WriteFile(report, []byte("Summary\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		// Null messages and unrelated sender complete message must not trigger inbox;
		// once exited, wait falls through to exited.
		f.writeFixtureFile("recado-inbox.json", `{"messages":null}`)
		f.setRexProcessBlock(block, `{"last_exit":0}`)
		stdout, stderr, code := f.run("wait", window)
		if code != 0 {
			t.Fatalf("wait (null messages) exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if resp := parseWaitJSON(t, stdout); resp.Reason != "exited" {
			t.Fatalf("reason = %q, want exited for null messages", resp.Reason)
		}

		f.writeFixtureFile("recado-inbox.json", makeInboxJSON(t, "recado://local/other-agent", "complete", report))
		stdout, stderr, code = f.run("wait", window)
		if code != 0 {
			t.Fatalf("wait (other sender) exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if resp := parseWaitJSON(t, stdout); resp.Reason != "exited" {
			t.Fatalf("reason = %q, want exited for other sender", resp.Reason)
		}

		// Matching sender with kind=message and matching meta.report returns inbox.
		f.writeFixtureFile("recado-inbox.json", makeInboxJSON(t, "recado://local/"+name, "message", report))
		stdout, stderr, code = f.run("wait", window)
		if code != 0 {
			t.Fatalf("wait (meta.report) exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if resp := parseWaitJSON(t, stdout); resp.Reason != "inbox" {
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
			`{"agents":[{"id":%q,"address":"recado://local/%s","name":"watch","state":"idle"}]}`,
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

	t.Run("idle-seconds 0 matches by id and returns idle immediately", func(t *testing.T) {
		f := newFixture(t)
		window, _, name, report := seedWaitRecord(t, f, "idle0")
		if err := os.WriteFile(report, []byte("Summary\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.writeFixtureFile("recado-agents.json", fmt.Sprintf(
			`{"agents":[{"id":%q,"address":"recado://local/other-addr","name":"other-name","state":"idle"}]}`,
			name,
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

	t.Run("idle timer resets when agent becomes busy again", func(t *testing.T) {
		f := newFixture(t)
		f.setEnv("SUBAGENT_WAIT_POLL_MS", "20")
		window, block, name, report := seedWaitRecord(t, f, "idlereset")
		if err := os.WriteFile(report, []byte("Summary\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.writeFixtureFile("recado-agents.json", fmt.Sprintf(
			`{"agents":[{"id":%q,"address":"recado://local/%s","state":"idle"}]}`,
			name, name,
		))

		type result struct {
			stdout string
			stderr string
			code   int
		}
		done := make(chan result, 1)
		go func() {
			out, errOut, code := f.run("wait", window, "--idle-seconds", "1")
			done <- result{out, errOut, code}
		}()

		// Wait until wait has observed idle at least once, then flip busy, then back to idle.
		waitForCondition(t, 3*time.Second, "initial agents --json query", func() bool {
			return strings.Contains(f.readLog("recado.log"), "agents --json")
		})
		f.writeFixtureFile("recado-agents.json", fmt.Sprintf(
			`{"agents":[{"id":%q,"address":"recado://local/%s","state":"busy"}]}`,
			name, name,
		))
		callsAtBusy := strings.Count(f.readLog("recado.log"), "agents --json")
		waitForCondition(t, 3*time.Second, "wait to observe busy state", func() bool {
			return strings.Count(f.readLog("recado.log"), "agents --json") >= callsAtBusy+2
		})

		select {
		case res := <-done:
			t.Fatalf("wait exited before idle timer reset: code=%d stdout=%s stderr=%s", res.code, res.stdout, res.stderr)
		default:
		}

		// Flip back to idle; it must wait a full second from the new idle start,
		// or exit cleanly when the block exits after confirming wait stayed alive.
		resetAt := time.Now()
		f.writeFixtureFile("recado-agents.json", fmt.Sprintf(
			`{"agents":[{"id":%q,"address":"recado://local/%s","state":"idle"}]}`,
			name, name,
		))
		res := <-done
		elapsedSinceReset := time.Since(resetAt)
		if res.code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", res.code, res.stderr)
		}
		if resp := parseWaitJSON(t, res.stdout); resp.Reason != "idle" {
			t.Fatalf("reason = %q, want idle", resp.Reason)
		}
		if elapsedSinceReset < 900*time.Millisecond {
			t.Fatalf("idle triggered too early after busy reset: %s", elapsedSinceReset)
		}
		_ = block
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

	t.Run("harness error outranks exited without report", func(t *testing.T) {
		f := newFixture(t)
		window, block, _, _ := seedWaitRecord(t, f, "watch")
		f.setRexProcessBlock(block, `{"last_exit":0}`)
		f.writeFixtureFile("rex-capture", "quota has been exceeded. Please try again later.\n")
		stdout, stderr, code := f.run("wait", window)
		if code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		resp := parseWaitJSON(t, stdout)
		if resp.Reason != "harness-error" {
			t.Fatalf("reason = %q, want harness-error", resp.Reason)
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
			f.writeFixtureFile("recado-inbox.json", makeInboxJSON(t, "recado://local/"+name, "complete", report))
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

func TestWaitRexFailuresAndRecovery(t *testing.T) {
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

	t.Run("gives up after rex stays unreachable for SUBAGENT_REX_TIMEOUT_MS", func(t *testing.T) {
		for _, withReport := range []bool{false, true} {
			name := "without_report"
			if withReport {
				name = "with_report"
			}
			t.Run(name, func(t *testing.T) {
				f := newFixture(t)
				f.setEnv("SUBAGENT_WAIT_POLL_MS", "5")
				f.setEnv("SUBAGENT_REX_TIMEOUT_MS", "40")
				window, _, _, report := seedWaitRecord(t, f, "rexdown")
				if withReport {
					if err := os.WriteFile(report, []byte("Summary\n"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				f.failRexServer("local")

				stdout, stderr, code := f.run("wait", window)
				if code == 0 {
					t.Fatalf("expected non-zero exit when rex stays unreachable; stdout:\n%s", stdout)
				}
				assertContains(t, stderr, "rex unreachable")
				if strings.Count(f.readLog("rex.log"), "block call") < 2 {
					t.Fatalf("expected multiple polls before giving up, got:\n%s", f.readLog("rex.log"))
				}
			})
		}
	})

	t.Run("rex recovery resets unreachable timeout window", func(t *testing.T) {
		f := newFixture(t)
		f.setEnv("SUBAGENT_WAIT_POLL_MS", "10")
		f.setEnv("SUBAGENT_REX_TIMEOUT_MS", "700")
		window, _, _, report := seedWaitRecord(t, f, "rexreset")
		if err := os.WriteFile(report, []byte("Summary\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		// Custom rex stub: fail calls 1-2 (< 700ms), succeed running on call 3
		// (resetting the timer), fail calls 4-5 (< 700ms), then exit on call 6.
		writeExe(t, filepath.Join(f.binDir, "rex"), `#!/bin/sh
set -eu
calls=1
if [ -f "$FIXTURE_DIR/rex-seq" ]; then
    calls=$(($(cat "$FIXTURE_DIR/rex-seq") + 1))
fi
printf '%s\n' "$calls" > "$FIXTURE_DIR/rex-seq"
printf 'call=%s %s\n' "$calls" "$*" >> "$FIXTURE_DIR/rex.log"
case "$calls" in
    1|2|4|5)
        printf 'Error: rex daemon unreachable\n' >&2
        exit 1
        ;;
    3)
        printf '{"last_exit":null}\n'
        ;;
    *)
        printf '{"last_exit":0}\n'
        ;;
esac
`)

		stdout, stderr, code := f.run("wait", window)
		if code != 0 {
			t.Fatalf("wait exit = %d, want 0 (recovery should reset timeout); stderr:\n%s\nrex.log:\n%s", code, stderr, f.readLog("rex.log"))
		}
		resp := parseWaitJSON(t, stdout)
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

	t.Run("ignored, node_modules, and .git changes do not hide a stall", func(t *testing.T) {
		f := newFixture(t)
		f.setEnv("SUBAGENT_WAIT_POLL_MS", "25")
		f.setEnv("SUBAGENT_STALL_CHECK_MS", "50")
		if err := os.WriteFile(filepath.Join(f.repoDir, ".gitignore"), []byte("ignored.log\nignored_dir/\n"), 0o644); err != nil {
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
		if err := os.MkdirAll(filepath.Join(f.repoDir, "ignored_dir"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(f.repoDir, "node_modules", "pkg"), 0o755); err != nil {
			t.Fatal(err)
		}

		window, _, _, _ := seedWaitRecord(t, f, "stallignored")

		stop := make(chan struct{})
		writerDone := make(chan struct{})
		go func() {
			defer close(writerDone)
			ignoredPath := filepath.Join(f.repoDir, "ignored.log")
			ignoredDirFile := filepath.Join(f.repoDir, "ignored_dir", "out.log")
			nmFile := filepath.Join(f.repoDir, "node_modules", "pkg", "index.js")
			gitStamp := filepath.Join(f.repoDir, ".git", "test-stamp")
			i := 0
			for {
				data := []byte(fmt.Sprintf("tick %d\n", i))
				_ = os.WriteFile(ignoredPath, data, 0o644)
				_ = os.WriteFile(ignoredDirFile, data, 0o644)
				_ = os.WriteFile(nmFile, data, 0o644)
				_ = os.WriteFile(gitStamp, data, 0o644)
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

	t.Run("force-tracked file matching gitignore prevents stall", func(t *testing.T) {
		f := newFixture(t)
		f.setEnv("SUBAGENT_WAIT_POLL_MS", "25")
		f.setEnv("SUBAGENT_STALL_CHECK_MS", "50")
		if err := os.WriteFile(filepath.Join(f.repoDir, ".gitignore"), []byte("forced.log\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		forcedPath := filepath.Join(f.repoDir, "forced.log")
		if err := os.WriteFile(forcedPath, []byte("init\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("git", "-C", f.repoDir, "add", ".gitignore").CombinedOutput(); err != nil {
			t.Fatalf("git add .gitignore: %v\n%s", err, out)
		}
		if out, err := exec.Command("git", "-C", f.repoDir, "add", "-f", "forced.log").CombinedOutput(); err != nil {
			t.Fatalf("git add -f forced.log: %v\n%s", err, out)
		}
		if out, err := exec.Command(
			"git", "-C", f.repoDir,
			"-c", "user.email=subagent@test",
			"-c", "user.name=subagent",
			"commit", "-q", "-m", "add forced file",
		).CombinedOutput(); err != nil {
			t.Fatalf("git commit: %v\n%s", err, out)
		}

		window, block, _, report := seedWaitRecord(t, f, "stallforced")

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
			if err := os.WriteFile(forcedPath, []byte(fmt.Sprintf("edit %d\n", i)), 0o644); err != nil {
				t.Fatal(err)
			}
			i++
			select {
			case res := <-done:
				t.Fatalf("wait exited early while force-tracked file kept changing: code=%d stdout=%s stderr=%s", res.code, res.stdout, res.stderr)
			case <-time.After(30 * time.Millisecond):
			}
		}

		if err := os.WriteFile(report, []byte("Done.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.setRexProcessBlock(block, `{"last_exit":0}`)

		res := <-done
		if res.code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", res.code, res.stderr)
		}
		if resp := parseWaitJSON(t, res.stdout); resp.Reason != "exited" {
			t.Fatalf("reason = %q, want exited", resp.Reason)
		}
	})

	t.Run("non-git worktree skips .git and node_modules and copes with deleted files", func(t *testing.T) {
		f := newFixture(t)
		f.setEnv("SUBAGENT_WAIT_POLL_MS", "25")
		f.setEnv("SUBAGENT_STALL_CHECK_MS", "50")

		nonGitDir := filepath.Join(f.root, "nongit-wt")
		for _, sub := range []string{".git", "node_modules/pkg", "ephemeral"} {
			if err := os.MkdirAll(filepath.Join(nonGitDir, sub), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(nonGitDir, "main.txt"), []byte("keep\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		window, _, _, _ := seedWaitRecordInDir(t, f, "nongit", nonGitDir)

		stop := make(chan struct{})
		writerDone := make(chan struct{})
		go func() {
			defer close(writerDone)
			gitFile := filepath.Join(nonGitDir, ".git", "index")
			nmFile := filepath.Join(nonGitDir, "node_modules", "pkg", "x.js")
			ephemeralFile := filepath.Join(nonGitDir, "ephemeral", "tmp.txt")
			i := 0
			for {
				data := []byte(fmt.Sprintf("tick %d\n", i))
				_ = os.WriteFile(gitFile, data, 0o644)
				_ = os.WriteFile(nmFile, data, 0o644)
				_ = os.WriteFile(ephemeralFile, data, 0o644)
				_ = os.Remove(ephemeralFile)
				i++
				select {
				case <-stop:
					return
				case <-time.After(15 * time.Millisecond):
				}
			}
		}()

		stdout, stderr, code := f.run("wait", window, "--stall-seconds", "1")
		close(stop)
		<-writerDone

		if code != 0 {
			t.Fatalf("wait exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		if resp := parseWaitJSON(t, stdout); resp.Reason != "stalled" {
			t.Fatalf("reason = %q, want stalled", resp.Reason)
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

	t.Run("remote host record without report exits with exited error", func(t *testing.T) {
		f := newFixture(t)
		f.seedRecord("", stateRecord{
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
		f.setRexProcessBlock("blk-rpi-1", `{"last_exit":0}`)
		_, stderr, code := f.run("wait", "win-rpi-1")
		if code == 0 {
			t.Fatalf("expected non-zero exit for remote wait")
		}
		assertContains(t, stderr, "exited without writing report")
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
		f.seedRecord("", stateRecord{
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

	t.Run("resolves recado://HOST/<name> and rejects unknown/malformed recado targets", func(t *testing.T) {
		f := newFixture(t)
		f.writeMachinesTOML("[machines.rpi]\nkind = \"ssh\"\ntarget = \"vieitesrpi\"\n")
		_, _, name, report := seedWaitRecord(t, f, "recado-local")
		if err := os.WriteFile(report, []byte("## Report\nok\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.writeFixtureFile("recado-inbox.json", makeInboxJSON(t, "recado://local/"+name, "complete", report))

		stdout, stderr, code := f.run("wait", "recado://local/"+name)
		if code != 0 {
			t.Fatalf("wait recado://local exit=%d stderr:\n%s", code, stderr)
		}
		resp := parseWaitJSON(t, stdout)
		if resp.Name != name || resp.Reason != "inbox" {
			t.Fatalf("unexpected wait response: %+v", resp)
		}

		f.seedRecord("win-rpi.json", stateRecord{
			Window: "win-rpi",
			Block:  "blk-rpi",
			Name:   "subagent-build-remote",
			Caller: "recado://local/manager",
			CWD:    f.repoDir,
			Host:   "rpi",
			Report: filepath.Join(f.repoDir, ".agents", "reports", "remote.md"),
		})
		remoteReportPath := filepath.Join(f.repoDir, ".agents", "reports", "remote.md")
		if err := os.WriteFile(remoteReportPath, []byte("Remote report.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		f.setRexProcessBlock("blk-rpi", `{"last_exit":0}`)
		stdout, stderr, code = f.run("wait", "recado://rpi/subagent-build-remote")
		if code != 0 {
			t.Fatalf("wait recado://rpi exit=%d stderr:\n%s", code, stderr)
		}
		if resp := parseWaitJSON(t, stdout); resp.Name != "subagent-build-remote" || resp.Reason != "exited" {
			t.Fatalf("unexpected wait response: %+v", resp)
		}

		for _, bad := range []string{"recado://other-machine/" + name, "recado://local/" + name + "/", "recado://local"} {
			_, stderr, code = f.run("wait", bad)
			if code == 0 {
				t.Fatalf("expected non-zero exit for %q", bad)
			}
			assertContains(t, stderr, "unknown window or Subagent name")
		}
	})
}
