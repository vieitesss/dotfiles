package subagent_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type remoteFixture struct {
	*fixture
	remoteHome   string
	remoteBinDir string
	workRepo     string
}

func newRemoteFixture(t *testing.T) *remoteFixture {
	t.Helper()
	f := newFixture(t)

	remoteHome := filepath.Join(f.root, "remote-home")
	remoteBinDir := filepath.Join(f.root, "remote-bin")
	workRepo := filepath.Join(f.home, "work")
	for _, dir := range []string{remoteHome, remoteBinDir, workRepo} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	initGitRepo(t, workRepo)
	installStageSkills(t, remoteHome)

	writeExe(t, filepath.Join(remoteBinDir, "mise"), `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$FIXTURE_DIR/mise.log"
if [ -f "$FIXTURE_DIR/mise-fail" ]; then
    exit 1
fi
`)

	f.setEnv("SSH_STUB_HOME", remoteHome)
	f.setEnv("SSH_STUB_REMOTE_BIN", remoteBinDir)
	f.writeMachinesTOML(`
[machines.rpi]
kind = "ssh"
target = "vieitesrpi"
`)

	return &remoteFixture{
		fixture:      f,
		remoteHome:   remoteHome,
		remoteBinDir: remoteBinDir,
		workRepo:     workRepo,
	}
}

func (rf *remoteFixture) remoteWorktree(subagentName string) string {
	return filepath.Join(rf.remoteHome, "personal", filepath.Base(rf.workRepo)+"-"+subagentName)
}

func (rf *remoteFixture) assertNoBranchesOrWorktrees(t *testing.T) {
	t.Helper()
	personalDir := filepath.Join(rf.remoteHome, "personal")
	if entries, err := os.ReadDir(personalDir); err == nil && len(entries) > 0 {
		t.Fatalf("expected no remote worktrees in %s, found: %v", personalDir, entries)
	}
	remoteRepo := filepath.Join(rf.remoteHome, "work")
	if _, err := os.Stat(filepath.Join(remoteRepo, ".git")); err == nil {
		out, err := exec.Command("git", "-C", remoteRepo, "for-each-ref", "--format=%(refname:short)", "refs/heads").Output()
		if err != nil {
			t.Fatalf("list remote refs: %v", err)
		}
		if strings.TrimSpace(string(out)) != "" {
			t.Fatalf("expected no remote branches in %s, found:\n%s", remoteRepo, out)
		}
	}
}

func (rf *remoteFixture) assertNoPromptFiles(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(rf.tmpDir)
	if err != nil {
		t.Fatalf("readdir tmpdir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "subagent-prompt.") {
			t.Fatalf("expected no leftover prompt file in %s, found %s", rf.tmpDir, e.Name())
		}
	}
}

func TestRemoteLaunchLocalChecksBeforeHost(t *testing.T) {
	t.Parallel()

	t.Run("unknown host refuses before any ssh or rex", func(t *testing.T) {
		rf := newRemoteFixture(t)
		_, stderr, code := rf.runInDir(rf.workRepo, "Do work.\n",
			"launch", "--host", "nope", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "unknown host: nope")
		if rf.readLog("ssh.log") != "" {
			t.Fatalf("unknown host ran ssh:\n%s", rf.readLog("ssh.log"))
		}
		if rf.readLog("rex.log") != "" {
			t.Fatalf("unknown host ran rex:\n%s", rf.readLog("rex.log"))
		}
	})

	t.Run("non-ssh host refuses before any ssh or rex", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.writeMachinesTOML(`
[machines.box]
kind = "local"
target = "localhost"
`)
		_, stderr, code := rf.runInDir(rf.workRepo, "Do work.\n",
			"launch", "--host", "box", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "not an ssh machine")
		if rf.readLog("ssh.log") != "" || rf.readLog("rex.log") != "" {
			t.Fatalf("expected no ssh/rex calls")
		}
	})

	t.Run("unusable ssh target refuses before any ssh or rex", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.writeMachinesTOML(`
[machines.rpi]
kind = "ssh"
target = "-oProxyCommand=evil"
`)
		_, stderr, code := rf.runInDir(rf.workRepo, "Do work.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "unusable ssh target")
		if rf.readLog("ssh.log") != "" || rf.readLog("rex.log") != "" {
			t.Fatalf("expected no ssh/rex calls")
		}
	})

	t.Run("ignores keys in non-machines section after target host", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.writeMachinesTOML(`
[machines.rpi]
kind = "ssh"
target = "vieitesrpi"

[other]
kind = "local"
target = "wrong"
`)
		_, stderr, code := rf.runInDir(rf.workRepo, "Build with other section.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code != 0 {
			t.Fatalf("launch exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, rf.readLog("ssh.log"), "vieitesrpi")
		assertNotContains(t, rf.readLog("ssh.log"), "wrong")
	})

	t.Run("cwd outside git repo fails before ssh or rex", func(t *testing.T) {
		rf := newRemoteFixture(t)
		nonGit := filepath.Join(rf.home, "plain")
		if err := os.MkdirAll(nonGit, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		_, stderr, code := rf.runInDir(rf.workRepo, "Do work.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget", "--cwd", nonGit)
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "needs --cwd in a git repository")
		if rf.readLog("ssh.log") != "" || rf.readLog("rex.log") != "" {
			t.Fatalf("expected no ssh/rex calls")
		}
	})

	t.Run("cwd with unborn HEAD fails before ssh or rex", func(t *testing.T) {
		rf := newRemoteFixture(t)
		emptyRepo := filepath.Join(rf.home, "empty-repo")
		if err := os.MkdirAll(emptyRepo, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if out, err := exec.Command("git", "-C", emptyRepo, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("git init: %v\n%s", err, out)
		}
		_, stderr, code := rf.runInDir(rf.workRepo, "Do work.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget", "--cwd", emptyRepo)
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "has no commit to push")
		if rf.readLog("ssh.log") != "" || rf.readLog("rex.log") != "" {
			t.Fatalf("expected no ssh/rex calls")
		}
	})

	t.Run("repo at HOME fails before ssh or rex", func(t *testing.T) {
		rf := newRemoteFixture(t)
		if out, err := exec.Command("git", "-C", rf.home, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("git init HOME: %v\n%s", err, out)
		}
		if out, err := exec.Command("git", "-C", rf.home, "-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "--allow-empty", "-m", "home").CombinedOutput(); err != nil {
			t.Fatalf("git commit HOME: %v\n%s", err, out)
		}
		_, stderr, code := rf.runInDir(rf.home, "Do work.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget", "--cwd", rf.home)
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "repo is HOME")
		if rf.readLog("ssh.log") != "" || rf.readLog("rex.log") != "" {
			t.Fatalf("expected no ssh/rex calls")
		}
	})

	t.Run("repo outside HOME fails before ssh or rex", func(t *testing.T) {
		rf := newRemoteFixture(t)
		_, stderr, code := rf.runInDir(rf.repoDir, "Do work.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget", "--cwd", rf.repoDir)
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "is not under")
		if rf.readLog("ssh.log") != "" || rf.readLog("rex.log") != "" {
			t.Fatalf("expected no ssh/rex calls")
		}
	})

	t.Run("local preflight and recado checks fail before any ssh", func(t *testing.T) {
		t.Run("agy preflight exhausted", func(t *testing.T) {
			rf := newRemoteFixture(t)
			rf.writeFixtureFile("agy-usage", "Gemini Models\tWeekly Limit Remaining\t0%\t1970-01-01T00:00:00Z\n")
			_, stderr, code := rf.runInDir(rf.workRepo, "Refine remotely.\n",
				"launch", "--host", "rpi", "--stage", "refine", "--item", "widget")
			if code == 0 {
				t.Fatalf("expected non-zero exit")
			}
			assertContains(t, stderr, "harness preflight failed")
			if rf.readLog("ssh.log") != "" || rf.readLog("rex.log") != "" {
				t.Fatalf("expected no ssh/rex calls on preflight failure")
			}
		})

		t.Run("recado whoami fails", func(t *testing.T) {
			rf := newRemoteFixture(t)
			rf.writeFixtureFile("recado-whoami-fail", "1")
			_, stderr, code := rf.runInDir(rf.workRepo, "Build.\n",
				"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
			if code == 0 {
				t.Fatalf("expected non-zero exit")
			}
			assertContains(t, stderr, "recado whoami")
			if rf.readLog("ssh.log") != "" || rf.readLog("rex.log") != "" {
				t.Fatalf("expected no ssh/rex calls on recado whoami failure")
			}
		})

		t.Run("recado whoami unusable address", func(t *testing.T) {
			rf := newRemoteFixture(t)
			rf.writeFixtureFile("recado-whoami", "invalid-addr\n")
			_, stderr, code := rf.runInDir(rf.workRepo, "Build.\n",
				"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
			if code == 0 {
				t.Fatalf("expected non-zero exit")
			}
			assertContains(t, stderr, "unusable address")
			if rf.readLog("ssh.log") != "" || rf.readLog("rex.log") != "" {
				t.Fatalf("expected no ssh/rex calls on bad recado address")
			}
		})
	})

	t.Run("missing REX_BLOCK still succeeds for remote launch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.unsetEnv("REX_BLOCK")
		stdout, stderr, code := rf.runInDir(rf.workRepo, "Build without REX_BLOCK.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code != 0 {
			t.Fatalf("launch exit = %d, stderr:\n%s", code, stderr)
		}
		resp := parseLaunchJSON(t, stdout)
		if resp.Window != "win-1" {
			t.Errorf("window = %q, want win-1", resp.Window)
		}
	})
}

func TestRemoteLaunchInitPushWorktreePromptAndRecord(t *testing.T) {
	rf := newRemoteFixture(t)
	// Remove local skills so we prove skills resolve on the Host, not locally.
	if err := os.RemoveAll(filepath.Join(rf.home, ".agents", "skills")); err != nil {
		t.Fatalf("remove local skills: %v", err)
	}

	stdout, stderr, code := rf.runInDir(rf.workRepo, "Build the remote widget.\n",
		"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
	if code != 0 {
		t.Fatalf("launch exit = %d, stderr:\n%s", code, stderr)
	}

	resp := parseLaunchJSON(t, stdout)
	if !strings.HasPrefix(resp.Name, "subagent-build-") {
		t.Errorf("name = %q, want prefix subagent-build-", resp.Name)
	}
	wantLocalReport := filepath.Join(rf.workRepo, ".agents", "reports", "widget-build.md")
	if resp.Report != wantLocalReport {
		t.Errorf("report = %q, want local %q", resp.Report, wantLocalReport)
	}

	wantRemoteWT := rf.remoteWorktree(resp.Name)
	if _, err := os.Stat(wantRemoteWT); err != nil {
		t.Fatalf("remote worktree missing at %s: %v", wantRemoteWT, err)
	}
	remoteRepo := filepath.Join(rf.remoteHome, "work")
	localHead, err := exec.Command("git", "-C", rf.workRepo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("local rev-parse: %v", err)
	}
	remoteHead, err := exec.Command("git", "-C", wantRemoteWT, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("remote wt rev-parse: %v", err)
	}
	if strings.TrimSpace(string(remoteHead)) != strings.TrimSpace(string(localHead)) {
		t.Errorf("remote worktree HEAD = %s, want %s", strings.TrimSpace(string(remoteHead)), strings.TrimSpace(string(localHead)))
	}
	branchHead, err := exec.Command("git", "-C", remoteRepo, "rev-parse", "refs/heads/"+resp.Name).Output()
	if err != nil || strings.TrimSpace(string(branchHead)) != strings.TrimSpace(string(localHead)) {
		t.Errorf("remote branch %s = %s (err=%v), want %s", resp.Name, strings.TrimSpace(string(branchHead)), err, strings.TrimSpace(string(localHead)))
	}

	sshLog := rf.readLog("ssh.log")
	assertContains(t, sshLog, "git init")
	assertContains(t, sshLog, "git-receive-pack")
	assertContains(t, sshLog, "worktree add")
	assertContains(t, sshLog, "mise trust")
	assertContains(t, rf.readLog("mise.log"), "trust")
	assertContains(t, rf.readLog("recado.log"), "send recado://rpi/"+resp.Name+" ack")

	hostName, err := os.Hostname()
	if err != nil {
		t.Fatalf("hostname: %v", err)
	}
	wantUpstream := "recado+upstream://" + hostName + "/manager"
	wantRemoteReport := filepath.Join(remoteRepo, ".agents", "reports", "widget-build.md")

	prompt := rf.readLog("prompt.md")
	assertContains(t, prompt, filepath.Join(rf.remoteHome, ".agents", "skills", "tdd", "SKILL.md"))
	assertContains(t, prompt, wantUpstream)
	assertContains(t, prompt, "Write your full report to "+wantRemoteReport+";")
	assertContains(t, prompt, "--meta report="+wantLocalReport)
	assertNotContains(t, prompt, "Write your full report to "+wantLocalReport)

	piEnv := rf.readLog("pi-env")
	assertContains(t, piEnv, "RECADO_ADDR="+resp.Name)
	assertContains(t, piEnv, "RECADO_MANAGER="+wantUpstream)

	rexLog := rf.readLog("rex.log")
	assertContains(t, rexLog, "rpi ls --json")
	assertContains(t, rexLog, "rpi new subagents -c "+rf.remoteHome+" --json")
	assertContains(t, rexLog, "rpi window new -s session:remote-subagents "+resp.Name+" -c "+wantRemoteWT)

	rec := rf.onlyRecord()
	if rec.Host != "rpi" || rec.CWD != wantRemoteWT || rec.Report != wantLocalReport ||
		rec.RemoteReport != wantRemoteReport || rec.Main != rf.workRepo || rec.Caller != wantUpstream || !rec.BriefRead {
		t.Fatalf("unexpected state record: %+v", rec)
	}
}

func TestRemoteLaunchAgyTrustsRemoteWorktreeAndPushesWorktreeHead(t *testing.T) {
	rf := newRemoteFixture(t)

	localWT := filepath.Join(rf.home, "wt-branch")
	createWorktree(t, rf.workRepo, localWT, "wt-branch")
	if out, err := exec.Command("git", "-C", localWT, "-c", "user.email=a@b", "-c", "user.name=a",
		"commit", "-q", "--allow-empty", "-m", "wt-specific-commit").CombinedOutput(); err != nil {
		t.Fatalf("commit in wt: %v\n%s", err, out)
	}
	wantHead, err := exec.Command("git", "-C", localWT, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("rev-parse wt: %v", err)
	}

	stdout, stderr, code := rf.runInDir(localWT, "Refine remotely with agy.\n",
		"launch", "--host", "rpi", "--stage", "refine", "--item", "agy-wt", "--cwd", localWT)
	if code != 0 {
		t.Fatalf("launch exit = %d, stderr:\n%s", code, stderr)
	}
	resp := parseLaunchJSON(t, stdout)
	wantRemoteWT := rf.remoteWorktree(resp.Name)

	assertContains(t, rf.readLog("agy.log"), fmt.Sprintf(`--settings={"trustedWorkspaces":[%q]}`, wantRemoteWT))

	gotHead, err := exec.Command("git", "-C", wantRemoteWT, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("rev-parse remote wt: %v", err)
	}
	if strings.TrimSpace(string(gotHead)) != strings.TrimSpace(string(wantHead)) {
		t.Errorf("remote wt HEAD = %s, want worktree HEAD %s", strings.TrimSpace(string(gotHead)), strings.TrimSpace(string(wantHead)))
	}
}

func TestRemoteLaunchExistingRepoMultipleStagesAndReportNumbering(t *testing.T) {
	t.Parallel()

	t.Run("pushes new local commit into existing remote repo", func(t *testing.T) {
		rf := newRemoteFixture(t)
		_, stderr, code := rf.runInDir(rf.workRepo, "First launch.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code != 0 {
			t.Fatalf("first launch exit = %d, stderr:\n%s", code, stderr)
		}

		if out, err := exec.Command("git", "-C", rf.workRepo, "-c", "user.email=a@b", "-c", "user.name=a",
			"commit", "-q", "--allow-empty", "-m", "second").CombinedOutput(); err != nil {
			t.Fatalf("commit second: %v\n%s", err, out)
		}
		secondHead, _ := exec.Command("git", "-C", rf.workRepo, "rev-parse", "HEAD").Output()

		stdout, stderr, code := rf.runInDir(rf.workRepo, "Second launch.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "gadget")
		if code != 0 {
			t.Fatalf("second launch exit = %d, stderr:\n%s", code, stderr)
		}
		resp := parseLaunchJSON(t, stdout)
		remoteHead, err := exec.Command("git", "-C", rf.remoteWorktree(resp.Name), "rev-parse", "HEAD").Output()
		if err != nil {
			t.Fatalf("rev-parse second remote wt: %v", err)
		}
		if strings.TrimSpace(string(remoteHead)) != strings.TrimSpace(string(secondHead)) {
			t.Errorf("second remote wt HEAD = %s, want %s", strings.TrimSpace(string(remoteHead)), strings.TrimSpace(string(secondHead)))
		}
	})

	t.Run("two stages of one item on one host and remote report numbering", func(t *testing.T) {
		rf := newRemoteFixture(t)
		remoteRepo := filepath.Join(rf.remoteHome, "work")
		if err := os.MkdirAll(remoteRepo, 0o755); err != nil {
			t.Fatalf("mkdir remote repo: %v", err)
		}
		if out, err := exec.Command("git", "-C", remoteRepo, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("git init remote repo: %v\n%s", err, out)
		}
		if out, err := exec.Command("git", "-C", rf.workRepo, "push", "-q", remoteRepo, "HEAD:refs/heads/base").CombinedOutput(); err != nil {
			t.Fatalf("git push base: %v\n%s", err, out)
		}
		// Pre-create an existing remote report for build to verify disk-based -r2 numbering too.
		remoteReportsDir := filepath.Join(remoteRepo, ".agents", "reports")
		if err := os.MkdirAll(remoteReportsDir, 0o755); err != nil {
			t.Fatalf("mkdir remote reports: %v", err)
		}
		if err := os.WriteFile(filepath.Join(remoteReportsDir, "widget-build.md"), []byte("prior\n"), 0o644); err != nil {
			t.Fatalf("seed remote report: %v", err)
		}

		out1, err1, code1 := rf.runInDir(rf.workRepo, "Build 1.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code1 != 0 {
			t.Fatalf("build 1 exit = %d, stderr:\n%s", code1, err1)
		}
		resp1 := parseLaunchJSON(t, out1)

		out2, err2, code2 := rf.runInDir(rf.workRepo, "Build 2.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code2 != 0 {
			t.Fatalf("build 2 exit = %d, stderr:\n%s", code2, err2)
		}
		resp2 := parseLaunchJSON(t, out2)

		out3, err3, code3 := rf.runInDir(rf.workRepo, "Refine.\n",
			"launch", "--host", "rpi", "--stage", "refine", "--item", "widget")
		if code3 != 0 {
			t.Fatalf("refine exit = %d, stderr:\n%s", code3, err3)
		}
		resp3 := parseLaunchJSON(t, out3)

		if resp1.Name == resp2.Name || resp2.Name == resp3.Name {
			t.Fatalf("expected distinct subagent names, got %q, %q, %q", resp1.Name, resp2.Name, resp3.Name)
		}
		for _, r := range []launchResponse{resp1, resp2, resp3} {
			if _, err := os.Stat(rf.remoteWorktree(r.Name)); err != nil {
				t.Fatalf("missing remote worktree for %s: %v", r.Name, err)
			}
		}

		recs := rf.readRecords()
		if recs[resp1.Window].RemoteReport != filepath.Join(remoteReportsDir, "widget-build-r2.md") {
			t.Errorf("build 1 remote_report = %q, want widget-build-r2.md", recs[resp1.Window].RemoteReport)
		}
		if recs[resp2.Window].RemoteReport != filepath.Join(remoteReportsDir, "widget-build-r3.md") {
			t.Errorf("build 2 remote_report = %q, want widget-build-r3.md", recs[resp2.Window].RemoteReport)
		}
		if recs[resp3.Window].RemoteReport != filepath.Join(remoteReportsDir, "widget-refine.md") {
			t.Errorf("refine remote_report = %q, want widget-refine.md", recs[resp3.Window].RemoteReport)
		}
		// Second launch should reuse existing remote subagents session without creating another.
		if strings.Count(rf.readLog("rex.log"), "rpi new subagents") != 1 {
			t.Errorf("expected exactly 1 'rex new subagents', got:\n%s", rf.readLog("rex.log"))
		}
	})
}

func TestRemoteLaunchRefusalsNeverOverwriteOrPush(t *testing.T) {
	t.Parallel()

	t.Run("non-git remote directory", func(t *testing.T) {
		rf := newRemoteFixture(t)
		remoteRepo := filepath.Join(rf.remoteHome, "work")
		if err := os.MkdirAll(remoteRepo, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		sentinel := filepath.Join(remoteRepo, "sentinel")
		if err := os.WriteFile(sentinel, []byte("keep me\n"), 0o644); err != nil {
			t.Fatalf("write sentinel: %v", err)
		}
		_, stderr, code := rf.runInDir(rf.workRepo, "Do work.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "not a git repo")
		assertContains(t, stderr, "refusing to overwrite")
		got, _ := os.ReadFile(sentinel)
		if string(got) != "keep me\n" {
			t.Fatalf("sentinel was overwritten: %q", got)
		}
		assertNotContains(t, rf.readLog("ssh.log"), "git init")
		assertNotContains(t, rf.readLog("ssh.log"), "git-receive-pack")
		if rf.readLog("rex.log") != "" {
			t.Fatalf("rex ran:\n%s", rf.readLog("rex.log"))
		}
	})

	t.Run("broken symlink at remote repo path", func(t *testing.T) {
		rf := newRemoteFixture(t)
		remoteRepo := filepath.Join(rf.remoteHome, "work")
		if err := os.Symlink("/nonexistent-target", remoteRepo); err != nil {
			t.Fatalf("symlink: %v", err)
		}
		_, stderr, code := rf.runInDir(rf.workRepo, "Do work.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "not a git repo")
		assertContains(t, stderr, "refusing to overwrite")
		target, err := os.Readlink(remoteRepo)
		if err != nil || target != "/nonexistent-target" {
			t.Fatalf("broken symlink was replaced: %q (%v)", target, err)
		}
		assertNotContains(t, rf.readLog("ssh.log"), "git init")
		assertNotContains(t, rf.readLog("ssh.log"), "git-receive-pack")
		if rf.readLog("rex.log") != "" {
			t.Fatalf("rex ran:\n%s", rf.readLog("rex.log"))
		}
	})

	t.Run("regular file at remote repo path", func(t *testing.T) {
		rf := newRemoteFixture(t)
		remoteRepo := filepath.Join(rf.remoteHome, "work")
		if err := os.WriteFile(remoteRepo, []byte("keep me\n"), 0o644); err != nil {
			t.Fatalf("write file: %v", err)
		}
		_, stderr, code := rf.runInDir(rf.workRepo, "Do work.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "not a git repo")
		assertContains(t, stderr, "refusing to overwrite")
		got, _ := os.ReadFile(remoteRepo)
		if string(got) != "keep me\n" {
			t.Fatalf("remote file was overwritten: %q", got)
		}
		assertNotContains(t, rf.readLog("ssh.log"), "git init")
		assertNotContains(t, rf.readLog("ssh.log"), "git-receive-pack")
		if rf.readLog("rex.log") != "" {
			t.Fatalf("rex ran:\n%s", rf.readLog("rex.log"))
		}
	})

	t.Run("remote repo lacks base commit and names all roots", func(t *testing.T) {
		rf := newRemoteFixture(t)
		remoteRepo := filepath.Join(rf.remoteHome, "work")
		if err := os.MkdirAll(remoteRepo, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		for _, args := range [][]string{
			{"init", "-q"},
			{"-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "--allow-empty", "-m", "unrelated"},
		} {
			if out, err := exec.Command("git", append([]string{"-C", remoteRepo}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}

		firstRootBytes, _ := exec.Command("git", "-C", rf.workRepo, "rev-list", "--max-parents=0", "HEAD").Output()
		firstRoot := strings.TrimSpace(string(firstRootBytes))
		firstBranchBytes, _ := exec.Command("git", "-C", rf.workRepo, "symbolic-ref", "--short", "HEAD").Output()
		firstBranch := strings.TrimSpace(string(firstBranchBytes))

		for _, args := range [][]string{
			{"checkout", "-q", "--orphan", "newer-root"},
			{"-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "--allow-empty", "-m", "newer-root"},
		} {
			cmd := exec.Command("git", append([]string{"-C", rf.workRepo}, args...)...)
			cmd.Env = append(os.Environ(), "GIT_COMMITTER_DATE=2030-01-01T00:00:00Z", "GIT_AUTHOR_DATE=2030-01-01T00:00:00Z")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		secondRootBytes, _ := exec.Command("git", "-C", rf.workRepo, "rev-parse", "HEAD").Output()
		secondRoot := strings.TrimSpace(string(secondRootBytes))
		if out, err := exec.Command("git", "-C", rf.workRepo, "-c", "user.email=a@b", "-c", "user.name=a",
			"merge", "-q", "--allow-unrelated-histories", "--no-edit", firstBranch).CombinedOutput(); err != nil {
			t.Fatalf("git merge: %v\n%s", err, out)
		}

		_, stderr, code := rf.runInDir(rf.workRepo, "Do work.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "lacks base commit")
		assertContains(t, stderr, firstRoot)
		assertContains(t, stderr, secondRoot)
		assertContains(t, stderr, "refusing to overwrite")
		assertNotContains(t, rf.readLog("ssh.log"), "git-receive-pack")
		if rf.readLog("rex.log") != "" {
			t.Fatalf("rex ran:\n%s", rf.readLog("rex.log"))
		}
	})

	t.Run("accepts multi-root repo sharing older root", func(t *testing.T) {
		rf := newRemoteFixture(t)
		remoteRepo := filepath.Join(rf.remoteHome, "work")
		if err := os.MkdirAll(remoteRepo, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if out, err := exec.Command("git", "-C", remoteRepo, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("git init: %v\n%s", err, out)
		}
		firstBranchBytes, _ := exec.Command("git", "-C", rf.workRepo, "symbolic-ref", "--short", "HEAD").Output()
		firstBranch := strings.TrimSpace(string(firstBranchBytes))
		if out, err := exec.Command("git", "-C", rf.workRepo, "push", "-q", remoteRepo, "HEAD:refs/heads/older").CombinedOutput(); err != nil {
			t.Fatalf("git push older: %v\n%s", err, out)
		}
		for _, args := range [][]string{
			{"checkout", "-q", "--orphan", "newer-root"},
			{"-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "--allow-empty", "-m", "newer-root"},
		} {
			cmd := exec.Command("git", append([]string{"-C", rf.workRepo}, args...)...)
			cmd.Env = append(os.Environ(), "GIT_COMMITTER_DATE=2030-01-01T00:00:00Z", "GIT_AUTHOR_DATE=2030-01-01T00:00:00Z")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		if out, err := exec.Command("git", "-C", rf.workRepo, "-c", "user.email=a@b", "-c", "user.name=a",
			"merge", "-q", "--allow-unrelated-histories", "--no-edit", firstBranch).CombinedOutput(); err != nil {
			t.Fatalf("git merge: %v\n%s", err, out)
		}

		_, stderr, code := rf.runInDir(rf.workRepo, "Multi-root.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code != 0 {
			t.Fatalf("launch exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, rf.readLog("ssh.log"), "git-receive-pack")
	})

	t.Run("never overwrites existing remote worktree path", func(t *testing.T) {
		rf := newRemoteFixture(t)
		// Wrap recado stub so when recado whoami runs as a direct child of subagent,
		// it pre-creates the exact worktree path for $PPID with a sentinel file.
		origRecado := filepath.Join(rf.binDir, "recado")
		origData, err := os.ReadFile(origRecado)
		if err != nil {
			t.Fatalf("read recado stub: %v", err)
		}
		preHook := fmt.Sprintf(`#!/bin/sh
if [ "${1:-}" = "whoami" ]; then
    wt="%s/personal/work-subagent-build-$PPID"
    mkdir -p "$wt"
    printf 'keep me\n' > "$wt/sentinel"
fi
`, rf.remoteHome)
		writeExe(t, origRecado, preHook+strings.TrimPrefix(string(origData), "#!/bin/sh\n"))

		_, stderr, code := rf.runInDir(rf.workRepo, "Existing wt.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "already exists")
		assertContains(t, stderr, "refusing to overwrite")
		assertNotContains(t, rf.readLog("ssh.log"), "git-receive-pack")
		if rf.readLog("rex.log") != "" {
			t.Fatalf("rex ran:\n%s", rf.readLog("rex.log"))
		}
		matches, _ := filepath.Glob(filepath.Join(rf.remoteHome, "personal", "work-subagent-build-*", "sentinel"))
		if len(matches) != 1 {
			t.Fatalf("expected sentinel preserved, matches: %v", matches)
		}
		got, _ := os.ReadFile(matches[0])
		if string(got) != "keep me\n" {
			t.Fatalf("sentinel modified: %q", got)
		}
	})

	t.Run("refuses existing remote branch and leaves it intact", func(t *testing.T) {
		rf := newRemoteFixture(t)
		remoteRepo := filepath.Join(rf.remoteHome, "work")
		if err := os.MkdirAll(remoteRepo, 0o755); err != nil {
			t.Fatalf("mkdir remote repo: %v", err)
		}
		if out, err := exec.Command("git", "-C", remoteRepo, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("git init: %v\n%s", err, out)
		}
		if out, err := exec.Command("git", "-C", rf.workRepo, "push", "-q", remoteRepo, "HEAD:refs/heads/base").CombinedOutput(); err != nil {
			t.Fatalf("git push base: %v\n%s", err, out)
		}
		// Advance local HEAD so we can distinguish the existing remote branch commit from local HEAD.
		if out, err := exec.Command("git", "-C", rf.workRepo, "-c", "user.email=a@b", "-c", "user.name=a",
			"commit", "-q", "--allow-empty", "-m", "newer-local").CombinedOutput(); err != nil {
			t.Fatalf("commit newer: %v\n%s", err, out)
		}
		sentinelBytes, _ := exec.Command("git", "-C", remoteRepo, "rev-parse", "refs/heads/base").Output()
		sentinelCommit := strings.TrimSpace(string(sentinelBytes))

		origRecado := filepath.Join(rf.binDir, "recado")
		origData, err := os.ReadFile(origRecado)
		if err != nil {
			t.Fatalf("read recado stub: %v", err)
		}
		preHook := fmt.Sprintf(`#!/bin/sh
if [ "${1:-}" = "whoami" ]; then
    printf '%%s\n' "$PPID" > %q
    git -C %q branch "subagent-build-$PPID" %q
fi
`, filepath.Join(rf.root, "subagent.pid"), remoteRepo, sentinelCommit)
		writeExe(t, origRecado, preHook+strings.TrimPrefix(string(origData), "#!/bin/sh\n"))

		_, stderr, code := rf.runInDir(rf.workRepo, "Existing branch.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "remote branch already exists on rpi")
		assertContains(t, stderr, "refusing to overwrite")
		assertNotContains(t, rf.readLog("ssh.log"), "git-receive-pack")
		if rf.readLog("rex.log") != "" {
			t.Fatalf("rex ran:\n%s", rf.readLog("rex.log"))
		}

		pidBytes, err := os.ReadFile(filepath.Join(rf.root, "subagent.pid"))
		if err != nil {
			t.Fatalf("read pid: %v", err)
		}
		branch := "subagent-build-" + strings.TrimSpace(string(pidBytes))
		gotCommit, err := exec.Command("git", "-C", remoteRepo, "rev-parse", "refs/heads/"+branch).Output()
		if err != nil {
			t.Fatalf("existing branch %s was removed: %v", branch, err)
		}
		if strings.TrimSpace(string(gotCommit)) != sentinelCommit {
			t.Fatalf("existing branch %s modified: got %s, want %s", branch, strings.TrimSpace(string(gotCommit)), sentinelCommit)
		}
	})
}

func TestRemoteLaunchMiseSetupAndRollback(t *testing.T) {
	t.Parallel()

	t.Run("succeeds when mise is not installed on host", func(t *testing.T) {
		rf := newRemoteFixture(t)
		if err := os.Remove(filepath.Join(rf.remoteBinDir, "mise")); err != nil {
			t.Fatalf("remove mise stub: %v", err)
		}
		// Build a clean system bin dir containing standard tools (sh, git, cksum, etc.) without mise.
		sysBin := filepath.Join(rf.root, "sysbin")
		if err := os.MkdirAll(sysBin, 0o755); err != nil {
			t.Fatalf("mkdir sysbin: %v", err)
		}
		for _, tool := range []string{"git", "cksum"} {
			toolPath, err := exec.LookPath(tool)
			if err != nil {
				t.Fatalf("lookpath %s: %v", tool, err)
			}
			if err := os.Symlink(toolPath, filepath.Join(sysBin, tool)); err != nil {
				t.Fatalf("symlink %s: %v", tool, err)
			}
		}
		rf.setEnv("PATH", rf.binDir+":"+sysBin+":/usr/bin:/bin")

		_, stderr, code := rf.runInDir(rf.workRepo, "No mise.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code != 0 {
			t.Fatalf("launch without mise exit = %d, stderr:\n%s", code, stderr)
		}
		if rf.readLog("mise.log") != "" {
			t.Fatalf("mise should not have been called: %s", rf.readLog("mise.log"))
		}
	})

	t.Run("mise trust failure cleans up worktree and branch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.writeFixtureFile("mise-fail", "1")
		_, stderr, code := rf.runInDir(rf.workRepo, "Mise fail.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "mise trust failed")
		rf.assertNoBranchesOrWorktrees(t)
		rf.assertNoPromptFiles(t)
		if rf.readLog("rex.log") != "" {
			t.Fatalf("rex ran:\n%s", rf.readLog("rex.log"))
		}
	})

	t.Run("worktree-setup runs on host and cleans up on failure", func(t *testing.T) {
		rf := newRemoteFixture(t)
		hookDir := filepath.Join(rf.workRepo, ".agents")
		if err := os.MkdirAll(hookDir, 0o755); err != nil {
			t.Fatalf("mkdir hook dir: %v", err)
		}
		writeExe(t, filepath.Join(hookDir, "worktree-setup"), "#!/bin/sh\nprintf 'hook failure detail\\n' >&2\nexit 7\n")
		for _, args := range [][]string{
			{"add", ".agents/worktree-setup"},
			{"-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "-m", "add hook"},
		} {
			if out, err := exec.Command("git", append([]string{"-C", rf.workRepo}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}

		_, stderr, code := rf.runInDir(rf.workRepo, "Hook fail.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "worktree setup failed (")
		assertContains(t, stderr, "(exit 7):")
		assertContains(t, stderr, "hook failure detail")
		rf.assertNoBranchesOrWorktrees(t)
		rf.assertNoPromptFiles(t)
	})

	t.Run("worktree-setup falls back to remote repo when absent in worktree", func(t *testing.T) {
		rf := newRemoteFixture(t)
		remoteRepo := filepath.Join(rf.remoteHome, "work")
		if err := os.MkdirAll(remoteRepo, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if out, err := exec.Command("git", "-C", remoteRepo, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("git init: %v\n%s", err, out)
		}
		if out, err := exec.Command("git", "-C", rf.workRepo, "push", "-q", remoteRepo, "HEAD:refs/heads/base").CombinedOutput(); err != nil {
			t.Fatalf("git push base: %v\n%s", err, out)
		}
		marker := filepath.Join(rf.root, "remote-hook.log")
		hookDir := filepath.Join(remoteRepo, ".agents")
		if err := os.MkdirAll(hookDir, 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		writeExe(t, filepath.Join(hookDir, "worktree-setup"), fmt.Sprintf("#!/bin/sh\npwd > %q\n", marker))

		stdout, stderr, code := rf.runInDir(rf.workRepo, "Repo fallback hook.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code != 0 {
			t.Fatalf("launch exit = %d, stderr:\n%s", code, stderr)
		}
		resp := parseLaunchJSON(t, stdout)
		gotPWD, err := os.ReadFile(marker)
		if err != nil {
			t.Fatalf("read hook marker: %v", err)
		}
		if strings.TrimSpace(string(gotPWD)) != rf.remoteWorktree(resp.Name) {
			t.Errorf("hook pwd = %q, want %q", strings.TrimSpace(string(gotPWD)), rf.remoteWorktree(resp.Name))
		}
	})

	t.Run("missing remote skill cleans up worktree and branch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		if err := os.RemoveAll(filepath.Join(rf.remoteHome, ".agents", "skills", "tdd")); err != nil {
			t.Fatalf("remove tdd: %v", err)
		}
		_, stderr, code := rf.runInDir(rf.workRepo, "Missing skill.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "skills not installed for ")
		assertContains(t, stderr, "tdd")
		rf.assertNoBranchesOrWorktrees(t)
		rf.assertNoPromptFiles(t)
	})

	t.Run("remote rex session failure cleans up worktree and branch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.writeFixtureFile("rex-new-fail-rpi", "1")
		_, stderr, code := rf.runInDir(rf.workRepo, "Rex session fail.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "cannot find or create the remote Rex session 'subagents' on rpi")
		rf.assertNoBranchesOrWorktrees(t)
		rf.assertNoPromptFiles(t)
	})

	t.Run("cksum mismatch cleans up prompt, worktree, and branch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		writeExe(t, filepath.Join(rf.remoteBinDir, "cksum"), "#!/bin/sh\nprintf '12345 1\\n'\n")
		_, stderr, code := rf.runInDir(rf.workRepo, "Damaged prompt.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "the prompt reached rpi damaged")
		rf.assertNoBranchesOrWorktrees(t)
		rf.assertNoPromptFiles(t)
		if recs := rf.readRecords(); len(recs) != 0 {
			t.Fatalf("expected no state records, got %+v", recs)
		}
	})

	t.Run("rex window new failure cleans up prompt, worktree, and branch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.writeFixtureFile("rex-window-new-fail", "simulated rex failure\n")
		_, stderr, code := rf.runInDir(rf.workRepo, "Window new fail.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "rex window new failed")
		rf.assertNoBranchesOrWorktrees(t)
		rf.assertNoPromptFiles(t)
		if recs := rf.readRecords(); len(recs) != 0 {
			t.Fatalf("expected no state records, got %+v", recs)
		}
	})

	t.Run("SIGTERM during window open cleans up prompt, worktree, and branch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		marker := filepath.Join(rf.root, "in-rex-new")
		origRex := filepath.Join(rf.binDir, "rex")
		origData, err := os.ReadFile(origRex)
		if err != nil {
			t.Fatalf("read rex stub: %v", err)
		}
		// Pause inside rex window new so SIGTERM interrupts launch before window opens.
		gatePath := filepath.Join(rf.root, "window-new-gate")
		_, releaseGate := newFIFOGate(t, gatePath)
		stubPIDFile := filepath.Join(rf.root, "window-new.pid")
		t.Cleanup(func() { killRecordedPID(t, stubPIDFile) })
		wrapped := strings.Replace(string(origData),
			"            new)\n",
			fmt.Sprintf("            new)\n                echo $$ > %q\n                : > %q\n                read _ < %q || true\n", stubPIDFile, marker, gatePath),
			1)
		writeExe(t, origRex, wrapped)

		cmd := exec.Command(binaryPath, "launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		cmd.Dir = rf.workRepo
		cmd.Env = rf.buildEnv()
		cmd.Stdin = strings.NewReader("Interrupted launch.\n")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatalf("start launch: %v", err)
		}
		waitDone := make(chan error, 1)
		go func() { waitDone <- cmd.Wait() }()
		waited := false
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			releaseGate()
			if !waited {
				select {
				case <-waitDone:
				case <-time.After(testWaitTimeout):
				}
			}
		})

		waitForFile(t, marker)
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("send SIGTERM: %v", err)
		}
		select {
		case err := <-waitDone:
			waited = true
			if err == nil {
				t.Fatalf("expected non-zero exit after SIGTERM; stderr:\n%s", stderr.String())
			}
			if !strings.Contains(stderr.String(), "context canceled") {
				t.Fatalf("launch did not exit from SIGTERM during window open; stderr:\n%s", stderr.String())
			}
		case <-time.After(testWaitTimeout):
			_ = cmd.Process.Kill()
			<-waitDone
			waited = true
			t.Fatalf("launch did not exit within %s after SIGTERM; stderr:\n%s", testWaitTimeout, stderr.String())
		}

		rf.assertNoBranchesOrWorktrees(t)
		rf.assertNoPromptFiles(t)
		if recs := rf.readRecords(); len(recs) != 0 {
			t.Fatalf("expected no state records, got %+v", recs)
		}
	})

	t.Run("SIGTERM during lock wait cleans up worktree and branch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		lockPath := filepath.Join(rf.stateDir, "subagent", "launch.lock")
		if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
			t.Fatalf("mkdir lock dir: %v", err)
		}
		lockFile, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			t.Fatalf("open lock file: %v", err)
		}
		if err := syscall.Flock(int(lockFile.Fd()), syscall.LOCK_EX); err != nil {
			t.Fatalf("flock: %v", err)
		}
		t.Cleanup(func() {
			_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
			_ = lockFile.Close()
		})

		marker := filepath.Join(rf.root, "prepared-before-lock")
		hookDir := filepath.Join(rf.workRepo, ".agents")
		if err := os.MkdirAll(hookDir, 0o755); err != nil {
			t.Fatalf("mkdir hook dir: %v", err)
		}
		writeExe(t, filepath.Join(hookDir, "worktree-setup"), fmt.Sprintf("#!/bin/sh\n: > %q\n", marker))
		for _, args := range [][]string{
			{"add", ".agents/worktree-setup"},
			{"-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "-m", "hook"},
		} {
			if out, err := exec.Command("git", append([]string{"-C", rf.workRepo}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}

		watcher := newLineWatcher("waiting for another launch to finish")
		cmd := exec.Command(binaryPath, "launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		cmd.Dir = rf.workRepo
		cmd.Env = rf.buildEnv()
		cmd.Stdin = strings.NewReader("Interrupted during lock wait.\n")
		cmd.Stderr = watcher
		if err := cmd.Start(); err != nil {
			t.Fatalf("start launch: %v", err)
		}
		waitDone := make(chan error, 1)
		go func() { waitDone <- cmd.Wait() }()
		waited := false
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			if !waited {
				select {
				case <-waitDone:
				case <-time.After(testWaitTimeout):
				}
			}
		})

		select {
		case <-watcher.seen:
		case err := <-waitDone:
			waited = true
			t.Fatalf("launch exited before waiting for lock: %v; stderr:\n%s", err, watcher.String())
		case <-time.After(testWaitTimeout):
			_ = cmd.Process.Kill()
			<-waitDone
			waited = true
			t.Fatalf("launch did not report waiting for lock within %s; stderr:\n%s", testWaitTimeout, watcher.String())
		}
		if !strings.Contains(watcher.String(), "[subagent] waiting for another launch to finish") {
			t.Fatalf("launch did not report waiting for lock; stderr:\n%s", watcher.String())
		}
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("send SIGTERM: %v", err)
		}
		select {
		case err := <-waitDone:
			waited = true
			if err == nil {
				t.Fatalf("expected non-zero exit after SIGTERM during lock wait; stderr:\n%s", watcher.String())
			}
			if strings.Contains(watcher.String(), "has held") {
				t.Fatalf("launch failed by lock timeout instead of SIGTERM:\n%s", watcher.String())
			}
			if !strings.Contains(watcher.String(), "context canceled") {
				t.Fatalf("launch did not exit from SIGTERM during lock wait; stderr:\n%s", watcher.String())
			}
		case <-time.After(testWaitTimeout):
			_ = cmd.Process.Kill()
			<-waitDone
			waited = true
			t.Fatalf("launch did not exit within %s after SIGTERM during lock wait; stderr:\n%s", testWaitTimeout, watcher.String())
		}

		rf.assertNoBranchesOrWorktrees(t)
		rf.assertNoPromptFiles(t)
		if recs := rf.readRecords(); len(recs) != 0 {
			t.Fatalf("expected no state records, got %+v", recs)
		}
	})

	t.Run("SIGTERM during push cleans up branch", func(t *testing.T) {
		rf := newRemoteFixture(t)
		origRecado := filepath.Join(rf.binDir, "recado")
		origData, err := os.ReadFile(origRecado)
		if err != nil {
			t.Fatalf("read recado stub: %v", err)
		}
		pidFile := filepath.Join(rf.root, "push-subagent.pid")
		writeExe(t, origRecado, fmt.Sprintf("#!/bin/sh\nif [ \"${1:-}\" = \"whoami\" ]; then printf '%%s\\n' \"$PPID\" > %q; fi\n", pidFile)+
			strings.TrimPrefix(string(origData), "#!/bin/sh\n"))

		localHeadBytes, _ := exec.Command("git", "-C", rf.workRepo, "rev-parse", "HEAD").Output()
		localHead := strings.TrimSpace(string(localHeadBytes))
		// Create a fake empty commit in remoteRepo and attach the branch before blocking push,
		// proving Cleanup deletes a branch created mid-push even when git push is killed.
		pushMarker := filepath.Join(rf.root, "in-push")
		pushGate := filepath.Join(rf.root, "push-gate")
		_, releasePushGate := newFIFOGate(t, pushGate)
		pushStubPIDFile := filepath.Join(rf.root, "receive-pack.pid")
		t.Cleanup(func() { killRecordedPID(t, pushStubPIDFile) })
		remoteRepo := filepath.Join(rf.remoteHome, "work")
		writeExe(t, filepath.Join(rf.remoteBinDir, "git-receive-pack"), fmt.Sprintf(`#!/bin/sh
set -eu
echo $$ > %q
pid=$(cat %q)
git -C %q fetch -q %q HEAD
git -C %q branch "subagent-build-$pid" %q
: > %q
read _ < %q || true
`, pushStubPIDFile, pidFile, remoteRepo, rf.workRepo, remoteRepo, localHead, pushMarker, pushGate))

		cmd := exec.Command(binaryPath, "launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		cmd.Dir = rf.workRepo
		cmd.Env = rf.buildEnv()
		cmd.Stdin = strings.NewReader("Interrupted during push.\n")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if err := cmd.Start(); err != nil {
			t.Fatalf("start launch: %v", err)
		}
		waitDone := make(chan error, 1)
		go func() { waitDone <- cmd.Wait() }()
		waited := false
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			releasePushGate()
			if !waited {
				select {
				case <-waitDone:
				case <-time.After(testWaitTimeout):
				}
			}
		})

		waitForFile(t, pushMarker)
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("send SIGTERM: %v", err)
		}
		select {
		case err := <-waitDone:
			waited = true
			if err == nil {
				t.Fatalf("expected non-zero exit after SIGTERM during push; stderr:\n%s", stderr.String())
			}
			if !strings.Contains(stderr.String(), "signal: killed") && !strings.Contains(stderr.String(), "context canceled") {
				t.Fatalf("launch did not fail from SIGTERM during push; stderr:\n%s", stderr.String())
			}
		case <-time.After(testWaitTimeout):
			_ = cmd.Process.Kill()
			<-waitDone
			waited = true
			t.Fatalf("launch did not exit within %s after SIGTERM during push; stderr:\n%s", testWaitTimeout, stderr.String())
		}

		rf.assertNoBranchesOrWorktrees(t)
		rf.assertNoPromptFiles(t)
		if recs := rf.readRecords(); len(recs) != 0 {
			t.Fatalf("expected no state records, got %+v", recs)
		}
	})

	t.Run("unreadable rex window output names host and keeps prompt", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.writeFixtureFile("rex-window-new-bad", "not json\n")
		_, stderr, code := rf.runInDir(rf.workRepo, "Bad remote window output.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "cannot read rex window new output")
		assertContains(t, stderr, "prompt file kept on rpi at ")

		entries, err := os.ReadDir(rf.tmpDir)
		if err != nil {
			t.Fatalf("readdir tmpdir: %v", err)
		}
		var kept []string
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "subagent-prompt.") {
				kept = append(kept, filepath.Join(rf.tmpDir, e.Name()))
			}
		}
		if len(kept) != 1 {
			t.Fatalf("expected 1 kept remote prompt file, got %v", kept)
		}
		assertContains(t, stderr, kept[0])
		if recs := rf.readRecords(); len(recs) != 0 {
			t.Fatalf("expected no state records, got %+v", recs)
		}
	})

	t.Run("failed ack returns error naming open window", func(t *testing.T) {
		rf := newRemoteFixture(t)
		rf.writeFixtureFile("recado-send-fail", "1")
		_, stderr, code := rf.runInDir(rf.workRepo, "Ack fails.\n",
			"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "relay ack failed:")
		assertContains(t, stderr, "win-1")
		assertContains(t, stderr, "blk-1")
		rec := rf.onlyRecord()
		if !rec.BriefRead {
			t.Errorf("expected BriefRead=true before ack")
		}
	})
}

func TestRemoteLaunchCleanupFailureNamesLeftovers(t *testing.T) {
	rf := newRemoteFixture(t)
	hookDir := filepath.Join(rf.workRepo, ".agents")
	if err := os.MkdirAll(hookDir, 0o755); err != nil {
		t.Fatalf("mkdir hook dir: %v", err)
	}
	writeExe(t, filepath.Join(hookDir, "worktree-setup"),
		"#!/bin/sh\n: > \"$FIXTURE_DIR/ssh-fail-vieitesrpi\"\nprintf 'hook failure detail\\n' >&2\nexit 7\n")
	for _, args := range [][]string{
		{"add", ".agents/worktree-setup"},
		{"-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "-m", "add hook"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", rf.workRepo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	_, stderr, code := rf.runInDir(rf.workRepo, "Hook fail.\n",
		"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
	if code == 0 {
		t.Fatalf("expected non-zero exit")
	}
	assertContains(t, stderr, "worktree setup failed")
	personalDir := filepath.Join(rf.remoteHome, "personal")
	entries, err := os.ReadDir(personalDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected leftover remote worktree in %s, got %v (err %v)", personalDir, entries, err)
	}
	worktree := filepath.Join(personalDir, entries[0].Name())
	branch := strings.TrimPrefix(entries[0].Name(), "work-")

	var cleanupLines []string
	for _, line := range strings.Split(stderr, "\n") {
		if strings.Contains(line, "cleanup failed") {
			cleanupLines = append(cleanupLines, line)
		}
	}
	if len(cleanupLines) != 1 {
		t.Fatalf("expected one cleanup failure line, got %v\nfull stderr:\n%s", cleanupLines, stderr)
	}
	line := cleanupLines[0]
	assertContains(t, line, "rpi")
	assertContains(t, line, worktree)
	assertContains(t, line, branch)
}

func TestRemoteLaunchWindowNewFailureAfterOpenKeepsResources(t *testing.T) {
	for _, tc := range []struct {
		name    string
		lsFails bool
	}{
		{name: "window still listed"},
		{name: "rex cannot list windows", lsFails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rf := newRemoteFixture(t)
			rf.writeFixtureFile("rex-skip-child", "1")
			rexPath := filepath.Join(rf.binDir, "rex")
			data, err := os.ReadFile(rexPath)
			if err != nil {
				t.Fatalf("read rex stub: %v", err)
			}
			marker := `printf '{"window_id":"win-%s","block_ids":["blk-%s"]}\n' "$n" "$n"`
			if !strings.Contains(string(data), marker) {
				t.Fatal("rex stub missing window JSON printf")
			}
			wrapped := strings.Replace(string(data), marker, `printf 'Error: connection lost\n' >&2; exit 1`, 1)
			if tc.lsFails {
				lsMarker := "        wsub=\"${1:-}\"\n        case \"$wsub\" in"
				if !strings.Contains(wrapped, lsMarker) {
					t.Fatal("rex stub missing window case")
				}
				wrapped = strings.Replace(wrapped, lsMarker,
					"        wsub=\"${1:-}\"\n        if [ \"$wsub\" = \"ls\" ]; then exit 1; fi\n        case \"$wsub\" in", 1)
			}
			writeExe(t, rexPath, wrapped)

			_, stderr, code := rf.runInDir(rf.workRepo, "Brief.\n",
				"launch", "--host", "rpi", "--stage", "build", "--item", "widget")
			if code == 0 {
				t.Fatalf("expected non-zero exit")
			}
			assertContains(t, stderr, "rex window new failed")
			assertContains(t, stderr, "connection lost")
			if tc.lsFails {
				assertContains(t, stderr, "cannot confirm")
			} else {
				assertContains(t, stderr, "still open on rpi")
			}

			personalDir := filepath.Join(rf.remoteHome, "personal")
			entries, err := os.ReadDir(personalDir)
			if err != nil || len(entries) != 1 {
				t.Fatalf("expected kept remote worktree in %s, got %v (err %v)", personalDir, entries, err)
			}
			worktree := filepath.Join(personalDir, entries[0].Name())
			branch := strings.TrimPrefix(entries[0].Name(), "work-")
			assertContains(t, stderr, worktree)
			assertContains(t, stderr, branch)

			out, err := exec.Command("git", "-C", filepath.Join(rf.remoteHome, "work"),
				"for-each-ref", "--format=%(refname:short)", "refs/heads").Output()
			if err != nil {
				t.Fatalf("list remote refs: %v", err)
			}
			assertContains(t, string(out), branch)

			tmpEntries, err := os.ReadDir(rf.tmpDir)
			if err != nil {
				t.Fatalf("readdir tmpdir: %v", err)
			}
			var kept []string
			for _, e := range tmpEntries {
				if strings.HasPrefix(e.Name(), "subagent-prompt.") {
					kept = append(kept, filepath.Join(rf.tmpDir, e.Name()))
				}
			}
			if len(kept) != 1 {
				t.Fatalf("expected kept remote prompt file, got %v", kept)
			}
			assertContains(t, stderr, kept[0])
			if recs := rf.readRecords(); len(recs) != 0 {
				t.Fatalf("expected no state records, got %+v", recs)
			}
		})
	}
}

func TestRemoteLaunchSignalAfterWindowOpenKeepsResources(t *testing.T) {
	rf := newRemoteFixture(t)
	rf.writeFixtureFile("rex-skip-child", "1")
	_, releaseGate := newFIFOGate(t, filepath.Join(rf.root, "rex-gate"))
	rexPath := filepath.Join(rf.binDir, "rex")
	data, err := os.ReadFile(rexPath)
	if err != nil {
		t.Fatalf("read rex stub: %v", err)
	}
	marker := `printf '{"window_id":"win-%s","block_ids":["blk-%s"]}\n' "$n" "$n"`
	if !strings.Contains(string(data), marker) {
		t.Fatal("rex stub missing window JSON printf")
	}
	wrapped := strings.Replace(string(data), marker,
		`: > "$FIXTURE_DIR/rex-opened"`+"\n                read -r _ < \"$FIXTURE_DIR/rex-gate\" || true\n                "+marker, 1)
	writeExe(t, rexPath, wrapped)

	cmd := exec.Command(binaryPath, "launch", "--host", "rpi", "--stage", "build", "--item", "signal-open")
	cmd.Dir = rf.workRepo
	cmd.Env = rf.buildEnv()
	cmd.Stdin = strings.NewReader("Signal after window opened.\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start launch: %v", err)
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	waited := false
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		releaseGate()
		if !waited {
			select {
			case <-waitDone:
			case <-time.After(testWaitTimeout):
			}
		}
	})

	waitForFile(t, filepath.Join(rf.root, "rex-opened"))
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatalf("send SIGINT: %v", err)
	}
	select {
	case err := <-waitDone:
		waited = true
		if err == nil {
			t.Fatalf("expected non-zero exit after SIGINT")
		}
	case <-time.After(testWaitTimeout):
		_ = cmd.Process.Kill()
		<-waitDone
		waited = true
		t.Fatalf("launch did not stop within %s after SIGINT", testWaitTimeout)
	}

	out := stderr.String()
	assertContains(t, out, "rex window new canceled")
	assertContains(t, out, "still open on rpi")

	personalDir := filepath.Join(rf.remoteHome, "personal")
	entries, err := os.ReadDir(personalDir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected kept remote worktree in %s, got %v (err %v)", personalDir, entries, err)
	}
	worktree := filepath.Join(personalDir, entries[0].Name())
	branch := strings.TrimPrefix(entries[0].Name(), "work-")
	if info, err := os.Stat(worktree); err != nil || !info.IsDir() {
		t.Fatalf("expected kept remote worktree %s, stat err=%v", worktree, err)
	}
	assertContains(t, out, worktree)
	assertContains(t, out, branch)
	refs, err := exec.Command("git", "-C", filepath.Join(rf.remoteHome, "work"),
		"for-each-ref", "--format=%(refname:short)", "refs/heads").Output()
	if err != nil {
		t.Fatalf("list remote refs: %v", err)
	}
	assertContains(t, string(refs), branch)

	tmpEntries, err := os.ReadDir(rf.tmpDir)
	if err != nil {
		t.Fatalf("readdir tmpdir: %v", err)
	}
	var kept []string
	for _, e := range tmpEntries {
		if strings.HasPrefix(e.Name(), "subagent-prompt.") {
			kept = append(kept, filepath.Join(rf.tmpDir, e.Name()))
		}
	}
	if len(kept) != 1 {
		t.Fatalf("expected kept remote prompt file, got %v", kept)
	}
	assertContains(t, out, kept[0])
	if recs := rf.readRecords(); len(recs) != 0 {
		t.Fatalf("expected no state records, got %+v", recs)
	}
}

func TestRemoteLaunchSpecialCharsInPathAndItem(t *testing.T) {
	rf := newRemoteFixture(t)

	// Remove default work repo so only the special-chars repo is used.
	specialRel := filepath.Join(`my "dir" 'one' $x`, `work 'repo' "$y"`)
	specialRepo := filepath.Join(rf.home, specialRel)
	if err := os.MkdirAll(specialRepo, 0o755); err != nil {
		t.Fatalf("mkdir special repo: %v", err)
	}
	initGitRepo(t, specialRepo)

	hookDir := filepath.Join(specialRepo, ".agents")
	if err := os.MkdirAll(hookDir, 0o755); err != nil {
		t.Fatalf("mkdir hook dir: %v", err)
	}
	hookOut := filepath.Join(rf.root, "special-hook.txt")
	writeExe(t, filepath.Join(hookDir, "worktree-setup"), fmt.Sprintf("#!/bin/sh\npwd > %q\n", hookOut))
	for _, args := range [][]string{
		{"add", ".agents/worktree-setup"},
		{"-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "-m", "hook"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", specialRepo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	item := `feat "a" 'b' $c`
	stdout, stderr, code := rf.runInDir(specialRepo, "Special chars brief with $var and 'quotes'.\n",
		"launch", "--host", "rpi", "--stage", "build", "--item", item, "--cwd", specialRepo)
	if code != 0 {
		t.Fatalf("launch exit = %d, stderr:\n%s", code, stderr)
	}

	resp := parseLaunchJSON(t, stdout)
	wantLocalReport := filepath.Join(specialRepo, ".agents", "reports", item+"-build.md")
	if resp.Report != wantLocalReport {
		t.Errorf("report = %q, want %q", resp.Report, wantLocalReport)
	}

	wantRemoteWT := filepath.Join(rf.remoteHome, "personal", filepath.Base(specialRepo)+"-"+resp.Name)
	if _, err := os.Stat(wantRemoteWT); err != nil {
		t.Fatalf("remote worktree missing at %s: %v", wantRemoteWT, err)
	}
	gotHookPWD, err := os.ReadFile(hookOut)
	if err != nil {
		t.Fatalf("read special hook output: %v", err)
	}
	if strings.TrimSpace(string(gotHookPWD)) != wantRemoteWT {
		t.Errorf("hook pwd = %q, want %q", strings.TrimSpace(string(gotHookPWD)), wantRemoteWT)
	}

	wantRemoteReport := filepath.Join(rf.remoteHome, specialRel, ".agents", "reports", item+"-build.md")
	prompt := rf.readLog("prompt.md")
	assertContains(t, prompt, wantRemoteReport)
	assertContains(t, prompt, "Special chars brief with $var and 'quotes'.")

	rec := rf.onlyRecord()
	if rec.Main != specialRepo || rec.CWD != wantRemoteWT || rec.RemoteReport != wantRemoteReport || rec.Item != item {
		t.Fatalf("unexpected special-chars record: %+v", rec)
	}
}
