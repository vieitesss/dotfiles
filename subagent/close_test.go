package subagent_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func (f *fixture) setRexCloseMode(server, mode string) {
	f.t.Helper()
	for _, m := range []string{"fail", "refusal", "notfound", "error"} {
		_ = os.Remove(filepath.Join(f.root, "rex-close-"+m+"-"+server))
	}
	if mode == "" {
		return
	}
	f.writeFixtureFile("rex-close-"+mode+"-"+server, "1")
}

func (f *fixture) stateFiles() []string {
	f.t.Helper()
	entries, err := os.ReadDir(f.windowsDir())
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		f.t.Fatalf("readdir windowsDir: %v", err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestCloseTargetResolutionAndRefusals(t *testing.T) {
	f := newCloseNoGitFixture(t)

	t.Run("refuses invalid and unknown targets while keeping every record", func(t *testing.T) {
		f.seedRecord("window_1.json", stateRecord{Window: "window:1", Block: "b1", Name: "subagent-build-1234", Host: "local"})
		f.seedRecord("win-2.json", stateRecord{Window: "win-2", Block: "b2", Name: "subagent-other-5678", Host: "local"})

		for _, args := range [][]string{{"close"}, {"close", "a", "b"}} {
			_, stderr, code := f.run(args...)
			if code == 0 {
				t.Fatalf("expected non-zero exit for %v", args)
			}
			assertContains(t, stderr, "close needs exactly one WINDOW")
		}

		badTargets := []struct {
			target string
			want   string
		}{
			{"subagent-nonexistent", "no Subagent or window named subagent-nonexistent"},
			{"recado://other-machine/subagent-build-1234", "no Subagent or window named recado://other-machine/subagent-build-1234"},
			{"", "no Subagent or window named"},
			{"recado://local/subagent-build-1234/", "no Subagent or window named recado://local/subagent-build-1234/"},
			{"recado://local/", "no Subagent or window named recado://local/"},
			{"recado://local", "no Subagent or window named recado://local"},
			{"window_1", "no Subagent or window named window_1"},
			{"window_1.json", "no Subagent or window named window_1.json"},
			{"window/1", "no Subagent or window named window/1"},
		}
		for _, tc := range badTargets {
			_, stderr, code := f.run("close", tc.target)
			if code == 0 {
				t.Fatalf("expected non-zero exit for %q", tc.target)
			}
			assertContains(t, stderr, tc.want)
			if len(f.stateFiles()) != 2 {
				t.Fatalf("expected both records kept for %q, got %v", tc.target, f.stateFiles())
			}
		}
		assertNotContains(t, f.readLog("rex.log"), "window close")
	})

	t.Run("remote record without worktree keeps record and reports missing", func(t *testing.T) {
		f.writeMachinesTOML("[machines.rpi]\nkind = \"ssh\"\ntarget = \"vieitesrpi\"\n")
		before := len(f.stateFiles())
		f.seedRecord("win-rpi.json", stateRecord{Window: "win-rpi", Block: "b-rpi", Name: "subagent-build-remote", Host: "rpi"})

		_, stderr, code := f.run("close", "recado://rpi/subagent-build-remote")
		if code == 0 {
			t.Fatalf("expected non-zero exit for remote host without worktree state")
		}
		assertContains(t, stderr, "remote worktree or branch missing from rpi")
		assertContains(t, f.readLog("rex.log"), "rpi window close win-rpi")
		if len(f.stateFiles()) != before+1 {
			t.Fatalf("expected all records kept, got %v", f.stateFiles())
		}
	})

	t.Run("resolves recado://local/name and subagent name", func(t *testing.T) {
		f.seedRecord("win-10.json", stateRecord{Window: "win-10", Block: "b10", Name: "subagent-build-widget", Host: "local"})

		stdout, stderr, code := f.run("close", "recado://local/subagent-build-widget")
		if code != 0 {
			t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
		}
		if stdout != "" {
			t.Fatalf("expected empty stdout, got %q", stdout)
		}
		assertContains(t, stderr, "closed window win-10")
		assertContains(t, f.readLog("rex.log"), "local window close win-10")

		f.seedRecord("win-11.json", stateRecord{Window: "win-11", Block: "b11", Name: "subagent-build-second", Host: "local"})
		_, stderr, code = f.run("close", "subagent-build-second")
		if code != 0 {
			t.Fatalf("close by name exit=%d stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "closed window win-11")
		assertContains(t, f.readLog("rex.log"), "local window close win-11")
	})

	t.Run("already gone window succeeds and drops record", func(t *testing.T) {
		f.seedRecord("", stateRecord{Window: "win-12", Block: "b12", Name: "subagent-build-gone", Host: "local"})
		f.setRexCloseMode("local", "fail")

		_, stderr, code := f.run("close", "win-12")
		if code != 0 {
			t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "already gone")
		f.setRexCloseMode("local", "")
	})

	t.Run("missing rex and REX_BIN_DIR fallback", func(t *testing.T) {
		f.setEnv("PATH", f.binDir)
		f.unsetEnv("REX_BIN_DIR")
		f.seedRecord("", stateRecord{Window: "win-13", Block: "b13", Name: "subagent-build-missingrex", Host: "local"})

		altDir := filepath.Join(f.root, "alt-rex")
		if err := os.MkdirAll(altDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(f.binDir, "rex"), filepath.Join(altDir, "rex")); err != nil {
			t.Fatal(err)
		}

		_, stderr, code := f.run("close", "win-13")
		if code != 1 {
			t.Fatalf("missing rex exit=%d, want 1; stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "[subagent] rex not found on PATH or in REX_BIN_DIR")

		f.setEnv("REX_BIN_DIR", altDir)
		_, stderr, code = f.run("close", "win-13")
		if code != 0 {
			t.Fatalf("close with REX_BIN_DIR exit=%d stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "closed window win-13")
	})
}

type startedProc struct {
	pid  int
	done chan struct{}
}

func newCloseNoGitFixture(t *testing.T) *fixture {
	t.Helper()
	t.Parallel()

	root := t.TempDir()
	home := filepath.Join(root, "home")
	stateDir := filepath.Join(root, "state")
	tmpDir := filepath.Join(root, "tmp")
	binDir := filepath.Join(root, "bin")
	repoDir := filepath.Join(root, "repo")
	for _, dir := range []string{home, stateDir, tmpDir, binDir, repoDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	installStubs(t, binDir)
	return &fixture{
		t:        t,
		root:     root,
		home:     home,
		stateDir: stateDir,
		tmpDir:   tmpDir,
		binDir:   binDir,
		repoDir:  repoDir,
		env: map[string]string{
			"HOME":                   home,
			"XDG_STATE_HOME":         stateDir,
			"TMPDIR":                 tmpDir,
			"FIXTURE_DIR":            root,
			"PATH":                   binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
			"SUBAGENT_REAP_GRACE_MS": "50",
			"SUBAGENT_REAP_POLL_MS":  "20",
		},
	}
}

func newCloseFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t)
	f.setEnv("SUBAGENT_REAP_GRACE_MS", "50")
	f.setEnv("SUBAGENT_REAP_POLL_MS", "20")
	return f
}

func createWorktree(t *testing.T, repoDir, worktreeDir, branch string) {
	t.Helper()
	cmd := exec.Command("git", "-C", repoDir, "worktree", "add", "-q", worktreeDir, "-b", branch)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git worktree add %s: %v\n%s", worktreeDir, err, out)
	}
}

func startProcInDir(t *testing.T, dir string, argv ...string) *startedProc {
	t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Fatalf("start %v in %s: %v", argv, dir, err)
	}
	sp := &startedProc{
		pid:  cmd.Process.Pid,
		done: make(chan struct{}),
	}
	go func() {
		_ = cmd.Wait()
		close(sp.done)
	}()
	t.Cleanup(func() {
		_ = syscall.Kill(sp.pid, syscall.SIGKILL)
		select {
		case <-sp.done:
		case <-time.After(testWaitTimeout):
		}
	})
	return sp
}

func registerPIDCleanup(t *testing.T, pid int) {
	t.Helper()
	t.Cleanup(func() {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	})
}

func waitForPIDFile(t *testing.T, path string) int {
	t.Helper()
	var pid int
	waitForCondition(t, "pidfile "+path, func() bool {
		data, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		s := strings.TrimSpace(string(data))
		if s == "" {
			return false
		}
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 {
			return false
		}
		pid = n
		return true
	})
	return pid
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	waitForCondition(t, "file "+path, func() bool {
		_, err := os.Stat(path)
		return err == nil
	})
}

func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func (sp *startedProc) alive() bool {
	select {
	case <-sp.done:
		return false
	default:
		return true
	}
}

func (sp *startedProc) waitDead() bool {
	select {
	case <-sp.done:
		return true
	case <-time.After(testWaitTimeout):
		return false
	}
}

func waitPIDDead(t *testing.T, pid int) bool {
	t.Helper()
	waitForCondition(t, fmt.Sprintf("pid %d to exit", pid), func() bool {
		return !pidAlive(pid)
	})
	return true
}

func (f *fixture) useWindowPID(block string, pid int) {
	f.t.Helper()
	f.setRexProcessBlock(block, fmt.Sprintf(`{"last_exit":null,"child":{"pid":%d}}`, pid))
}

func TestCloseStopsWindowTreeInWorktreeOnly(t *testing.T) {
	f := newCloseFixture(t)
	worktree := filepath.Join(f.tmpDir, "wt")
	createWorktree(t, f.repoDir, worktree, "wt")

	f.seedRecord("", stateRecord{
		Window: "win-1",
		Block:  "block-1",
		Name:   "subagent-build-widget",
		CWD:    worktree,
		Host:   "local",
	})

	childPIDFile := filepath.Join(f.tmpDir, "tree-child.pid")
	tree := startProcInDir(t, worktree, "bash", "-c", `sleep 300 & echo $! >"$1"; wait`, "_", childPIDFile)
	childPID := waitForPIDFile(t, childPIDFile)
	registerPIDCleanup(t, childPID)
	f.useWindowPID("block-1", tree.pid)

	neighbour := startProcInDir(t, worktree, "sleep", "300")
	bystander := startProcInDir(t, f.tmpDir, "sleep", "300")

	if !tree.alive() || !pidAlive(childPID) || !neighbour.alive() || !bystander.alive() {
		t.Fatalf("expected all test processes to be alive before close")
	}

	_, stderr, code := f.run("close", "win-1")
	if code != 0 {
		t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
	}
	assertContains(t, stderr, fmt.Sprintf("stopped pid %d", tree.pid))
	assertContains(t, stderr, "sleep 300")
	assertContains(t, f.readLog("rex.log"), "local window close win-1")

	if !tree.waitDead() {
		t.Fatalf("close left pid %d (window tree in worktree) running", tree.pid)
	}
	if !waitPIDDead(t, childPID) {
		t.Fatalf("close left child pid %d running", childPID)
	}
	if !neighbour.alive() {
		t.Fatalf("close killed neighbour pid %d outside window tree", neighbour.pid)
	}
	if !bystander.alive() {
		t.Fatalf("close killed bystander pid %d outside worktree", bystander.pid)
	}
}

func TestCloseReapsReparentedPeersInGroup(t *testing.T) {
	f := newCloseFixture(t)
	worktree := filepath.Join(f.tmpDir, "wt")
	outside := filepath.Join(f.tmpDir, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	createWorktree(t, f.repoDir, worktree, "wt")

	f.seedRecord("", stateRecord{
		Window: "win-1",
		Block:  "block-1",
		Name:   "subagent-build-widget",
		CWD:    worktree,
		Host:   "local",
	})

	inPIDFile := filepath.Join(f.tmpDir, "reparented-in.pid")
	outPIDFile := filepath.Join(f.tmpDir, "reparented-out.pid")
	pyScript := `import os, signal, subprocess, sys
worktree, outside, pid_in, pid_out = sys.argv[1:5]
os.setsid()
def spawn_reparented(cwd, pidfile):
    mid = os.fork()
    if mid == 0:
        os.chdir(cwd)
        proc = subprocess.Popen(["sleep", "300"], stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        with open(pidfile, "w") as h:
            h.write("%d\n" % proc.pid)
        os._exit(0)
    os.waitpid(mid, 0)
spawn_reparented(worktree, pid_in)
spawn_reparented(outside, pid_out)
signal.pause()`
	root := startProcInDir(t, worktree, "python3", "-c", pyScript, worktree, outside, inPIDFile, outPIDFile)
	inPID := waitForPIDFile(t, inPIDFile)
	outPID := waitForPIDFile(t, outPIDFile)
	registerPIDCleanup(t, inPID)
	registerPIDCleanup(t, outPID)
	f.useWindowPID("block-1", root.pid)

	unrelated := startProcInDir(t, worktree, "sleep", "300")

	_, stderr, code := f.run("close", "win-1")
	if code != 0 {
		t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
	}
	assertContains(t, stderr, fmt.Sprintf("stopped pid %d", inPID))

	if !waitPIDDead(t, inPID) {
		t.Fatalf("close left reparented pid %d (same group, in worktree) running", inPID)
	}
	if !pidAlive(outPID) {
		t.Fatalf("close killed reparented pid %d outside worktree", outPID)
	}
	if !unrelated.alive() {
		t.Fatalf("close killed unrelated pid %d inside worktree", unrelated.pid)
	}
}

func TestCloseEscalatesSIGINTToSIGTERM(t *testing.T) {
	f := newCloseFixture(t)
	worktree := filepath.Join(f.tmpDir, "wt")
	createWorktree(t, f.repoDir, worktree, "wt")

	f.seedRecord("", stateRecord{
		Window: "win-1",
		Block:  "block-1",
		Name:   "subagent-build-widget",
		CWD:    worktree,
		Host:   "local",
	})

	readyFile := filepath.Join(f.tmpDir, "stubborn.ready")
	stubborn := startProcInDir(t, worktree, "bash", "-c", `trap "" INT; echo $$ >"$1"; exec sleep 300`, "_", readyFile)
	_ = waitForPIDFile(t, readyFile)
	f.useWindowPID("block-1", stubborn.pid)

	_, stderr, code := f.run("close", "win-1")
	if code != 0 {
		t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
	}
	assertContains(t, stderr, fmt.Sprintf("stopped pid %d", stubborn.pid))
	if !stubborn.waitDead() {
		t.Fatalf("close left stubborn pid %d running after SIGTERM escalation", stubborn.pid)
	}
}

func TestCloseFindsRecordFromAnotherRepo(t *testing.T) {
	f := newCloseFixture(t)
	worktree := filepath.Join(f.tmpDir, "wt")
	otherRepo := filepath.Join(f.tmpDir, "other")
	if err := os.MkdirAll(otherRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	createWorktree(t, f.repoDir, worktree, "wt")
	initGitRepo(t, otherRepo)

	f.seedRecord("", stateRecord{
		Window: "win-1",
		Block:  "block-1",
		Name:   "subagent-build-widget",
		CWD:    worktree,
		Host:   "local",
	})
	leaked := startProcInDir(t, worktree, "sleep", "300")
	f.useWindowPID("block-1", leaked.pid)

	f.setEnv("SUBAGENT_REAP_GRACE_MS", "bad")
	f.setEnv("SUBAGENT_REAP_POLL_MS", "0")
	_, stderr, code := f.runInDir(otherRepo, "", "close", "win-1")
	if code != 0 {
		t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
	}
	assertContains(t, stderr, fmt.Sprintf("stopped pid %d", leaked.pid))
	if !leaked.waitDead() {
		t.Fatalf("close from another repo left pid %d running", leaked.pid)
	}
}

func TestCloseMainCheckoutAndWorktreeBoundaries(t *testing.T) {
	f := newCloseFixture(t)

	t.Run("leaves main checkout processes alone", func(t *testing.T) {
		f.seedRecord("", stateRecord{
			Window: "win-1",
			Block:  "block-1",
			Name:   "subagent-build-widget",
			CWD:    f.repoDir,
			Host:   "local",
		})
		kept := startProcInDir(t, f.repoDir, "sleep", "300")
		f.useWindowPID("block-1", kept.pid)

		_, stderr, code := f.run("close", "win-1")
		if code != 0 {
			t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "not reaping")
		if !kept.alive() {
			t.Fatalf("close killed pid %d in main checkout", kept.pid)
		}
	})

	t.Run("reaps nothing under main checkout subdir", func(t *testing.T) {
		subdir := filepath.Join(f.repoDir, "subdir")
		if err := os.MkdirAll(subdir, 0o755); err != nil {
			t.Fatal(err)
		}
		f.seedRecord("", stateRecord{
			Window: "win-2",
			Block:  "block-2",
			Name:   "subagent-build-widget2",
			CWD:    subdir,
			Host:   "local",
		})
		kept := startProcInDir(t, subdir, "sleep", "300")
		f.useWindowPID("block-2", kept.pid)

		_, stderr, code := f.run("close", "win-2")
		if code != 0 {
			t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "not reaping")
		if !kept.alive() {
			t.Fatalf("close killed pid %d in main checkout subdir", kept.pid)
		}
	})

	t.Run("reaps whole worktree when launch cwd is a subdir", func(t *testing.T) {
		worktree := filepath.Join(f.tmpDir, "wt")
		createWorktree(t, f.repoDir, worktree, "wt")
		nested := filepath.Join(worktree, "nested")
		if err := os.MkdirAll(nested, 0o755); err != nil {
			t.Fatal(err)
		}
		f.seedRecord("", stateRecord{
			Window: "win-3",
			Block:  "block-3",
			Name:   "subagent-build-widget3",
			CWD:    nested,
			Host:   "local",
		})
		own := startProcInDir(t, worktree, "sleep", "300")
		f.useWindowPID("block-3", own.pid)

		_, stderr, code := f.run("close", "win-3")
		if code != 0 {
			t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, fmt.Sprintf("stopped pid %d", own.pid))
		if !own.waitDead() {
			t.Fatalf("close left pid %d at worktree root running", own.pid)
		}
	})
}

func TestCloseRexRefusalsKeepRecordAndStopNothing(t *testing.T) {
	f := newCloseFixture(t)
	worktree := filepath.Join(f.tmpDir, "wt")
	createWorktree(t, f.repoDir, worktree, "wt")

	f.seedRecord("", stateRecord{
		Window: "win-1",
		Block:  "block-1",
		Name:   "subagent-build-widget",
		CWD:    worktree,
		Host:   "local",
	})
	leaked := startProcInDir(t, worktree, "sleep", "300")
	f.useWindowPID("block-1", leaked.pid)

	f.setRexCloseMode("local", "error")
	_, stderr, code := f.run("close", "win-1")
	if code == 0 {
		t.Fatalf("expected non-zero exit")
	}
	assertContains(t, stderr, "could not close")
	assertContains(t, stderr, "Rex connection reset")
	assertContains(t, stderr, "kept record")
	if len(f.stateFiles()) != 1 || !leaked.alive() {
		t.Fatalf("expected record kept and pid %d alive on rex error", leaked.pid)
	}

	f.setRexCloseMode("local", "refusal")
	_, stderr, code = f.run("close", "win-1")
	if code == 0 {
		t.Fatalf("expected non-zero exit on refusal")
	}
	assertContains(t, stderr, "could not close")
	if len(f.stateFiles()) != 1 || !leaked.alive() {
		t.Fatalf("expected record kept and pid %d alive on non-exit-3 refusal", leaked.pid)
	}

	f.setRexCloseMode("local", "notfound")
	_, stderr, code = f.run("close", "win-1")
	if code == 0 {
		t.Fatalf("expected non-zero exit when window not found with exit code 1")
	}
	assertContains(t, stderr, "could not close")
	if len(f.stateFiles()) != 1 || !leaked.alive() {
		t.Fatalf("expected record kept and pid %d alive on exit-1 not-found refusal", leaked.pid)
	}

	f.setRexCloseMode("local", "")
	_, stderr, code = f.run("close", "win-1")
	if code != 0 {
		t.Fatalf("retry close exit=%d stderr:\n%s", code, stderr)
	}
	assertContains(t, stderr, fmt.Sprintf("stopped pid %d", leaked.pid))
	if !leaked.waitDead() {
		t.Fatalf("retried close left pid %d running", leaked.pid)
	}
	if len(f.stateFiles()) != 0 {
		t.Fatalf("expected record removed on retry, got %v", f.stateFiles())
	}
}

func TestCloseMalformedAndMissingTrees(t *testing.T) {
	f := newCloseFixture(t)
	worktree := filepath.Join(f.tmpDir, "wt")
	createWorktree(t, f.repoDir, worktree, "wt")
	kept := startProcInDir(t, worktree, "sleep", "300")

	t.Run("malformed or null child pid does not signal", func(t *testing.T) {
		cases := []struct {
			name        string
			processJSON string
		}{
			{"garbage string pid", fmt.Sprintf(`{"child":{"pid":"garbage %d"}}`, kept.pid)},
			{"trailing newline pid string", fmt.Sprintf(`{"child":{"pid":"%d\n"}}`, kept.pid)},
			{"null pid", `{"child":{"pid":null}}`},
			{"bool pid", `{"child":{"pid":true}}`},
			{"zero pid", `{"child":{"pid":0}}`},
			{"non-json", "not json"},
		}
		for _, tc := range cases {
			f.seedRecord("", stateRecord{
				Window: "win-1",
				Block:  "block-1",
				Name:   "subagent-build-widget",
				CWD:    worktree,
				Host:   "local",
			})
			f.setRexProcessBlock("block-1", tc.processJSON)
			_, stderr, code := f.run("close", "win-1")
			if code != 0 {
				t.Fatalf("%s: close exit=%d stderr:\n%s", tc.name, code, stderr)
			}
			assertContains(t, stderr, "cannot read the process tree")
			if !kept.alive() {
				t.Fatalf("%s: close signalled pid %d", tc.name, kept.pid)
			}
		}
	})

	t.Run("no worktree recorded", func(t *testing.T) {
		f.seedRecord("", stateRecord{
			Window: "win-2",
			Block:  "block-2",
			Name:   "subagent-build-missingwt",
			CWD:    filepath.Join(f.tmpDir, "missing"),
			Host:   "local",
		})
		_, stderr, code := f.run("close", "win-2")
		if code != 0 {
			t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "no worktree recorded")
	})

	t.Run("no processes left in worktree", func(t *testing.T) {
		f.seedRecord("", stateRecord{
			Window: "win-3",
			Block:  "block-3",
			Name:   "subagent-build-empty",
			CWD:    worktree,
			Host:   "local",
		})
		outside := startProcInDir(t, f.tmpDir, "sleep", "300")
		f.useWindowPID("block-3", outside.pid)

		_, stderr, code := f.run("close", "win-3")
		if code != 0 {
			t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "no processes of this window left")
		if !outside.alive() {
			t.Fatalf("close killed outside process %d", outside.pid)
		}
	})
}

func TestCloseDoesNotEscalateWhenProcessLeavesWorktree(t *testing.T) {
	f := newCloseFixture(t)
	worktree := filepath.Join(f.tmpDir, "wt")
	outside := filepath.Join(f.tmpDir, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	createWorktree(t, f.repoDir, worktree, "wt")

	f.seedRecord("", stateRecord{
		Window: "win-1",
		Block:  "block-1",
		Name:   "subagent-build-widget",
		CWD:    worktree,
		Host:   "local",
	})

	readyFile := filepath.Join(f.tmpDir, "mover.ready")
	movedFile := filepath.Join(f.tmpDir, "mover.moved")
	pyScript := `import os, signal, sys
outside, ready, moved = sys.argv[1:4]
def move(*_):
    os.chdir(outside)
    open(moved, "w").close()
signal.signal(signal.SIGINT, move)
open(ready, "w").close()
while True:
    signal.pause()`
	mover := startProcInDir(t, worktree, "python3", "-c", pyScript, outside, readyFile, movedFile)
	waitForFile(t, readyFile)
	f.useWindowPID("block-1", mover.pid)

	_, stderr, code := f.run("close", "win-1")
	if code != 0 {
		t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
	}
	assertContains(t, stderr, fmt.Sprintf("pid %d left", mover.pid))
	assertContains(t, stderr, "not terminating")
	if _, err := os.Stat(movedFile); err != nil {
		t.Fatalf("SIGINT handler did not run before escalation: %v", err)
	}
	if !mover.alive() {
		t.Fatalf("close terminated mover pid %d after it left worktree", mover.pid)
	}
}

func TestCloseBackslashAndNewlinePaths(t *testing.T) {
	f := newCloseFixture(t)

	t.Run("worktree path with backslash matches subdirs not sibling prefix", func(t *testing.T) {
		worktree := filepath.Join(f.tmpDir, `wt\back`)
		sub := filepath.Join(worktree, "sub")
		siblingPrefix := filepath.Join(f.tmpDir, `wt\back2`)
		createWorktree(t, f.repoDir, worktree, "wt-back")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(siblingPrefix, 0o755); err != nil {
			t.Fatal(err)
		}

		f.seedRecord("", stateRecord{
			Window: "win-1",
			Block:  "block-1",
			Name:   "subagent-build-widget",
			CWD:    worktree,
			Host:   "local",
		})
		ownPIDFile := filepath.Join(f.tmpDir, "bs-own.pid")
		sibPIDFile := filepath.Join(f.tmpDir, "bs-sib.pid")
		pyScript := `import os, signal, subprocess, sys
sub, sib, own_file, sib_file = sys.argv[1:5]
os.setsid()
def spawn(cwd, pidfile):
    mid = os.fork()
    if mid == 0:
        os.chdir(cwd)
        proc = subprocess.Popen(["sleep", "300"], stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        with open(pidfile, "w") as h:
            h.write("%d\n" % proc.pid)
        os._exit(0)
    os.waitpid(mid, 0)
spawn(sub, own_file)
spawn(sib, sib_file)
signal.pause()`
		root := startProcInDir(t, f.tmpDir, "python3", "-c", pyScript, sub, siblingPrefix, ownPIDFile, sibPIDFile)
		ownPID := waitForPIDFile(t, ownPIDFile)
		sibPID := waitForPIDFile(t, sibPIDFile)
		registerPIDCleanup(t, ownPID)
		registerPIDCleanup(t, sibPID)
		f.useWindowPID("block-1", root.pid)

		_, stderr, code := f.run("close", "win-1")
		if code != 0 {
			t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, fmt.Sprintf("stopped pid %d", ownPID))
		if !waitPIDDead(t, ownPID) {
			t.Fatalf("close left pid %d running in backslash subdir", ownPID)
		}
		if !pidAlive(sibPID) {
			t.Fatalf("close killed sibling pid %d in %s", sibPID, siblingPrefix)
		}
	})

	t.Run("worktree path with newline matches only exact newline not backslash-n", func(t *testing.T) {
		wtNewline := filepath.Join(f.tmpDir, "wt\nline")
		wtLiteralBackslashN := filepath.Join(f.tmpDir, `wt\nline`)
		createWorktree(t, f.repoDir, wtNewline, "wt-nl")
		if err := os.MkdirAll(wtLiteralBackslashN, 0o755); err != nil {
			t.Fatal(err)
		}

		f.seedRecord("", stateRecord{
			Window: "win-2",
			Block:  "block-2",
			Name:   "subagent-build-nl",
			CWD:    wtNewline,
			Host:   "local",
		})

		decoyPIDFile := filepath.Join(f.tmpDir, "decoy.pid")
		ownPIDFile := filepath.Join(f.tmpDir, "own.pid")
		pyScript := `import os, signal, subprocess, sys
wt_nl, wt_bsn, own_file, decoy_file = sys.argv[1:5]
os.setsid()
def spawn(cwd, pidfile):
    mid = os.fork()
    if mid == 0:
        os.chdir(cwd)
        proc = subprocess.Popen(["sleep", "300"], stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        with open(pidfile, "w") as h:
            h.write("%d\n" % proc.pid)
        os._exit(0)
    os.waitpid(mid, 0)
spawn(wt_nl, own_file)
spawn(wt_bsn, decoy_file)
signal.pause()`
		root := startProcInDir(t, f.tmpDir, "python3", "-c", pyScript, wtNewline, wtLiteralBackslashN, ownPIDFile, decoyPIDFile)
		ownPID := waitForPIDFile(t, ownPIDFile)
		decoyPID := waitForPIDFile(t, decoyPIDFile)
		registerPIDCleanup(t, ownPID)
		registerPIDCleanup(t, decoyPID)
		f.useWindowPID("block-2", root.pid)

		_, stderr, code := f.run("close", "win-2")
		if code != 0 {
			t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, fmt.Sprintf("stopped pid %d", ownPID))
		if !waitPIDDead(t, ownPID) {
			t.Fatalf("close left pid %d running in newline worktree", ownPID)
		}
		if !pidAlive(decoyPID) {
			t.Fatalf("close killed decoy pid %d in literal backslash-n directory", decoyPID)
		}
	})
}

func TestCloseRelativeXDGStateHome(t *testing.T) {
	f := newCloseFixture(t)
	worktree := filepath.Join(f.tmpDir, "wt")
	otherRepo := filepath.Join(f.tmpDir, "other")
	if err := os.MkdirAll(otherRepo, 0o755); err != nil {
		t.Fatal(err)
	}
	createWorktree(t, f.repoDir, worktree, "wt")
	initGitRepo(t, otherRepo)

	f.setEnv("XDG_STATE_HOME", "relative-state")
	f.seedRecord("", stateRecord{
		Window: "win-1",
		Block:  "block-1",
		Name:   "subagent-build-widget",
		CWD:    worktree,
		Host:   "local",
	})
	decoyDir := filepath.Join(f.repoDir, "relative-state", "subagent", "windows")
	if err := os.MkdirAll(decoyDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(decoyDir, "decoy.json"), []byte(`{"version":1,"window":"win-1","block":"b","name":"decoy"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	leaked := startProcInDir(t, worktree, "sleep", "300")
	f.useWindowPID("block-1", leaked.pid)

	f.setEnv("SUBAGENT_REAP_GRACE_MS", "bad")
	f.setEnv("SUBAGENT_REAP_POLL_MS", "0")
	_, stderr, code := f.runInDir(otherRepo, "", "close", "win-1")
	if code != 0 {
		t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
	}
	assertContains(t, stderr, fmt.Sprintf("stopped pid %d", leaked.pid))
	if !leaked.waitDead() {
		t.Fatalf("close left pid %d running with relative XDG_STATE_HOME", leaked.pid)
	}
	if len(f.stateFiles()) != 0 {
		t.Fatalf("expected home state record removed, got %v", f.stateFiles())
	}
	if _, err := os.Stat(filepath.Join(decoyDir, "decoy.json")); err != nil {
		t.Fatalf("expected decoy untouched: %v", err)
	}
}

func TestCloseNeverSignalsSelfOrAncestors(t *testing.T) {
	f := newCloseFixture(t)
	worktree := filepath.Join(f.tmpDir, "wt")
	createWorktree(t, f.repoDir, worktree, "wt")

	f.seedRecord("", stateRecord{
		Window: "win-1",
		Block:  "block-1",
		Name:   "subagent-build-widget",
		CWD:    worktree,
		Host:   "local",
	})

	parentPIDFile := filepath.Join(f.tmpDir, "parent.pid")
	goFile := filepath.Join(f.tmpDir, "go")
	goGate, releaseGo := newFIFOGate(t, goFile)
	_ = goGate
	// Do not exec in the last command so bash remains the parent of subagent close.
	script := fmt.Sprintf(`echo $$ > %q; read _ < %q || true; %q close win-1`, parentPIDFile, goFile, binaryPath)

	cmd := exec.Command("bash", "-c", script)
	cmd.Dir = worktree
	cmd.Env = f.buildEnv()
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- cmd.Wait()
	}()
	waited := false
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		releaseGo()
		if !waited {
			select {
			case <-done:
			case <-time.After(testWaitTimeout):
			}
		}
	})

	parentPID := waitForPIDFile(t, parentPIDFile)
	f.useWindowPID("block-1", parentPID)
	releaseGo()

	select {
	case err := <-done:
		waited = true
		if err != nil {
			t.Fatalf("parent running close failed: %v\nstderr:\n%s", err, errBuf.String())
		}
	case <-time.After(testWaitTimeout):
		t.Fatalf("parent running close timed out after %s", testWaitTimeout)
	}
	assertContains(t, errBuf.String(), "no processes of this window left")
}

func TestClosePIDReuseProtection(t *testing.T) {
	f := newCloseFixture(t)
	worktree := filepath.Join(f.tmpDir, "wt")
	createWorktree(t, f.repoDir, worktree, "wt")

	installPSReuseStub := func(t *testing.T, targetPID int, counterName string, triggerAfterCalls int) {
		t.Helper()
		counterFile := filepath.Join(f.root, counterName)
		psStub := fmt.Sprintf(`#!/bin/sh
set -eu
for arg in "$@"; do
    case "$arg" in
        *lstart*)
            case " $* " in
                *" -p "*)
                    count=0
                    if [ -f %q ]; then
                        count=$(cat %q)
                    fi
                    count=$((count + 1))
                    printf '%%s\n' "$count" > %q
                    out=$(/bin/ps "$@")
                    if [ "$count" -ge %d ]; then
                        printf '%%s\n' "$out" | awk -v pid=%d '$1 == pid { print $1, $2, "Fri Jan  1 00:00:00 2027"; next } { print }'
                        exit 0
                    fi
                    printf '%%s\n' "$out"
                    exit 0
                    ;;
            esac
            ;;
    esac
done
exec /bin/ps "$@"
`, counterFile, counterFile, counterFile, triggerAfterCalls, targetPID)
		writeExe(t, filepath.Join(f.binDir, "ps"), psStub)
	}

	t.Run("skips SIGINT when start time changed after snapshot", func(t *testing.T) {
		f.seedRecord("", stateRecord{
			Window: "win-1",
			Block:  "block-1",
			Name:   "subagent-build-widget",
			CWD:    worktree,
			Host:   "local",
		})
		reused := startProcInDir(t, worktree, "sleep", "300")
		f.useWindowPID("block-1", reused.pid)
		installPSReuseStub(t, reused.pid, "ps-count-1", 1)

		_, stderr, code := f.run("close", "win-1")
		if code != 0 {
			t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "start time changed")
		assertNotContains(t, stderr, fmt.Sprintf("stopped pid %d", reused.pid))
		if !reused.alive() {
			t.Fatalf("close signalled reused pid %d", reused.pid)
		}
	})

	t.Run("skips SIGTERM when start time changed during grace period", func(t *testing.T) {
		f.seedRecord("", stateRecord{
			Window: "win-2",
			Block:  "block-2",
			Name:   "subagent-build-widget2",
			CWD:    worktree,
			Host:   "local",
		})
		readyFile := filepath.Join(f.tmpDir, "stubborn.ready")
		reused := startProcInDir(t, worktree, "bash", "-c", `trap "" INT; echo $$ >"$1"; exec sleep 300`, "_", readyFile)
		_ = waitForPIDFile(t, readyFile)
		f.useWindowPID("block-2", reused.pid)
		f.setEnv("SUBAGENT_REAP_GRACE_MS", "0")
		installPSReuseStub(t, reused.pid, "ps-count-2", 3)

		_, stderr, code := f.run("close", "win-2")
		if code != 0 {
			t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "start time changed")
		if !reused.alive() {
			t.Fatalf("close sent SIGTERM to reused pid %d", reused.pid)
		}
	})
}

func TestCloseReportsProcessSurvivingSIGTERM(t *testing.T) {
	f := newCloseFixture(t)
	worktree := filepath.Join(f.tmpDir, "wt")
	createWorktree(t, f.repoDir, worktree, "wt")

	f.seedRecord("", stateRecord{
		Window: "win-1",
		Block:  "block-1",
		Name:   "subagent-build-widget",
		CWD:    worktree,
		Host:   "local",
	})
	readyFile := filepath.Join(f.tmpDir, "immortal.ready")
	immortal := startProcInDir(t, worktree, "bash", "-c", `trap "" INT TERM; echo $$ >"$1"; exec sleep 300`, "_", readyFile)
	_ = waitForPIDFile(t, readyFile)
	f.useWindowPID("block-1", immortal.pid)

	_, stderr, code := f.run("close", "win-1")
	if code != 0 {
		t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
	}
	assertContains(t, stderr, fmt.Sprintf("pid %d survived SIGTERM", immortal.pid))
	if !immortal.alive() {
		t.Fatalf("expected immortal pid %d to survive SIGTERM", immortal.pid)
	}
}
