package subagent_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func launchRemoteForReturn(t *testing.T, rf *remoteFixture, item string) launchResponse {
	t.Helper()
	stdout, stderr, code := rf.runInDir(rf.workRepo, "Build "+item+".\n",
		"launch", "--host", "rpi", "--stage", "build", "--item", item)
	if code != 0 {
		t.Fatalf("launch exit = %d, stderr:\n%s", code, stderr)
	}
	return parseLaunchJSON(t, stdout)
}

func writeRemoteReport(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir remote report dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write remote report: %v", err)
	}
}

func TestWaitRemoteCopiesReportAndAsksHost(t *testing.T) {
	t.Parallel()

	t.Run("copies report and returns local path on exit", func(t *testing.T) {
		rf := newRemoteFixture(t)
		resp := launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		if rec.RemoteReport == "" {
			t.Fatalf("expected remote_report in record: %+v", rec)
		}
		writeRemoteReport(t, rec.RemoteReport, "Verdict: done.\n\n## Environment problems\n\nnone\n")
		rf.setRexProcessBlock(resp.Block, `{"last_exit":0}`)

		stdout, stderr, code := rf.run("wait", resp.Window)
		if code != 0 {
			t.Fatalf("wait exit = %d, stderr:\n%s", code, stderr)
		}
		got := parseWaitJSON(t, stdout)
		if got.Window != resp.Window || got.Name != resp.Name || got.Report != resp.Report || got.Reason != "exited" {
			t.Fatalf("unexpected wait response: %+v", got)
		}
		if got.EnvProblems != 0 {
			t.Fatalf("env_problems = %d, want 0", got.EnvProblems)
		}
		data, err := os.ReadFile(resp.Report)
		if err != nil {
			t.Fatalf("read local report: %v", err)
		}
		if string(data) != "Verdict: done.\n\n## Environment problems\n\nnone\n" {
			t.Fatalf("local report = %q", data)
		}
		rexLog := rf.readLog("rex.log")
		assertContains(t, rexLog, "rpi block call -b "+resp.Block+" process")
	})

	t.Run("reads screen from remote host for harness errors", func(t *testing.T) {
		rf := newRemoteFixture(t)
		resp := launchRemoteForReturn(t, rf, "widget")
		rf.writeFixtureFile("rex-capture", "Gemini Models\n\nquota has been exceeded. Please try again later.\n")

		stdout, stderr, code := rf.run("wait", resp.Window)
		if code != 0 {
			t.Fatalf("wait exit = %d, stderr:\n%s", code, stderr)
		}
		got := parseWaitJSON(t, stdout)
		if got.Reason != "harness-error" || got.Line != "quota has been exceeded. Please try again later." {
			t.Fatalf("unexpected wait response: %+v", got)
		}
		assertContains(t, rf.readLog("rex.log"), "rpi capture -b "+resp.Block)
	})

	t.Run("stall detection stays off for remote subagents", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.setEnv("SUBAGENT_WAIT_POLL_MS", "10")
		rf.setEnv("SUBAGENT_STALL_CHECK_MS", "10")
		resp := launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()

		type result struct {
			stdout string
			stderr string
			code   int
		}
		done := make(chan result, 1)
		go func() {
			out, errOut, code := rf.run("wait", resp.Window, "--stall-seconds", "1")
			done <- result{out, errOut, code}
		}()

		waitForCondition(t, 3*time.Second, "multiple remote polls", func() bool {
			return strings.Count(rf.readLog("rex.log"), "rpi block call -b "+resp.Block+" process") >= 2
		})
		select {
		case res := <-done:
			t.Fatalf("remote wait exited early (stall detection should be off): code=%d stdout=%s stderr=%s", res.code, res.stdout, res.stderr)
		case <-time.After(1200 * time.Millisecond):
		}

		writeRemoteReport(t, rec.RemoteReport, "Done.\n")
		rf.setRexProcessBlock(resp.Block, `{"last_exit":0}`)
		res := <-done
		if res.code != 0 {
			t.Fatalf("wait exit = %d, stderr:\n%s", res.code, res.stderr)
		}
		if got := parseWaitJSON(t, res.stdout); got.Reason != "exited" {
			t.Fatalf("reason = %q, want exited", got.Reason)
		}
	})

	t.Run("report that grows is copied again before returning", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.setEnv("SUBAGENT_WAIT_POLL_MS", "10")
		rf.setEnv("SUBAGENT_REMOTE_REPORT_POLL_MS", "20")
		resp := launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		writeRemoteReport(t, rec.RemoteReport, "partial\n")

		type result struct {
			stdout string
			stderr string
			code   int
		}
		done := make(chan result, 1)
		go func() {
			out, errOut, code := rf.run("wait", resp.Window)
			done <- result{out, errOut, code}
		}()

		waitForCondition(t, 3*time.Second, "first partial report poll", func() bool {
			data, err := os.ReadFile(resp.Report)
			return err == nil && string(data) == "partial\n"
		})
		writeRemoteReport(t, rec.RemoteReport, "partial\ncomplete\n")
		rf.setRexProcessBlock(resp.Block, `{"last_exit":0}`)

		res := <-done
		if res.code != 0 {
			t.Fatalf("wait exit = %d, stderr:\n%s", res.code, res.stderr)
		}
		if got := parseWaitJSON(t, res.stdout); got.Reason != "exited" {
			t.Fatalf("reason = %q, want exited", got.Reason)
		}
		data, err := os.ReadFile(resp.Report)
		if err != nil {
			t.Fatalf("read local report: %v", err)
		}
		if string(data) != "partial\ncomplete\n" {
			t.Fatalf("final report = %q, want grown report", data)
		}
	})

	t.Run("unreachable host counts as unknown and recovers during wait", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.setEnv("SUBAGENT_WAIT_POLL_MS", "10")
		rf.setEnv("SUBAGENT_REX_TIMEOUT_MS", "1500")
		rf.setEnv("SUBAGENT_REMOTE_REPORT_POLL_MS", "20")
		resp := launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		writeRemoteReport(t, rec.RemoteReport, "Recovered report.\n")

		rf.failRexServer("rpi")
		rf.failSSHTarget("vieitesrpi")

		type result struct {
			stdout string
			stderr string
			code   int
		}
		done := make(chan result, 1)
		go func() {
			out, errOut, code := rf.run("wait", resp.Window)
			done <- result{out, errOut, code}
		}()

		waitForCondition(t, 3*time.Second, "several unreachable host polls", func() bool {
			return strings.Count(rf.readLog("rex.log"), "rpi block call -b "+resp.Block+" process") >= 2
		})
		if err := os.Remove(filepath.Join(rf.root, "rex-fail-rpi")); err != nil {
			t.Fatalf("remove rex fail: %v", err)
		}
		if err := os.Remove(filepath.Join(rf.root, "ssh-fail-vieitesrpi")); err != nil {
			t.Fatalf("remove ssh fail: %v", err)
		}
		rf.setRexProcessBlock(resp.Block, `{"last_exit":0}`)

		res := <-done
		if res.code != 0 {
			t.Fatalf("wait exit = %d, stderr:\n%s", res.code, res.stderr)
		}
		if got := parseWaitJSON(t, res.stdout); got.Reason != "exited" {
			t.Fatalf("reason = %q, want exited", got.Reason)
		}
		data, err := os.ReadFile(resp.Report)
		if err != nil {
			t.Fatalf("read local report: %v", err)
		}
		if string(data) != "Recovered report.\n" {
			t.Fatalf("local report = %q", data)
		}
	})
}
