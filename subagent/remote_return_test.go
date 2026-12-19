package subagent_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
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

	t.Run("remote completion in inbox returns inbox", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.setEnv("SUBAGENT_WAIT_POLL_MS", "100")
		resp := launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		if !strings.HasPrefix(rec.Caller, "recado+upstream://") {
			t.Fatalf("caller = %q, want a recado+upstream address", rec.Caller)
		}
		writeRemoteReport(t, rec.RemoteReport, "Verdict: done.\n")
		rf.setRexProcessBlock(resp.Block, `{"last_exit":null}`)
		rf.writeFixtureFile("recado-inbox.json", makeInboxJSON(t, "recado://rpi/"+resp.Name, "complete", rec.RemoteReport))

		stdout, stderr, code := rf.run("wait", resp.Window)
		if code != 0 {
			t.Fatalf("wait exit = %d, stderr:\n%s", code, stderr)
		}
		if got := parseWaitJSON(t, stdout); got.Reason != "inbox" {
			t.Fatalf("reason = %q, want inbox", got.Reason)
		}
		assertContains(t, rf.readLog("recado.log"), "inbox --peek --as recado://local/manager --json")
	})

	t.Run("remote idle agent returns idle", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.setEnv("SUBAGENT_WAIT_POLL_MS", "100")
		resp := launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		writeRemoteReport(t, rec.RemoteReport, "Verdict: done.\n")
		rf.setRexProcessBlock(resp.Block, `{"last_exit":null}`)
		rf.writeFixtureFile("recado-agents.json", `{"agents":[]}`)
		rf.writeFixtureFile("recado-agents-rpi.json", fmt.Sprintf(
			`{"agents":[{"id":%q,"address":"recado://rpi/%s","name":"widget","state":"idle"}]}`,
			resp.Name, resp.Name,
		))

		stdout, stderr, code := rf.run("wait", resp.Window, "--idle-seconds=0")
		if code != 0 {
			t.Fatalf("wait exit = %d, stderr:\n%s", code, stderr)
		}
		if got := parseWaitJSON(t, stdout); got.Reason != "idle" {
			t.Fatalf("reason = %q, want idle", got.Reason)
		}
		assertContains(t, rf.readLog("recado.log"), "agents --json --machine rpi")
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
		rf.setEnv("SUBAGENT_WAIT_POLL_MS", "300")
		rf.setEnv("SUBAGENT_STALL_CHECK_MS", "10")
		resp := launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()

		done := rf.runAsync("wait", resp.Window, "--stall-seconds", "1")

		waitForCondition(t, "five remote polls past the stall window", func() bool {
			select {
			case res := <-done:
				t.Fatalf("remote wait exited early (stall detection should be off): code=%d stdout=%s stderr=%s", res.code, res.stdout, res.stderr)
			default:
			}
			return strings.Count(rf.readLog("rex.log"), "rpi block call -b "+resp.Block+" process") >= 5
		})
		select {
		case res := <-done:
			t.Fatalf("remote wait exited early (stall detection should be off): code=%d stdout=%s stderr=%s", res.code, res.stdout, res.stderr)
		default:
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

		done := rf.runAsync("wait", resp.Window)

		waitForCondition(t, "first partial report poll", func() bool {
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
		rf.setEnv("SUBAGENT_REX_TIMEOUT_MS", "30000")
		rf.setEnv("SUBAGENT_REMOTE_REPORT_POLL_MS", "20")
		resp := launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		writeRemoteReport(t, rec.RemoteReport, "Recovered report.\n")

		rf.failRexServer("rpi")
		rf.failSSHTarget("vieitesrpi")

		done := rf.runAsync("wait", resp.Window)

		waitForCondition(t, "several unreachable host polls", func() bool {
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

	t.Run("report copy does not use TMPDIR", func(t *testing.T) {
		rf := newRemoteFixture(t)
		resp := launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		rf.setEnv("TMPDIR", filepath.Join(rf.root, "missing-tmp"))
		writeRemoteReport(t, rec.RemoteReport, "From report directory.\n")
		rf.setRexProcessBlock(resp.Block, `{"last_exit":0}`)

		stdout, stderr, code := rf.run("wait", resp.Window)
		if code != 0 {
			t.Fatalf("wait exit = %d, stderr:\n%s", code, stderr)
		}
		if got := parseWaitJSON(t, stdout); got.Reason != "exited" {
			t.Fatalf("reason = %q, want exited", got.Reason)
		}
		data, err := os.ReadFile(resp.Report)
		if err != nil {
			t.Fatalf("read local report: %v", err)
		}
		if string(data) != "From report directory.\n" {
			t.Fatalf("local report = %q", data)
		}
	})

	t.Run("final copy failure keeps waiting for host then fails with reason", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.setEnv("SUBAGENT_WAIT_POLL_MS", "10")
		rf.setEnv("SUBAGENT_REMOTE_REPORT_POLL_MS", "20")
		rf.setEnv("SUBAGENT_REX_TIMEOUT_MS", "500")
		resp := launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		writeRemoteReport(t, rec.RemoteReport, "partial\n")

		done := rf.runAsync("wait", resp.Window)

		waitForCondition(t, "partial local report", func() bool {
			data, err := os.ReadFile(resp.Report)
			return err == nil && string(data) == "partial\n"
		})
		rf.failSSHTarget("vieitesrpi")
		rf.setRexProcessBlock(resp.Block, `{"last_exit":0}`)

		var res runResult
		select {
		case res = <-done:
		case <-time.After(testWaitTimeout):
			t.Fatal("wait did not fail after copy timeout")
		}
		if res.code == 0 {
			t.Fatalf("expected wait to fail when final copy stays unreachable, stdout:\n%s", res.stdout)
		}
		assertContains(t, res.stderr, "unreachable while copying report")
		assertContains(t, res.stderr, "ssh rpi failed while copying")
		if strings.TrimSpace(res.stdout) != "" {
			t.Fatalf("wait emitted result with partial report: %q", res.stdout)
		}
		data, err := os.ReadFile(resp.Report)
		if err != nil {
			t.Fatalf("read partial local report: %v", err)
		}
		if string(data) != "partial\n" {
			t.Fatalf("local report changed while final copy failed: %q", data)
		}
	})

	t.Run("final copy failure recovers when host returns", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.setEnv("SUBAGENT_WAIT_POLL_MS", "10")
		rf.setEnv("SUBAGENT_REMOTE_REPORT_POLL_MS", "20")
		rf.setEnv("SUBAGENT_REX_TIMEOUT_MS", "30000")
		resp := launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		writeRemoteReport(t, rec.RemoteReport, "partial\n")

		done := rf.runAsync("wait", resp.Window)
		waitForCondition(t, "partial local report", func() bool {
			data, err := os.ReadFile(resp.Report)
			return err == nil && string(data) == "partial\n"
		})
		rf.failSSHTarget("vieitesrpi")
		rf.setRexProcessBlock(resp.Block, `{"last_exit":0}`)
		basePolls := strings.Count(rf.readLog("rex.log"), "rpi block call -b "+resp.Block+" process")
		waitForCondition(t, "further polls while final copy fails", func() bool {
			select {
			case res := <-done:
				t.Fatalf("wait returned while final copy failed: code=%d stdout=%s stderr=%s", res.code, res.stdout, res.stderr)
			default:
			}
			return strings.Count(rf.readLog("rex.log"), "rpi block call -b "+resp.Block+" process") >= basePolls+4
		})
		select {
		case res := <-done:
			t.Fatalf("wait returned while final copy failed: code=%d stdout=%s stderr=%s", res.code, res.stdout, res.stderr)
		default:
		}
		if err := os.Remove(filepath.Join(rf.root, "ssh-fail-vieitesrpi")); err != nil {
			t.Fatalf("remove ssh fail: %v", err)
		}
		writeRemoteReport(t, rec.RemoteReport, "partial\ncomplete\n")

		var res runResult
		select {
		case res = <-done:
		case <-time.After(testWaitTimeout):
			t.Fatal("wait did not return after host recovered")
		}
		if res.code != 0 {
			t.Fatalf("wait exit = %d, stderr:\n%s", res.code, res.stderr)
		}
		if got := parseWaitJSON(t, res.stdout); got.Reason != "exited" {
			t.Fatalf("reason = %q, want exited", got.Reason)
		}
		data, err := os.ReadFile(resp.Report)
		if err != nil {
			t.Fatalf("read final local report: %v", err)
		}
		if string(data) != "partial\ncomplete\n" {
			t.Fatalf("final report = %q", data)
		}
	})
}

func TestWaitRemoteCopyFailureEndsWait(t *testing.T) {
	t.Parallel()

	t.Run("ssh failure with healthy rex ends wait with host and ssh error", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.setEnv("SUBAGENT_WAIT_POLL_MS", "10")
		rf.setEnv("SUBAGENT_REMOTE_REPORT_POLL_MS", "20")
		rf.setEnv("SUBAGENT_REX_TIMEOUT_MS", "300")
		remoteReport := filepath.Join(rf.root, "remote-report.md")
		writeRemoteReport(t, remoteReport, "Done.\n")
		rf.seedRecord("", stateRecord{
			Window:       "win-copy-fail",
			Block:        "blk-copy-fail",
			Name:         "subagent-build-copy-fail",
			Stage:        "build",
			Item:         "copy-fail",
			Caller:       "recado://local/manager",
			CWD:          rf.workRepo,
			Host:         "rpi",
			Report:       filepath.Join(rf.root, ".agents", "reports", "copy-fail-build.md"),
			RemoteReport: remoteReport,
			BriefRead:    true,
		})
		rf.setRexProcessBlock("blk-copy-fail", `{"last_exit":null}`)
		rf.failSSHTarget("vieitesrpi")

		done := rf.runAsync("wait", "win-copy-fail")
		var res runResult
		select {
		case res = <-done:
		case <-time.After(testWaitTimeout):
			t.Fatalf("wait did not return while ssh failed; rex.log:\n%s", rf.readLog("rex.log"))
		}
		if res.code == 0 {
			t.Fatalf("expected non-zero exit, stdout:\n%s", res.stdout)
		}
		if strings.TrimSpace(res.stdout) != "" {
			t.Fatalf("wait emitted a result without the report: %q", res.stdout)
		}
		assertContains(t, res.stderr, "host rpi")
		assertContains(t, res.stderr, "ssh rpi failed while copying")
	})

	t.Run("unwritable local report directory ends wait the same way", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.setEnv("SUBAGENT_WAIT_POLL_MS", "10")
		rf.setEnv("SUBAGENT_REMOTE_REPORT_POLL_MS", "20")
		rf.setEnv("SUBAGENT_REX_TIMEOUT_MS", "300")
		remoteReport := filepath.Join(rf.root, "remote-report.md")
		writeRemoteReport(t, remoteReport, "Done.\n")
		blocker := filepath.Join(rf.root, "not-a-directory")
		if err := os.WriteFile(blocker, []byte("file\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		rf.seedRecord("", stateRecord{
			Window:       "win-unwritable",
			Block:        "blk-unwritable",
			Name:         "subagent-build-unwritable",
			Stage:        "build",
			Item:         "unwritable",
			Caller:       "recado://local/manager",
			CWD:          rf.workRepo,
			Host:         "rpi",
			Report:       filepath.Join(blocker, "report.md"),
			RemoteReport: remoteReport,
			BriefRead:    true,
		})
		rf.setRexProcessBlock("blk-unwritable", `{"last_exit":null}`)

		done := rf.runAsync("wait", "win-unwritable")
		var res runResult
		select {
		case res = <-done:
		case <-time.After(testWaitTimeout):
			t.Fatalf("wait did not return while local report directory was unwritable")
		}
		if res.code == 0 {
			t.Fatalf("expected non-zero exit, stdout:\n%s", res.stdout)
		}
		if strings.TrimSpace(res.stdout) != "" {
			t.Fatalf("wait emitted a result without the report: %q", res.stdout)
		}
		assertContains(t, res.stderr, "host rpi")
		assertContains(t, res.stderr, "cannot create report directory")
	})
}

func TestWaitSignalStopsReportCopy(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		sig   syscall.Signal
		group bool
	}{
		{name: "SIGINT", sig: syscall.SIGINT, group: true},
		{name: "SIGTERM", sig: syscall.SIGTERM, group: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rf := newRemoteFixture(t)
			rf.setEnv("SUBAGENT_WAIT_POLL_MS", "10")
			rf.setEnv("SUBAGENT_REMOTE_REPORT_POLL_MS", "20")
			rf.setEnv("SUBAGENT_REX_TIMEOUT_MS", "60000")
			remoteReport := filepath.Join(rf.root, "remote-report.md")
			writeRemoteReport(t, remoteReport, "Done.\n")
			report := filepath.Join(rf.root, ".agents", "reports", "signal-build.md")
			if err := os.MkdirAll(filepath.Dir(report), 0o755); err != nil {
				t.Fatal(err)
			}
			rf.seedRecord("", stateRecord{
				Window:       "win-copy-signal",
				Block:        "blk-copy-signal",
				Name:         "subagent-build-copy-signal",
				Stage:        "build",
				Item:         "copy-signal",
				Caller:       "recado://local/manager",
				CWD:          rf.workRepo,
				Host:         "rpi",
				Report:       report,
				RemoteReport: remoteReport,
				BriefRead:    true,
			})
			rf.setRexProcessBlock("blk-copy-signal", `{"last_exit":null}`)

			sshPath := filepath.Join(rf.binDir, "ssh")
			orig, err := os.ReadFile(sshPath)
			if err != nil {
				t.Fatal(err)
			}
			pidPath := filepath.Join(rf.root, "copy-ssh.pid")
			writeExe(t, sshPath, fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *'exit 3; fi; cat'*) echo $$ > %s; exec sleep 20 ;; esac\n%s",
				pidPath, strings.TrimPrefix(string(orig), "#!/bin/sh\n")))

			cmd := exec.Command(binaryPath, "wait", "win-copy-signal")
			cmd.Dir = rf.workRepo
			cmd.Env = rf.buildEnv()
			if tc.group {
				cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			}
			var out bytes.Buffer
			cmd.Stdout = &out
			cmd.Stderr = &out
			proc := startCmd(t, cmd)
			pid := waitForPIDFile(t, pidPath)
			registerPIDCleanup(t, pid)
			if tc.group {
				if err := syscall.Kill(-cmd.Process.Pid, tc.sig); err != nil {
					t.Fatalf("signal process group: %v", err)
				}
			} else if err := cmd.Process.Signal(tc.sig); err != nil {
				t.Fatalf("signal wait: %v", err)
			}
			if err := proc.wait(); err == nil {
				t.Fatalf("expected wait to stop after %s; output:\n%s", tc.name, out.String())
			}
			waitForCondition(t, "copy ssh stopped", func() bool {
				return !pidAlive(pid)
			})
			entries, err := os.ReadDir(filepath.Dir(report))
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".subagent-report-") {
					t.Fatalf("temporary report left behind: %s", entry.Name())
				}
			}
		})
	}
}

func failSSHContaining(t *testing.T, rf *remoteFixture, pattern string) {
	t.Helper()
	sshPath := filepath.Join(rf.binDir, "ssh")
	orig, err := os.ReadFile(sshPath)
	if err != nil {
		t.Fatal(err)
	}
	writeExe(t, sshPath, fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *'%s'*) exit 1 ;; esac\n%s",
		pattern, strings.TrimPrefix(string(orig), "#!/bin/sh\n")))
}

func TestFetchSignalStopsReportCopy(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		sig   syscall.Signal
		group bool
	}{
		{name: "SIGINT", sig: syscall.SIGINT, group: true},
		{name: "SIGTERM", sig: syscall.SIGTERM, group: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rf := newRemoteFixture(t)
			launchRemoteForReturn(t, rf, "widget")
			rec := rf.onlyRecord()
			writeRemoteReport(t, rec.RemoteReport, "Done.\n")

			sshPath := filepath.Join(rf.binDir, "ssh")
			orig, err := os.ReadFile(sshPath)
			if err != nil {
				t.Fatal(err)
			}
			pidPath := filepath.Join(rf.root, "copy-ssh.pid")
			writeExe(t, sshPath, fmt.Sprintf("#!/bin/sh\ncase \"$*\" in *'exit 3; fi; cat'*) echo $$ > %s; exec sleep 5 ;; esac\n%s",
				pidPath, strings.TrimPrefix(string(orig), "#!/bin/sh\n")))

			cmd := exec.Command(binaryPath, "fetch", rec.Name)
			cmd.Dir = rf.workRepo
			cmd.Env = rf.buildEnv()
			if tc.group {
				cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			}
			var out bytes.Buffer
			cmd.Stdout = &out
			cmd.Stderr = &out
			proc := startCmd(t, cmd)
			pid := waitForPIDFile(t, pidPath)
			registerPIDCleanup(t, pid)
			if tc.group {
				if err := syscall.Kill(-cmd.Process.Pid, tc.sig); err != nil {
					t.Fatalf("signal process group: %v", err)
				}
			} else if err := cmd.Process.Signal(tc.sig); err != nil {
				t.Fatalf("signal fetch: %v", err)
			}
			if err := proc.wait(); err == nil {
				t.Fatalf("expected fetch to stop after %s; output:\n%s", tc.name, out.String())
			}
			waitForCondition(t, "fetch report ssh stopped", func() bool {
				return !pidAlive(pid)
			})
			entries, err := os.ReadDir(filepath.Dir(rec.Report))
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".subagent-report-") {
					t.Fatalf("temporary report left behind: %s", entry.Name())
				}
			}
		})
	}
}

func assertNoPrivateRefs(t *testing.T, rf *remoteFixture) {
	t.Helper()
	if refs := gitOutput(t, rf.workRepo, "for-each-ref", "--format=%(refname)", "refs/subagent"); refs != "" {
		t.Fatalf("private fetch refs left behind:\n%s", refs)
	}
}

func TestFetchSignalStopsGitFetch(t *testing.T) {
	rf := newRemoteFixture(t)
	launchRemoteForReturn(t, rf, "widget")
	rec := rf.onlyRecord()
	writeRemoteReport(t, rec.RemoteReport, "Done.\n")

	releaseGate := newFIFOGate(t, filepath.Join(rf.root, "git-fetch-gate"))
	sshPath := filepath.Join(rf.binDir, "ssh")
	orig, err := os.ReadFile(sshPath)
	if err != nil {
		t.Fatal(err)
	}
	writeExe(t, sshPath, fmt.Sprintf(`#!/bin/sh
case "$*" in *'git-upload-pack'*)
    echo $$ > "$FIXTURE_DIR/git-fetch.pid"
    exec 3< "$FIXTURE_DIR/git-fetch-gate"
    read -r _ <&3 || true
    exec 3<&-
    exit 1
    ;;
esac
%s`, strings.TrimPrefix(string(orig), "#!/bin/sh\n")))

	cmd := exec.Command(binaryPath, "fetch", rec.Name)
	cmd.Dir = rf.workRepo
	cmd.Env = rf.buildEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	proc := startCmd(t, cmd, releaseGate)
	pid := waitForPIDFile(t, filepath.Join(rf.root, "git-fetch.pid"))
	registerPIDCleanup(t, pid)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("signal fetch: %v", err)
	}
	if err := proc.wait(); err == nil {
		t.Fatalf("expected fetch to stop after SIGTERM; stderr:\n%s", stderr.String())
	}
	waitForCondition(t, "git fetch ssh stopped", func() bool {
		return !pidAlive(pid)
	})
}

func TestFetchIgnoredSignalsDoNotStopFetch(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		sig  syscall.Signal
	}{
		{name: "SIGHUP", sig: syscall.SIGHUP},
		{name: "SIGINT", sig: syscall.SIGINT},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rf := newRemoteFixture(t)
			launchRemoteForReturn(t, rf, "widget")
			rec := rf.onlyRecord()
			writeRemoteReport(t, rec.RemoteReport, "Done.\n")

			releaseGate := newFIFOGate(t, filepath.Join(rf.root, "copy-gate"))
			sshPath := filepath.Join(rf.binDir, "ssh")
			orig, err := os.ReadFile(sshPath)
			if err != nil {
				t.Fatal(err)
			}
			writeExe(t, sshPath, fmt.Sprintf(`#!/bin/sh
case "$*" in *'exit 3; fi; cat'*)
    echo $$ > "$FIXTURE_DIR/ignored-copy.pid"
    exec 3< "$FIXTURE_DIR/copy-gate"
    read -r _ <&3 || true
    exec 3<&-
    ;;
esac
%s`, strings.TrimPrefix(string(orig), "#!/bin/sh\n")))

			cmd := exec.Command("/bin/sh", "-c", fmt.Sprintf("trap '' HUP INT TERM; exec '%s' fetch '%s'", binaryPath, rec.Name))
			cmd.Dir = rf.workRepo
			cmd.Env = rf.buildEnv()
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			proc := startCmd(t, cmd, releaseGate)
			pid := waitForPIDFile(t, filepath.Join(rf.root, "ignored-copy.pid"))
			registerPIDCleanup(t, pid)
			if err := cmd.Process.Signal(tc.sig); err != nil {
				t.Fatalf("send %s: %v", tc.name, err)
			}
			releaseGate()
			if err := proc.wait(); err != nil {
				t.Fatalf("fetch failed after ignored %s: %v\nstderr:\n%s", tc.name, err, stderr.String())
			}
			data, err := os.ReadFile(rec.Report)
			if err != nil {
				t.Fatalf("read copied report: %v", err)
			}
			if string(data) != "Done.\n" {
				t.Fatalf("copied report = %q", data)
			}
		})
	}
}

func remoteRepoPath(rf *remoteFixture) string {
	return filepath.Join(rf.remoteHome, "work")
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

	t.Run("fetches commits on detached worktree HEAD", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		gitOutput(t, rec.CWD, "checkout", "-q", "--detach")
		tip := commitRemoteFile(t, rec.CWD, "detached.txt", "detached work\n")

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code != 0 {
			t.Fatalf("fetch detached HEAD exit = %d, stderr:\n%s", code, stderr)
		}
		if out, err := exec.Command("git", "-C", rf.workRepo, "cat-file", "-e", tip+"^{commit}").CombinedOutput(); err != nil {
			t.Fatalf("detached HEAD commit %s missing locally: %v\n%s", tip, err, out)
		}
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != tip {
			t.Fatalf("local branch tip = %s, want detached HEAD %s\nstderr:\n%s", got, tip, stderr)
		}
	})

	t.Run("saves diverged remote worktree HEAD on a second local branch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		repo := remoteRepoPath(rf)
		base := gitOutput(t, repo, "rev-parse", "refs/heads/"+rec.Name)
		gitOutput(t, rec.CWD, "checkout", "-q", "--detach")
		head := commitRemoteFile(t, rec.CWD, "detached.txt", "detached work\n")
		branchWT := filepath.Join(rf.home, "branch_moved")
		gitOutput(t, repo, "worktree", "add", "-q", "--detach", branchWT, base)
		branchTip := commitRemoteFile(t, branchWT, "branch.txt", "branch work\n")
		gitOutput(t, repo, "worktree", "remove", branchWT)
		gitOutput(t, repo, "update-ref", "refs/heads/"+rec.Name, branchTip)

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code != 0 {
			t.Fatalf("fetch diverged HEAD and branch exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "have diverged")
		assertContains(t, stderr, "saving HEAD on local branch "+rec.Name+"-head")
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != branchTip {
			t.Fatalf("local branch tip = %s, want remote branch tip %s", got, branchTip)
		}
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name+"-head"); got != head {
			t.Fatalf("local %s-head tip = %s, want worktree HEAD %s", rec.Name, got, head)
		}
		assertNoPrivateRefs(t, rf)
		if _, stderr, code := rf.runInDir(rf.workRepo, "", "close", rec.Name); code != 0 {
			t.Fatalf("close after diverged fetch exit = %d, stderr:\n%s", code, stderr)
		}
		rf.assertNoBranchesOrWorktrees(t)
	})

	t.Run("accepts newer commit when remote branch moves during fetch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		checked := commitRemoteFile(t, rec.CWD, "checked.txt", "checked work\n")
		sshPath := filepath.Join(rf.binDir, "ssh")
		orig, err := os.ReadFile(sshPath)
		if err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(rf.root, "branch-moved")
		hook := fmt.Sprintf("case \"$*\" in *'git-upload-pack'*) if [ ! -f %q ]; then touch %q; git -C %q -c user.email=a@b -c user.name=a commit -q --allow-empty -m moved; fi ;; esac\n",
			marker, marker, rec.CWD)
		writeExe(t, sshPath, "#!/bin/sh\n"+hook+strings.TrimPrefix(string(orig), "#!/bin/sh\n"))

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code != 0 {
			t.Fatalf("fetch exit = %d, stderr:\n%s", code, stderr)
		}
		got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name)
		if got != checked && exec.Command("git", "-C", rf.workRepo, "merge-base", "--is-ancestor", checked, got).Run() != nil {
			t.Fatalf("local branch tip = %s, want checked commit %s or a newer commit containing it", got, checked)
		}
	})

	t.Run("refuses unrelated commit when remote branch is rewritten during fetch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		base := gitOutput(t, rec.CWD, "rev-parse", "HEAD")
		checked := commitRemoteFile(t, rec.CWD, "checked.txt", "checked work\n")
		sshPath := filepath.Join(rf.binDir, "ssh")
		orig, err := os.ReadFile(sshPath)
		if err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(rf.root, "branch-rewritten")
		hook := fmt.Sprintf("case \"$*\" in *'git-upload-pack'*) if [ ! -f %q ]; then touch %q; git -C %q reset -q --hard %s; git -C %q -c user.email=a@b -c user.name=a commit -q --allow-empty -m unrelated; fi ;; esac\n",
			marker, marker, rec.CWD, base, rec.CWD)
		writeExe(t, sshPath, "#!/bin/sh\n"+hook+strings.TrimPrefix(string(orig), "#!/bin/sh\n"))

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code == 0 {
			t.Fatalf("expected rewritten remote branch fetch to fail, checked %s", checked)
		}
		assertContains(t, stderr, "does not contain "+checked)
		assertContains(t, stderr, "refusing to update local branch "+rec.Name)
		if out, err := exec.Command("git", "-C", rf.workRepo, "show-ref", "--verify", "--quiet", "refs/heads/"+rec.Name).CombinedOutput(); err == nil {
			t.Fatalf("rewritten branch fetch unexpectedly created local branch: %s", out)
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
		localWorktree := filepath.Join(rf.home, "local_diverged")
		gitOutput(t, rf.workRepo, "worktree", "add", "-q", "-b", rec.Name, localWorktree, base)
		localTip := commitRemoteFile(t, localWorktree, "local.txt", "local work\n")
		gitOutput(t, rf.workRepo, "worktree", "remove", localWorktree)
		commitRemoteFile(t, rf.remoteWorktree(rec.Name), "remote.txt", "remote work\n")

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code == 0 {
			t.Fatalf("expected diverged fetch to fail")
		}
		assertContains(t, stderr, "local branch "+rec.Name+" has diverged from rpi/"+rec.Name)
		assertContains(t, stderr, "refusing to force-update it")
		assertContains(t, stderr, "rename it with `git branch -m "+rec.Name+" "+rec.Name+"-old`, then run `subagent fetch "+rec.Name+"` again")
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
		assertContains(t, stderr, "switch that worktree to another branch first")
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != base {
			t.Fatalf("local branch changed to %s, want unchanged %s", got, base)
		}
	})

	t.Run("refuses diverged branch checked out in a worktree", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		base := gitOutput(t, rf.workRepo, "rev-parse", "HEAD")
		linked := filepath.Join(rf.home, "linked_diverged")
		gitOutput(t, rf.workRepo, "worktree", "add", "-q", "-b", rec.Name, linked, base)
		localTip := commitRemoteFile(t, linked, "local.txt", "local work\n")
		commitRemoteFile(t, rf.remoteWorktree(rec.Name), "remote.txt", "remote work\n")

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code == 0 {
			t.Fatalf("expected diverged checked-out branch fetch to fail")
		}
		assertContains(t, stderr, "local branch "+rec.Name+" has diverged from rpi/"+rec.Name)
		assertContains(t, stderr, "refusing to force-update it")
		assertContains(t, stderr, "rename it with `git branch -m "+rec.Name+" "+rec.Name+"-old`, then run `subagent fetch "+rec.Name+"` again")
		assertNotContains(t, stderr, "checked out in worktree")
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != localTip {
			t.Fatalf("local branch changed to %s, want %s", got, localTip)
		}
	})

	t.Run("refuses diverged local head branch with rename guidance", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		repo := remoteRepoPath(rf)
		base := gitOutput(t, repo, "rev-parse", "refs/heads/"+rec.Name)

		headBranch := rec.Name + "-head"
		localHeadWT := filepath.Join(rf.home, "local_head_diverged")
		gitOutput(t, rf.workRepo, "worktree", "add", "-q", "-b", headBranch, localHeadWT, base)
		localHeadTip := commitRemoteFile(t, localHeadWT, "local-head.txt", "local head\n")
		gitOutput(t, rf.workRepo, "worktree", "remove", localHeadWT)

		gitOutput(t, rec.CWD, "checkout", "-q", "--detach")
		commitRemoteFile(t, rec.CWD, "detached.txt", "detached work\n")
		branchWT := filepath.Join(rf.home, "branch_moved_head")
		gitOutput(t, repo, "worktree", "add", "-q", "--detach", branchWT, base)
		branchTip := commitRemoteFile(t, branchWT, "branch.txt", "branch work\n")
		gitOutput(t, repo, "worktree", "remove", branchWT)
		gitOutput(t, repo, "update-ref", "refs/heads/"+rec.Name, branchTip)

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code == 0 {
			t.Fatalf("expected diverged head branch fetch to fail")
		}
		assertContains(t, stderr, "local branch "+headBranch+" has diverged from rpi/"+headBranch)
		assertContains(t, stderr, "refusing to force-update it")
		assertContains(t, stderr, "rename it with `git branch -m "+headBranch+" "+headBranch+"-old`, then run `subagent fetch "+rec.Name+"` again")
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+headBranch); got != localHeadTip {
			t.Fatalf("local head branch changed to %s, want %s", got, localHeadTip)
		}
		assertNoPrivateRefs(t, rf)
	})

	t.Run("refuses to move head branch checked out in a worktree", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		repo := remoteRepoPath(rf)
		base := gitOutput(t, repo, "rev-parse", "refs/heads/"+rec.Name)

		headBranch := rec.Name + "-head"
		linked := filepath.Join(rf.home, "linked_head")
		gitOutput(t, rf.workRepo, "worktree", "add", "-q", "-b", headBranch, linked, base)

		gitOutput(t, rec.CWD, "checkout", "-q", "--detach")
		commitRemoteFile(t, rec.CWD, "detached.txt", "detached work\n")
		branchWT := filepath.Join(rf.home, "branch_moved_head_checked_out")
		gitOutput(t, repo, "worktree", "add", "-q", "--detach", branchWT, base)
		branchTip := commitRemoteFile(t, branchWT, "branch.txt", "branch work\n")
		gitOutput(t, repo, "worktree", "remove", branchWT)
		gitOutput(t, repo, "update-ref", "refs/heads/"+rec.Name, branchTip)

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code == 0 {
			t.Fatalf("expected checked-out head branch fetch to fail")
		}
		assertContains(t, stderr, "local branch "+headBranch+" is checked out in worktree "+linked)
		assertContains(t, stderr, "refusing to move it")
		assertContains(t, stderr, "switch that worktree to another branch first")
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+headBranch); got != base {
			t.Fatalf("local head branch changed to %s, want unchanged %s", got, base)
		}
		assertNoPrivateRefs(t, rf)
	})

	t.Run("forces C locale for git fetch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		commitRemoteFile(t, rf.remoteWorktree(rec.Name), "remote.txt", "remote work\n")
		realGit, err := exec.LookPath("git")
		if err != nil {
			t.Fatalf("lookpath git: %v", err)
		}
		envLog := filepath.Join(rf.root, "git-env.log")
		writeExe(t, filepath.Join(rf.binDir, "git"), fmt.Sprintf(
			"#!/bin/sh\nprintf 'LC_ALL=%%s args=%%s\\n' \"${LC_ALL-<unset>}\" \"$*\" >> %q\nexec %q \"$@\"\n",
			envLog, realGit))
		rf.setEnv("LC_ALL", "es_ES.UTF-8")

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code != 0 {
			t.Fatalf("fetch exit = %d, stderr:\n%s", code, stderr)
		}
		data, err := os.ReadFile(envLog)
		if err != nil {
			t.Fatalf("read git env log: %v", err)
		}
		var fetchLine string
		for _, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, " fetch ") {
				fetchLine = line
				break
			}
		}
		if fetchLine == "" {
			t.Fatalf("no git fetch invocation logged:\n%s", data)
		}
		if !strings.HasPrefix(fetchLine, "LC_ALL=C ") {
			t.Fatalf("git fetch env = %q, want LC_ALL=C", fetchLine)
		}
	})

	t.Run("fast-forwards existing local branch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		base := gitOutput(t, rf.workRepo, "rev-parse", "HEAD")
		gitOutput(t, rf.workRepo, "branch", rec.Name, base)
		tip := commitRemoteFile(t, rf.remoteWorktree(rec.Name), "remote.txt", "remote work\n")

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code != 0 {
			t.Fatalf("fetch exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "fast-forwarded local branch "+rec.Name+" to "+tip)
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != tip {
			t.Fatalf("local branch tip = %s, want %s", got, tip)
		}
	})

	t.Run("reports local branch that already matches", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		base := gitOutput(t, rf.workRepo, "rev-parse", "HEAD")
		gitOutput(t, rf.workRepo, "branch", rec.Name, base)

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code != 0 {
			t.Fatalf("fetch exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "local branch "+rec.Name+" already matches rpi/"+rec.Name)
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != base {
			t.Fatalf("local branch tip = %s, want %s", got, base)
		}
	})

	t.Run("reports local branch that already contains remote", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		base := gitOutput(t, rf.workRepo, "rev-parse", "HEAD")
		localWorktree := filepath.Join(rf.home, "local_ahead")
		gitOutput(t, rf.workRepo, "worktree", "add", "-q", "-b", rec.Name, localWorktree, base)
		localTip := commitRemoteFile(t, localWorktree, "local.txt", "local work\n")
		gitOutput(t, rf.workRepo, "worktree", "remove", localWorktree)

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code != 0 {
			t.Fatalf("fetch exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "local branch "+rec.Name+" already contains rpi/"+rec.Name)
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != localTip {
			t.Fatalf("local branch tip = %s, want %s", got, localTip)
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

	t.Run("parallel fetch keeps every branch at its own commit", func(t *testing.T) {
		rf := newRemoteFixture(t)
		type target struct{ name, tip string }
		var targets []target
		for _, item := range []string{"a", "b", "c", "d"} { // a is a reviewer and commits nothing
			resp := launchRemoteForReturn(t, rf, item)
			name := resp.Name
			if item != "a" {
				commitRemoteFile(t, rf.remoteWorktree(name), item+".txt", item+"\n")
			}
			targets = append(targets, target{name, gitOutput(t, rf.remoteWorktree(name), "rev-parse", "HEAD")})
		}
		for round := 0; round < 8; round++ {
			codes := make([]int, len(targets))
			stderrs := make([]string, len(targets))
			var wg sync.WaitGroup
			for i, tg := range targets {
				wg.Add(1)
				go func(i int, name string) {
					defer wg.Done()
					_, stderrs[i], codes[i] = rf.runInDir(rf.workRepo, "", "fetch", name)
				}(i, tg.name)
			}
			wg.Wait()
			for i, tg := range targets {
				if codes[i] != 0 {
					t.Fatalf("round %d fetch %s exit = %d, stderr:\n%s", round, tg.name, codes[i], stderrs[i])
				}
				if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+tg.name); got != tg.tip {
					t.Fatalf("round %d local branch %s = %s, want %s\nstderr:\n%s", round, tg.name, got, tg.tip, stderrs[i])
				}
			}
			assertNoPrivateRefs(t, rf)
			for _, tg := range targets {
				gitOutput(t, rf.workRepo, "update-ref", "-d", "refs/heads/"+tg.name)
			}
		}
	})

	t.Run("refuses to move local branch being rebased", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		commitRemoteFile(t, rf.remoteWorktree(rec.Name), "x.txt", "x\n")
		if _, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name); code != 0 {
			t.Fatalf("first fetch exit = %d, stderr:\n%s", code, stderr)
		}
		wt := filepath.Join(rf.root, "local-rebase")
		gitOutput(t, rf.workRepo, "worktree", "add", "-q", wt, rec.Name)
		editor := filepath.Join(rf.root, "sequence-editor.sh")
		writeExe(t, editor, `#!/bin/sh
out="$1.new"
while IFS= read -r line; do
  case "$line" in
    pick\ *) line="edit ${line#pick }" ;;
  esac
  printf '%s\n' "$line"
done < "$1" > "$out" && mv "$out" "$1"
`)
		env := append(rf.buildEnv(),
			"GIT_SEQUENCE_EDITOR="+editor,
			"GIT_EDITOR=true",
			"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@b",
			"GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@b",
		)
		rebase := exec.Command("git", "-C", wt, "rebase", "-i", "HEAD~1")
		rebase.Env = env
		if out, err := rebase.CombinedOutput(); err != nil {
			t.Fatalf("start rebase: %v\n%s", err, out)
		}
		local := exec.Command("git", "-C", wt, "commit", "-q", "--allow-empty", "-m", "local work")
		local.Env = env
		if out, err := local.CombinedOutput(); err != nil {
			t.Fatalf("local commit during rebase: %v\n%s", err, out)
		}
		before := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name)
		commitRemoteFile(t, rf.remoteWorktree(rec.Name), "y.txt", "y\n")

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code == 0 {
			t.Fatalf("expected fetch to refuse moving a branch during rebase")
		}
		assertContains(t, stderr, "local branch "+rec.Name+" is checked out in worktree")
		assertContains(t, stderr, "refusing to move it")
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != before {
			t.Fatalf("rebased local branch moved to %s, want unchanged %s", got, before)
		}
		assertNoPrivateRefs(t, rf)

		cont := exec.Command("git", "-C", wt, "rebase", "--continue")
		cont.Env = append(env, "GIT_EDITOR=true")
		if out, err := cont.CombinedOutput(); err != nil {
			t.Fatalf("rebase --continue: %v\n%s", err, out)
		}
	})

	t.Run("recovers after SIGTERM during branch update", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		tip := commitRemoteFile(t, rf.remoteWorktree(rec.Name), "x.txt", "x\n")
		gatePath := filepath.Join(rf.root, "ref-gate")
		releaseGate := newFIFOGate(t, gatePath)
		marker := filepath.Join(rf.root, "ref-prepared")
		hook := filepath.Join(rf.workRepo, ".git", "hooks", "reference-transaction")
		if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
			t.Fatalf("create hooks dir: %v", err)
		}
		writeExe(t, hook, fmt.Sprintf(`#!/bin/sh
exec >/dev/null 2>&1
if [ "$1" = prepared ]; then
  input=$(cat)
  case "$input" in *"refs/heads/%s"*)
    if [ ! -f %q ]; then
      echo locked > %q
      exec 3< %q
      read -r _ <&3 || true
      exec 3<&-
    fi
  ;; esac
fi
exit 0
`, rec.Name, marker, marker, gatePath))
		cmd := exec.Command(binaryPath, "fetch", rec.Name)
		cmd.Dir = rf.workRepo
		cmd.Env = rf.buildEnv()
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		proc := startCmd(t, cmd, releaseGate)
		waitForFile(t, marker)
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("signal fetch: %v", err)
		}
		if err := proc.wait(); err == nil {
			t.Fatalf("expected fetch to stop after SIGTERM; stderr:\n%s", stderr.String())
		}
		releaseGate()
		_, after, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code != 0 {
			t.Fatalf("fetch after interrupted branch update exit = %d, stderr:\n%s", code, after)
		}
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != tip {
			t.Fatalf("local branch tip = %s, want %s", got, tip)
		}
		assertNoPrivateRefs(t, rf)
	})

	t.Run("refuses worktree HEAD rewritten during fetch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		gitOutput(t, rec.CWD, "checkout", "-q", "--detach")
		head := commitRemoteFile(t, rec.CWD, "head.txt", "head\n")
		base := gitOutput(t, rec.CWD, "rev-parse", "refs/heads/"+rec.Name)
		sshPath := filepath.Join(rf.binDir, "ssh")
		orig, err := os.ReadFile(sshPath)
		if err != nil {
			t.Fatal(err)
		}
		first := filepath.Join(rf.root, "head-fetch-first")
		second := filepath.Join(rf.root, "head-fetch-second")
		hook := fmt.Sprintf(`case "$*" in *'git-upload-pack'*)
    if [ ! -f %q ]; then touch %q
    elif [ ! -f %q ]; then
      touch %q
      git -C %q reset -q --hard %s
      git -C %q -c user.email=a@b -c user.name=a commit -q --allow-empty -m rewritten
    fi
  ;; esac
`, first, first, second, second, rec.CWD, base, rec.CWD)
		writeExe(t, sshPath, "#!/bin/sh\n"+hook+strings.TrimPrefix(string(orig), "#!/bin/sh\n"))

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code == 0 {
			t.Fatalf("expected fetch to refuse rewritten worktree HEAD")
		}
		assertContains(t, stderr, "worktree HEAD "+head)
		assertContains(t, stderr, "does not contain it")
		assertContains(t, stderr, "refusing to update local branch "+rec.Name)
		if out, err := exec.Command("git", "-C", rf.workRepo, "show-ref", "--verify", "--quiet", "refs/heads/"+rec.Name).CombinedOutput(); err == nil {
			t.Fatalf("rewritten HEAD fetch unexpectedly created local branch: %s", out)
		}
		assertNoPrivateRefs(t, rf)
	})

	t.Run("updates branch when worktree HEAD is behind it", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		base := gitOutput(t, rec.CWD, "rev-parse", "refs/heads/"+rec.Name)
		gitOutput(t, rec.CWD, "checkout", "-q", "--detach")
		aheadWT := filepath.Join(rf.remoteHome, "ahead")
		gitOutput(t, remoteRepoPath(rf), "worktree", "add", "-q", "-b", "tmp-ahead", aheadWT, base)
		ahead := commitRemoteFile(t, aheadWT, "ahead.txt", "ahead\n")
		gitOutput(t, remoteRepoPath(rf), "worktree", "remove", aheadWT)
		gitOutput(t, remoteRepoPath(rf), "update-ref", "refs/heads/"+rec.Name, ahead)
		gitOutput(t, remoteRepoPath(rf), "branch", "-D", "tmp-ahead")

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code != 0 {
			t.Fatalf("fetch exit = %d, stderr:\n%s", code, stderr)
		}
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != ahead {
			t.Fatalf("local branch tip = %s, want branch tip %s", got, ahead)
		}
		if out, err := exec.Command("git", "-C", rf.workRepo, "show-ref", "--verify", "--quiet", "refs/heads/"+rec.Name+"-head").CombinedOutput(); err == nil {
			t.Fatalf("unexpected %s-head branch created: %s", rec.Name, out)
		}
		assertNotContains(t, stderr, "have diverged")
		assertNoPrivateRefs(t, rf)
	})

	t.Run("refuses local branch moved during fetch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		base := gitOutput(t, rf.workRepo, "rev-parse", "HEAD")
		gitOutput(t, rf.workRepo, "branch", rec.Name, base)
		divergeWT := filepath.Join(rf.home, "local-diverge")
		gitOutput(t, rf.workRepo, "worktree", "add", "-q", "-b", "local-diverge", divergeWT, base)
		moved := commitRemoteFile(t, divergeWT, "moved.txt", "moved\n")
		gitOutput(t, rf.workRepo, "worktree", "remove", divergeWT)
		commitRemoteFile(t, rf.remoteWorktree(rec.Name), "remote.txt", "remote work\n")
		sshPath := filepath.Join(rf.binDir, "ssh")
		orig, err := os.ReadFile(sshPath)
		if err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(rf.root, "local-moved")
		hook := fmt.Sprintf("case \"$*\" in *'git-upload-pack'*) if [ ! -f %q ]; then touch %q; git -C %q update-ref refs/heads/%s %s; fi ;; esac\n",
			marker, marker, rf.workRepo, rec.Name, moved)
		writeExe(t, sshPath, "#!/bin/sh\n"+hook+strings.TrimPrefix(string(orig), "#!/bin/sh\n"))

		_, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name)
		if code == 0 {
			t.Fatalf("expected fetch to refuse local branch moved during fetch; stderr:\n%s", stderr)
		}
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != moved {
			t.Fatalf("local branch tip = %s, want moved commit %s", got, moved)
		}
		assertNoPrivateRefs(t, rf)
	})
}

func TestCloseRemoteSubagent(t *testing.T) {
	t.Parallel()

	t.Run("removes window worktree branch and record without copying report", func(t *testing.T) {
		rf := newRemoteFixture(t)
		resp := launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()

		_, stderr, code := rf.run("close", rec.Name)
		if code != 0 {
			t.Fatalf("close exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "closed window "+resp.Window+" on rpi")
		assertContains(t, stderr, "removed remote worktree "+rec.CWD)
		assertContains(t, rf.readLog("rex.log"), "rpi window close "+resp.Window)
		if _, err := os.Stat(rf.remoteWorktree(rec.Name)); !os.IsNotExist(err) {
			t.Fatalf("remote worktree survived close: stat err=%v", err)
		}
		if out, err := exec.Command("git", "-C", remoteRepoPath(rf), "show-ref", "--verify", "--quiet", "refs/heads/"+rec.Name).CombinedOutput(); err == nil {
			t.Fatalf("remote branch survived close: %s", out)
		}
		if files := rf.stateFiles(); len(files) != 0 {
			t.Fatalf("close kept records: %v", files)
		}
		if _, err := os.Stat(rec.Report); !os.IsNotExist(err) {
			t.Fatalf("close should not copy report, stat err=%v", err)
		}
	})

	t.Run("resolves recado://HOST/name", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()

		_, stderr, code := rf.run("close", "recado://rpi/"+rec.Name)
		if code != 0 {
			t.Fatalf("close recado://rpi exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "closed window "+rec.Window+" on rpi")
		if files := rf.stateFiles(); len(files) != 0 {
			t.Fatalf("recado://rpi close kept records: %v", files)
		}
	})

	t.Run("refuses unfetched commits then succeeds after fetch and close rerun", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		remoteTip := commitRemoteFile(t, rf.remoteWorktree(rec.Name), "remote.txt", "remote work\n")

		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected close to refuse unfetched commits")
		}
		assertContains(t, stderr, "closed window "+rec.Window+" on rpi")
		assertContains(t, stderr, "not in the local repo")
		assertContains(t, stderr, "subagent fetch "+rec.Name)
		assertContains(t, stderr, "then `subagent close "+rec.Name)
		if _, err := os.Stat(rec.Report); !os.IsNotExist(err) {
			t.Fatalf("refused close should not copy report, stat err=%v", err)
		}
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("refused close dropped record: %v", rf.stateFiles())
		}
		if _, err := os.Stat(rf.remoteWorktree(rec.Name)); err != nil {
			t.Fatalf("refused close removed worktree: %v", err)
		}
		if out, err := exec.Command("git", "-C", remoteRepoPath(rf), "rev-parse", "--verify", "refs/heads/"+rec.Name).CombinedOutput(); err != nil {
			t.Fatalf("refused close removed branch: %v\n%s", err, out)
		}
		if err := exec.Command("git", "-C", rf.workRepo, "cat-file", "-e", remoteTip+"^{commit}").Run(); err == nil {
			t.Fatalf("refused close unexpectedly fetched %s", remoteTip)
		}

		if _, stderr, code := rf.run("fetch", rec.Name); code != 0 {
			t.Fatalf("fetch exit = %d, stderr:\n%s", code, stderr)
		}
		_, stderr, code = rf.run("close", rec.Name)
		if code != 0 {
			t.Fatalf("close after fetch exit = %d, stderr:\n%s", code, stderr)
		}
		if _, err := os.Stat(rf.remoteWorktree(rec.Name)); !os.IsNotExist(err) {
			t.Fatalf("close after fetch left worktree: stat err=%v", err)
		}
		if files := rf.stateFiles(); len(files) != 0 {
			t.Fatalf("close after fetch kept records: %v", files)
		}
	})

	t.Run("keeps worktree after refused diverged fetch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		base := gitOutput(t, rf.workRepo, "rev-parse", "HEAD")
		localWorktree := filepath.Join(rf.home, "local_diverged")
		gitOutput(t, rf.workRepo, "worktree", "add", "-q", "-b", rec.Name, localWorktree, base)
		commitRemoteFile(t, localWorktree, "local.txt", "local work\n")
		gitOutput(t, rf.workRepo, "worktree", "remove", localWorktree)
		commitRemoteFile(t, rf.remoteWorktree(rec.Name), "remote.txt", "remote work\n")

		if _, _, code := rf.run("fetch", rec.Name); code == 0 {
			t.Fatalf("expected diverged fetch to fail")
		}
		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected close to refuse after refused fetch")
		}
		assertContains(t, stderr, "not in the local repo")
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("close kept record = false: %v", rf.stateFiles())
		}
		if _, err := os.Stat(rf.remoteWorktree(rec.Name)); err != nil {
			t.Fatalf("close removed worktree: %v", err)
		}
		if out, err := exec.Command("git", "-C", remoteRepoPath(rf), "rev-parse", "--verify", "refs/heads/"+rec.Name).CombinedOutput(); err != nil {
			t.Fatalf("close removed branch: %v\n%s", err, out)
		}
	})

	t.Run("refuses commits on detached worktree HEAD then keeps them", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		gitOutput(t, rec.CWD, "checkout", "-q", "--detach")
		tip := commitRemoteFile(t, rec.CWD, "detached.txt", "detached work\n")

		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected close to refuse detached HEAD commits")
		}
		assertContains(t, stderr, "HEAD")
		assertContains(t, stderr, tip)
		assertContains(t, stderr, "not in the local repo")
		assertContains(t, stderr, "subagent fetch "+rec.Name)
		assertContains(t, stderr, "then `subagent close "+rec.Name)
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("detached HEAD close dropped record: %v", rf.stateFiles())
		}
		if _, err := os.Stat(rec.CWD); err != nil {
			t.Fatalf("detached HEAD close removed worktree: %v", err)
		}
		if err := exec.Command("git", "-C", rf.workRepo, "cat-file", "-e", tip+"^{commit}").Run(); err == nil {
			t.Fatalf("refused close unexpectedly fetched %s", tip)
		}

		if _, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name); code != 0 {
			t.Fatalf("fetch detached HEAD exit = %d, stderr:\n%s", code, stderr)
		}
		if _, stderr, code := rf.run("close", rec.Name); code != 0 {
			t.Fatalf("close after fetch exit = %d, stderr:\n%s", code, stderr)
		}
		if files := rf.stateFiles(); len(files) != 0 {
			t.Fatalf("close after fetch kept records: %v", files)
		}
		if _, err := os.Stat(rec.CWD); !os.IsNotExist(err) {
			t.Fatalf("close after fetch left worktree: stat err=%v", err)
		}
	})

	t.Run("refuses branch moved between check and removal", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		sshPath := filepath.Join(rf.binDir, "ssh")
		orig, err := os.ReadFile(sshPath)
		if err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(rf.root, "branch-moved")
		hook := fmt.Sprintf("case \"$*\" in *'worktree remove'*) if [ ! -f %q ]; then touch %q; git -C %q -c user.email=a@b -c user.name=a commit -q --allow-empty -m moved; fi ;; esac\n",
			marker, marker, rec.CWD)
		writeExe(t, sshPath, "#!/bin/sh\n"+hook+strings.TrimPrefix(string(orig), "#!/bin/sh\n"))

		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected close to refuse moved branch")
		}
		assertContains(t, stderr, "could not remove remote worktree")
		assertContains(t, stderr, "kept record")
		assertContains(t, stderr, "run `subagent close "+rec.Name+"` again")
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("moved branch close dropped record: %v", rf.stateFiles())
		}
		if _, err := os.Stat(rec.CWD); err != nil {
			t.Fatalf("moved branch close removed worktree: %v", err)
		}
		if out, err := exec.Command("git", "-C", remoteRepoPath(rf), "rev-parse", "--verify", "refs/heads/"+rec.Name).CombinedOutput(); err != nil {
			t.Fatalf("moved branch close removed branch: %v\n%s", err, out)
		}
	})

	t.Run("refuses HEAD moved between check and removal", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		gitOutput(t, rec.CWD, "checkout", "-q", "--detach")
		tip := commitRemoteFile(t, rec.CWD, "detached.txt", "detached work\n")
		if _, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name); code != 0 {
			t.Fatalf("fetch exit = %d, stderr:\n%s", code, stderr)
		}
		sshPath := filepath.Join(rf.binDir, "ssh")
		orig, err := os.ReadFile(sshPath)
		if err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(rf.root, "head-moved")
		hook := fmt.Sprintf("case \"$*\" in *'worktree remove'*) if [ ! -f %q ]; then touch %q; git -C %q -c user.email=a@b -c user.name=a commit -q --allow-empty -m late; fi ;; esac\n",
			marker, marker, rec.CWD)
		writeExe(t, sshPath, "#!/bin/sh\n"+hook+strings.TrimPrefix(string(orig), "#!/bin/sh\n"))

		_, stderr, code := rf.run("close", rec.Name)
		if code != 1 {
			t.Fatalf("close with moved worktree HEAD exit = %d, want 1, stderr:\n%s", code, stderr)
		}
		if _, err := os.Stat(rec.CWD); err != nil {
			t.Fatalf("close with moved worktree HEAD removed worktree: %v", err)
		}
		late := gitOutput(t, rec.CWD, "rev-parse", "HEAD")
		if late == tip {
			t.Fatalf("worktree HEAD did not move from %s", tip)
		}
		assertContains(t, stderr, "could not remove remote worktree")
		assertContains(t, stderr, "HEAD moved from "+tip+" to "+late)
		assertContains(t, stderr, "kept record")
		assertContains(t, stderr, "run `subagent close "+rec.Name+"` again")
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("close with moved worktree HEAD dropped record: %v", rf.stateFiles())
		}
		if got := gitOutput(t, remoteRepoPath(rf), "rev-parse", "refs/heads/"+rec.Name); got == "" {
			t.Fatalf("close with moved worktree HEAD removed branch")
		}
	})

	t.Run("never deletes branch checked out in another remote worktree", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		tip := commitRemoteFile(t, rf.remoteWorktree(rec.Name), "remote.txt", "remote work\n")
		if _, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name); code != 0 {
			t.Fatalf("fetch exit = %d, stderr:\n%s", code, stderr)
		}
		gitOutput(t, rec.CWD, "checkout", "-q", "--detach")
		other := filepath.Join(rf.remoteHome, "other-worktree")
		gitOutput(t, remoteRepoPath(rf), "worktree", "add", "-q", other, rec.Name)

		_, stderr, code := rf.run("close", rec.Name)
		if code != 1 {
			t.Fatalf("close with branch checked out in another worktree exit = %d, want 1, stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "could not remove remote worktree")
		assertContains(t, stderr, "cannot delete branch")
		assertContains(t, stderr, "used by worktree")
		assertContains(t, stderr, "kept record")
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("close with other worktree dropped record: %v", rf.stateFiles())
		}
		if got := gitOutput(t, remoteRepoPath(rf), "rev-parse", "refs/heads/"+rec.Name); got != tip {
			t.Fatalf("remote branch tip = %s, want %s", got, tip)
		}
		if got := gitOutput(t, other, "rev-parse", "HEAD"); got != tip {
			t.Fatalf("other worktree HEAD = %s, want %s", got, tip)
		}
		if branch := gitOutput(t, other, "symbolic-ref", "--short", "HEAD"); branch != rec.Name {
			t.Fatalf("other worktree branch = %s, want %s", branch, rec.Name)
		}
	})

	t.Run("never deletes branch from a moved worktree", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		tip := commitRemoteFile(t, rf.remoteWorktree(rec.Name), "remote.txt", "remote work\n")
		if _, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name); code != 0 {
			t.Fatalf("fetch exit = %d, stderr:\n%s", code, stderr)
		}
		moved := filepath.Join(rf.remoteHome, "moved-worktree")
		gitOutput(t, remoteRepoPath(rf), "worktree", "move", rec.CWD, moved)

		_, stderr, code := rf.run("close", rec.Name)
		if code != 1 {
			t.Fatalf("close with moved worktree exit = %d, want 1, stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "could not delete remote branch "+rec.Name)
		assertContains(t, stderr, "cannot delete branch")
		assertContains(t, stderr, "used by worktree")
		assertContains(t, stderr, "branch left")
		assertContains(t, stderr, "kept record")
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("close with moved worktree dropped record: %v", rf.stateFiles())
		}
		if got := gitOutput(t, remoteRepoPath(rf), "rev-parse", "refs/heads/"+rec.Name); got != tip {
			t.Fatalf("remote branch tip = %s, want %s", got, tip)
		}
		if branch := gitOutput(t, moved, "symbolic-ref", "--short", "HEAD"); branch != rec.Name {
			t.Fatalf("moved worktree branch = %s, want %s", branch, rec.Name)
		}
	})

	t.Run("missing worktree keeps record when branch has unfetched commits", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		tip := commitRemoteFile(t, rec.CWD, "remote.txt", "remote work\n")
		if err := os.RemoveAll(rec.CWD); err != nil {
			t.Fatal(err)
		}

		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected close to refuse when missing worktree branch has unfetched commits")
		}
		assertContains(t, stderr, "commits not in the local repo")
		assertContains(t, stderr, tip)
		assertContains(t, stderr, "kept record")
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("missing worktree close dropped record: %v", rf.stateFiles())
		}

		if _, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name); code != 0 {
			t.Fatalf("fetch after missing worktree exit = %d, stderr:\n%s", code, stderr)
		}
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != tip {
			t.Fatalf("local branch tip = %s, want %s", got, tip)
		}
		if _, stderr, code := rf.run("close", rec.Name); code != 0 {
			t.Fatalf("close after fetching missing worktree exit = %d, stderr:\n%s", code, stderr)
		}
		if files := rf.stateFiles(); len(files) != 0 {
			t.Fatalf("close after fetching missing worktree kept records: %v", files)
		}
		if out, err := exec.Command("git", "-C", remoteRepoPath(rf), "rev-parse", "--verify", "refs/heads/"+rec.Name).CombinedOutput(); err == nil {
			t.Fatalf("close after fetching missing worktree left remote branch: %s", out)
		}
	})

	t.Run("missing worktree reports branch left when branch deletion fails", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		if err := os.RemoveAll(rec.CWD); err != nil {
			t.Fatal(err)
		}
		failSSHContaining(t, rf, "branch -D")

		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected branch deletion failure to fail close")
		}
		assertContains(t, stderr, "could not delete remote branch "+rec.Name)
		assertContains(t, stderr, "branch left")
		assertContains(t, stderr, "kept record")
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("branch deletion failure dropped record: %v", rf.stateFiles())
		}
		if out, err := exec.Command("git", "-C", remoteRepoPath(rf), "rev-parse", "--verify", "refs/heads/"+rec.Name).CombinedOutput(); err != nil {
			t.Fatalf("branch deletion failure removed branch: %v\n%s", err, out)
		}
	})

	t.Run("refuses detached HEAD commits when branch is gone", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		gitOutput(t, rec.CWD, "checkout", "-q", "--detach")
		gitOutput(t, remoteRepoPath(rf), "branch", "-D", rec.Name)
		tip := commitRemoteFile(t, rec.CWD, "detached.txt", "detached work\n")

		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected close to refuse detached HEAD without branch")
		}
		assertContains(t, stderr, "HEAD")
		assertContains(t, stderr, tip)
		assertContains(t, stderr, "not in the local repo")
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("branchless detached close dropped record: %v", rf.stateFiles())
		}
		if _, stderr, code := rf.runInDir(rf.workRepo, "", "fetch", rec.Name); code != 0 {
			t.Fatalf("fetch branchless detached HEAD exit = %d, stderr:\n%s", code, stderr)
		}
		if got := gitOutput(t, rf.workRepo, "rev-parse", "refs/heads/"+rec.Name); got != tip {
			t.Fatalf("local branch tip = %s, want %s", got, tip)
		}
		if _, stderr, code := rf.run("close", rec.Name); code != 0 {
			t.Fatalf("close after fetching branchless detached HEAD exit = %d, stderr:\n%s", code, stderr)
		}
	})

	t.Run("refuses untracked files hidden by status.showUntrackedFiles=no", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		gitOutput(t, remoteRepoPath(rf), "config", "status.showUntrackedFiles", "no")
		strayPath := filepath.Join(rec.CWD, "new_module.go")
		if err := os.WriteFile(strayPath, []byte("package x\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected close to refuse hidden untracked file")
		}
		assertContains(t, stderr, "uncommitted changes")
		assertContains(t, stderr, "?? new_module.go")
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("hidden untracked close dropped record: %v", rf.stateFiles())
		}
		if _, err := os.Stat(strayPath); err != nil {
			t.Fatalf("hidden untracked close removed file: %v", err)
		}
	})

	t.Run("discard command removes nested git repository", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		gitOutput(t, rec.CWD, "init", "-q", "nested")
		commitRemoteFile(t, filepath.Join(rec.CWD, "nested"), "n.txt", "n\n")

		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected close to refuse nested git repository")
		}
		assertContains(t, stderr, "uncommitted changes")
		assertContains(t, stderr, "?? nested/")
		assertContains(t, stderr, "clean -ffd")
		wantKeep := fmt.Sprintf("to keep them, commit them in worktree %s on %s, then run `subagent fetch %s`, then `subagent close %s`",
			rec.CWD, rec.Host, rec.Name, rec.Name)
		assertContains(t, stderr, wantKeep)
		assertContains(t, stderr, "to discard them and delete the uncommitted changes: ssh vieitesrpi ")
		if keepIdx, discardIdx := strings.Index(stderr, wantKeep), strings.Index(stderr, "to discard them and delete the uncommitted changes:"); keepIdx < 0 || discardIdx < 0 || keepIdx > discardIdx {
			t.Fatalf("expected keep instructions before discard command in stderr:\n%s", stderr)
		}
		var discardCmd string
		for _, line := range strings.Split(stderr, "\n") {
			if idx := strings.Index(line, "ssh vieitesrpi "); idx >= 0 {
				discardCmd = line[idx:]
				break
			}
		}
		if discardCmd == "" {
			t.Fatalf("no discard ssh command in stderr:\n%s", stderr)
		}
		cmd := exec.Command("/bin/sh", "-c", discardCmd)
		cmd.Env = rf.buildEnv()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("discard command %q failed: %v\n%s", discardCmd, err, out)
		}
		if _, stderr, code := rf.run("close", rec.Name); code != 0 {
			t.Fatalf("close after discarding nested repo exit = %d, stderr:\n%s", code, stderr)
		}
		if files := rf.stateFiles(); len(files) != 0 {
			t.Fatalf("close after discarding nested repo kept records: %v", files)
		}
	})

	t.Run("refuses uncommitted changes and prints discard ssh command", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		strayPath := filepath.Join(rf.remoteWorktree(rec.Name), "stray.txt")
		if err := os.WriteFile(strayPath, []byte("keep me?\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected close to refuse uncommitted remote changes")
		}
		assertContains(t, stderr, "uncommitted changes")
		assertContains(t, stderr, "?? stray.txt")
		assertContains(t, stderr, "ssh vieitesrpi")
		assertContains(t, stderr, "reset --hard")
		assertContains(t, stderr, "clean -ffd")
		wantKeep := fmt.Sprintf("to keep them, commit them in worktree %s on %s, then run `subagent fetch %s`, then `subagent close %s`",
			rec.CWD, rec.Host, rec.Name, rec.Name)
		assertContains(t, stderr, wantKeep)
		assertContains(t, stderr, "to discard them and delete the uncommitted changes: ssh vieitesrpi ")
		if keepIdx, discardIdx := strings.Index(stderr, wantKeep), strings.Index(stderr, "to discard them and delete the uncommitted changes:"); keepIdx < 0 || discardIdx < 0 || keepIdx > discardIdx {
			t.Fatalf("expected keep instructions before discard command in stderr:\n%s", stderr)
		}
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("dirty close dropped record: %v", rf.stateFiles())
		}
		if _, err := os.Stat(strayPath); err != nil {
			t.Fatalf("dirty close removed worktree: %v", err)
		}

		var discardCmd string
		for _, line := range strings.Split(stderr, "\n") {
			if idx := strings.Index(line, "ssh vieitesrpi "); idx >= 0 {
				discardCmd = line[idx:]
				break
			}
		}
		if discardCmd == "" {
			t.Fatalf("no discard ssh command in stderr:\n%s", stderr)
		}
		cmd := exec.Command("/bin/sh", "-c", discardCmd)
		cmd.Env = rf.buildEnv()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("discard command %q failed: %v\n%s", discardCmd, err, out)
		}

		if _, stderr, code := rf.run("close", rec.Name); code != 0 {
			t.Fatalf("close after discard exit = %d, stderr:\n%s", code, stderr)
		}
		if _, err := os.Stat(rf.remoteWorktree(rec.Name)); !os.IsNotExist(err) {
			t.Fatalf("close after discard left worktree: stat err=%v", err)
		}
		if files := rf.stateFiles(); len(files) != 0 {
			t.Fatalf("close after discard kept records: %v", files)
		}
	})

	t.Run("empty main checkout keeps everything", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		rec.Main = ""
		rf.seedRecord("", rec)

		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected close to refuse with empty recorded main")
		}
		assertContains(t, stderr, "no local main checkout recorded")
		assertContains(t, stderr, "kept remote worktree")
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("close with empty main dropped record: %v", rf.stateFiles())
		}
		if _, err := os.Stat(rf.remoteWorktree(rec.Name)); err != nil {
			t.Fatalf("close with empty main removed worktree: %v", err)
		}
		if out, err := exec.Command("git", "-C", remoteRepoPath(rf), "rev-parse", "--verify", "refs/heads/"+rec.Name).CombinedOutput(); err != nil {
			t.Fatalf("close with empty main removed branch: %v\n%s", err, out)
		}
	})

	t.Run("missing main checkout keeps everything", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		rec.Main = filepath.Join(rf.home, "missing-main")
		rf.seedRecord("", rec)

		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected close to refuse with missing recorded main")
		}
		assertContains(t, stderr, "local main checkout "+rec.Main+" is missing")
		assertContains(t, stderr, "kept remote worktree")
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("close with missing main dropped record: %v", rf.stateFiles())
		}
		if _, err := os.Stat(rf.remoteWorktree(rec.Name)); err != nil {
			t.Fatalf("close with missing main removed worktree: %v", err)
		}
		if out, err := exec.Command("git", "-C", remoteRepoPath(rf), "rev-parse", "--verify", "refs/heads/"+rec.Name).CombinedOutput(); err != nil {
			t.Fatalf("close with missing main removed branch: %v\n%s", err, out)
		}
	})

	t.Run("ssh failure checking worktree keeps record", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		rf.failSSHTarget("vieitesrpi")

		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected ssh failure to fail close")
		}
		assertContains(t, stderr, "ssh rpi failed while checking")
		assertContains(t, stderr, "kept record")
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("ssh failure dropped record: %v", rf.stateFiles())
		}
		if _, err := os.Stat(rf.remoteWorktree(rec.Name)); err != nil {
			t.Fatalf("ssh failure removed worktree: %v", err)
		}
		if out, err := exec.Command("git", "-C", remoteRepoPath(rf), "rev-parse", "--verify", "refs/heads/"+rec.Name).CombinedOutput(); err != nil {
			t.Fatalf("ssh failure removed branch: %v\n%s", err, out)
		}
	})

	t.Run("ssh failure reading uncommitted changes keeps record and worktree", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		failSSHContaining(t, rf, "status --porcelain")

		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected ssh failure on status to fail close")
		}
		assertContains(t, stderr, "failed while checking uncommitted changes")
		assertContains(t, stderr, "kept record")
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("ssh failure on status dropped record: %v", rf.stateFiles())
		}
		if _, err := os.Stat(rf.remoteWorktree(rec.Name)); err != nil {
			t.Fatalf("ssh failure on status removed worktree: %v", err)
		}
		if out, err := exec.Command("git", "-C", remoteRepoPath(rf), "rev-parse", "--verify", "refs/heads/"+rec.Name).CombinedOutput(); err != nil {
			t.Fatalf("ssh failure on status removed branch: %v\n%s", err, out)
		}
	})

	t.Run("failed worktree removal keeps record and worktree", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		failSSHContaining(t, rf, "worktree remove")

		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected removal failure to fail close")
		}
		assertContains(t, stderr, "could not remove remote worktree")
		assertContains(t, stderr, "kept record")
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("removal failure dropped record: %v", rf.stateFiles())
		}
		if _, err := os.Stat(rf.remoteWorktree(rec.Name)); err != nil {
			t.Fatalf("removal failure removed worktree: %v", err)
		}
		if out, err := exec.Command("git", "-C", remoteRepoPath(rf), "rev-parse", "--verify", "refs/heads/"+rec.Name).CombinedOutput(); err != nil {
			t.Fatalf("removal failure removed branch: %v\n%s", err, out)
		}
	})

	t.Run("branch already gone removes worktree and record", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		wt := rf.remoteWorktree(rec.Name)
		gitOutput(t, wt, "checkout", "--detach", "-q")
		gitOutput(t, remoteRepoPath(rf), "update-ref", "-d", "refs/heads/"+rec.Name)

		_, stderr, code := rf.run("close", rec.Name)
		if code != 0 {
			t.Fatalf("close with branch already gone exit=%d stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "branch "+rec.Name+" was already gone")
		if len(rf.stateFiles()) != 0 {
			t.Fatalf("close with branch already gone kept records: %v", rf.stateFiles())
		}
		if _, err := os.Stat(wt); !os.IsNotExist(err) {
			t.Fatalf("close with branch already gone left worktree: %v", err)
		}
	})

	t.Run("rex refusal keeps record and removes nothing", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		rf.setRexCloseMode("rpi", "refusal")

		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected rex refusal to fail close")
		}
		assertContains(t, stderr, "could not close window")
		assertContains(t, stderr, "kept record")
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("rex refusal dropped record: %v", rf.stateFiles())
		}
		if _, err := os.Stat(rf.remoteWorktree(rec.Name)); err != nil {
			t.Fatalf("rex refusal removed worktree: %v", err)
		}
		if out, err := exec.Command("git", "-C", remoteRepoPath(rf), "rev-parse", "--verify", "refs/heads/"+rec.Name).CombinedOutput(); err != nil {
			t.Fatalf("rex refusal removed branch: %v\n%s", err, out)
		}
		assertNotContains(t, rf.readLog("ssh.log"), "worktree remove")
		rf.setRexCloseMode("rpi", "")
	})

	t.Run("not-found rex error with exit 1 keeps record", func(t *testing.T) {
		rf := newRemoteFixture(t)
		launchRemoteForReturn(t, rf, "widget")
		rec := rf.onlyRecord()
		rf.setRexCloseMode("rpi", "notfound")

		_, stderr, code := rf.run("close", rec.Name)
		if code == 0 {
			t.Fatalf("expected exit-1 not-found refusal to fail close")
		}
		assertContains(t, stderr, "could not close window")
		assertContains(t, stderr, "kept record")
		if len(rf.stateFiles()) != 1 {
			t.Fatalf("exit-1 not-found refusal dropped record: %v", rf.stateFiles())
		}
		if _, err := os.Stat(rf.remoteWorktree(rec.Name)); err != nil {
			t.Fatalf("exit-1 not-found refusal removed worktree: %v", err)
		}
		if out, err := exec.Command("git", "-C", remoteRepoPath(rf), "rev-parse", "--verify", "refs/heads/"+rec.Name).CombinedOutput(); err != nil {
			t.Fatalf("exit-1 not-found refusal removed branch: %v\n%s", err, out)
		}
	})
}
