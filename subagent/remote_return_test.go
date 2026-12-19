package subagent_test

import (
	"os"
	"os/exec"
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

func remoteRepoPath(rf *remoteFixture) string {
	return filepath.Join(rf.remoteHome, "work")
}

func gitOutput(t *testing.T, repo string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git -C %s %v: %v\n%s", repo, args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func commitRemoteFile(t *testing.T, wt, name, content string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(wt, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	gitOutput(t, wt, "add", name)
	gitOutput(t, wt, "-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "-m", "change "+name)
	return gitOutput(t, wt, "rev-parse", "HEAD")
}

func TestFetchRemoteSubagent(t *testing.T) {
	t.Parallel()

	t.Run("local subagent is a successful no-op", func(t *testing.T) {
		f := newFixture(t)
		f.seedRecord("", stateRecord{
			Window: "win-local",
			Name:   "subagent-build-local",
			Host:   "local",
		})
		_, stderr, code := f.run("fetch", "win-local")
		if code != 0 {
			t.Fatalf("fetch local exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "subagent-build-local is local; nothing to fetch")
	})

	t.Run("creates local branch and copies non-empty report", func(t *testing.T) {
		rf := newRemoteFixture(t)
		resp := launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		tip := commitRemoteFile(t, rf.remoteWorktree(rec.Name), "remote.txt", "remote work\n")
		writeRemoteReport(t, rec.RemoteReport, "Remote report.\n")

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code != 0 {
			t.Fatalf("fetch exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "created local branch "+rec.Name)
		assertContains(t, stderr, "copied report to "+rec.Report)
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != tip {
			t.Fatalf("local branch tip = %s, want %s", got, tip)
		}
		data, err := os.ReadFile(resp.Report)
		if err != nil {
			t.Fatalf("read local report: %v", err)
		}
		if string(data) != "Remote report.\n" {
			t.Fatalf("local report = %q", data)
		}
	})

	t.Run("missing remote report still fetches branch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		commitRemoteFile(t, rf.remoteWorktree(rec.Name), "remote.txt", "remote work\n")

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code != 0 {
			t.Fatalf("fetch exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "no report on rpi at "+rec.RemoteReport)
		if _, err := os.Stat(rec.Report); !os.IsNotExist(err) {
			t.Fatalf("local report should not exist, stat err = %v", err)
		}
	})

	t.Run("refuses diverged local branch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		base := gitOutput(t, rf.workRepo, "rev-parse", "HEAD")
		gitOutput(t, rf.workRepo, "checkout", "-q", "-b", rec.Name, base)
		localTip := commitRemoteFile(t, rf.workRepo, "local.txt", "local work\n")
		commitRemoteFile(t, rf.remoteWorktree(rec.Name), "remote.txt", "remote work\n")

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code == 0 {
			t.Fatalf("expected diverged fetch to fail")
		}
		assertContains(t, stderr, "local branch "+rec.Name+" has diverged from rpi/"+rec.Name)
		assertContains(t, stderr, "refusing to force-update it")
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != localTip {
			t.Fatalf("local branch changed to %s, want %s", got, localTip)
		}
	})

	t.Run("refuses to move branch checked out in a worktree", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		base := gitOutput(t, rf.workRepo, "rev-parse", "HEAD")
		linked := filepath.Join(rf.home, "linked_widget")
		gitOutput(t, rf.workRepo, "worktree", "add", "-q", "-b", rec.Name, linked, base)
		commitRemoteFile(t, rf.remoteWorktree(rec.Name), "remote.txt", "remote work\n")

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code == 0 {
			t.Fatalf("expected checked-out branch fetch to fail")
		}
		assertContains(t, stderr, "local branch "+rec.Name+" is checked out in worktree "+linked)
		assertContains(t, stderr, "refusing to move it")
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != base {
			t.Fatalf("local branch changed to %s, want unchanged %s", got, base)
		}
	})

	t.Run("targets recorded local main repo, not current directory", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		tip := commitRemoteFile(t, rf.remoteWorktree(rec.Name), "remote.txt", "remote work\n")
		other := filepath.Join(rf.home, "other")
		if err := os.MkdirAll(other, 0o755); err != nil {
			t.Fatal(err)
		}
		initGitRepo(t, other)

		_, stderr, code := rf.runInDir(other, "", "fetch", rec.Name)
		if code != 0 {
			t.Fatalf("fetch from other repo exit = %d, stderr:\n%s", code, stderr)
		}
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != tip {
			t.Fatalf("recorded repo branch tip = %s, want %s", got, tip)
		}
		if out, err := exec.Command("git", "-C", other, "show-ref", "--verify", "--quiet", "refs/heads/"+rec.Name).CombinedOutput(); err == nil {
			t.Fatalf("branch unexpectedly created in current repo: %s", out)
		}
	})
}
