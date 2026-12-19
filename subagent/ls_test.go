package subagent_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLSOpenAndExited(t *testing.T) {
	f := newFixture(t)
	f.seedRecord("win-1.json", stateRecord{
		Window:    "win-1",
		Block:     "block-1",
		Name:      "subagent-build-widget",
		Stage:     "build",
		Item:      "widget",
		Caller:    "recado://local/manager",
		CWD:       f.repoDir,
		Host:      "local",
		BriefRead: true,
	})
	f.seedRecord("win-2.json", stateRecord{
		Window:    "win-2",
		Block:     "block-2",
		Name:      "subagent-mgr",
		Stage:     "",
		Item:      "mgr",
		Caller:    "recado://local/manager",
		CWD:       f.repoDir,
		Host:      "local",
		BriefRead: true,
	})
	f.seedRecord("win-3.json", stateRecord{
		Window:    "win-3",
		Block:     "block-3",
		Name:      "subagent-review-arch",
		Stage:     "review",
		Axis:      "quality",
		Item:      "arch",
		Caller:    "recado://local/manager",
		CWD:       f.repoDir,
		Host:      "local",
		BriefRead: true,
	})

	stdout, stderr, code := f.run("ls")
	if code != 0 {
		t.Fatalf("ls exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	for _, want := range []string{"build", "review quality", "widget", "mgr", "arch", "recado://local/manager", "win-1", "win-2", "win-3", "local"} {
		assertContains(t, stdout, want)
	}
	for _, line := range strings.Split(strings.TrimSuffix(stdout, "\n"), "\n") {
		if strings.Contains(line, "subagent-mgr") {
			fields := strings.Fields(line)
			if len(fields) < 2 || fields[1] != "-" {
				t.Fatalf("ad-hoc row = %q, want stage \"-\"", line)
			}
		}
	}
	assertNotContains(t, stdout, "brief unread")

	f.setRexProcessServer("local", `{"last_exit":0}`)
	stdout, stderr, code = f.run("ls")
	if code != 0 {
		t.Fatalf("ls (exited) exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	if strings.TrimSpace(stdout) != "" {
		t.Fatalf("expected empty output when all Subagents exited, got:\n%s", stdout)
	}
}

func TestLSRealWindowIDAndBriefUnread(t *testing.T) {
	f := newFixture(t)
	f.seedRecord("opaque-state-file-name.json", stateRecord{
		Window:    "win:99",
		Block:     "block-99",
		Name:      "subagent-build-realid",
		Stage:     "build",
		Item:      "realid",
		Caller:    "recado://local/manager",
		CWD:       f.repoDir,
		Host:      "local",
		BriefRead: false,
	})

	stdout, stderr, code := f.run("ls")
	if code != 0 {
		t.Fatalf("ls exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	assertContains(t, stdout, "win:99")
	assertContains(t, stdout, "brief unread  local")
	assertNotContains(t, stdout, "opaque-state-file-name")
}

func TestLSUntrackedWindow(t *testing.T) {
	f := newFixture(t)
	f.setRexWindows("local", []stubWindow{
		{Label: "subagent-build-widget", WindowID: "win-1"},
		{Label: "editor", WindowID: "win-2"},
	})

	stdout, stderr, code := f.run("ls")
	if code != 0 {
		t.Fatalf("ls exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	assertContains(t, stdout, "subagent-build-widget")
	assertContains(t, stdout, "win-1")
	assertContains(t, stdout, "untracked  local")
	assertNotContains(t, stdout, "editor")
	assertNotContains(t, stdout, "win-2")
}

func TestLSIgnoresNonRecordFiles(t *testing.T) {
	f := newFixture(t)
	f.seedRecord("valid.json", stateRecord{
		Window:    "win-valid",
		Block:     "block-valid",
		Name:      "subagent-build-valid",
		Stage:     "build",
		Item:      "valid",
		Caller:    "recado://local/manager",
		CWD:       f.repoDir,
		Host:      "local",
		BriefRead: true,
	})
	f.seedRawStateFile("ignored.txt", `{"version":1,"window":"win-txt","block":"btxt","name":"subagent-txt","host":"local"}`)
	f.seedRawStateFile(".tmp-1234", `{"version":1,"window":"win-tmp","block":"btmp","name":"subagent-tmp","host":"local"}`)
	f.seedRawStateFile("bad.json", "{not valid json")
	f.seedRawStateFile("wrong-version.json", `{"version":99,"window":"win-v99","block":"b99","name":"subagent-v99"}`)
	if err := os.MkdirAll(filepath.Join(f.windowsDir(), "subdir"), 0o755); err != nil {
		t.Fatalf("mkdir subdir: %v", err)
	}

	stdout, stderr, code := f.run("ls")
	if code != 0 {
		t.Fatalf("ls exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	assertContains(t, stdout, "subagent-build-valid")
	assertNotContains(t, stdout, "subagent-txt")
	assertNotContains(t, stdout, "subagent-tmp")
	assertNotContains(t, stdout, "subagent-v99")
}

func TestLSRelativeXDGStateHomeFallback(t *testing.T) {
	f := newFixture(t)
	f.setEnv("XDG_STATE_HOME", "relative/state")

	// Seed valid record under $HOME/.local/state/subagent/windows.
	f.seedRecord("home-win.json", stateRecord{
		Window:    "win-home",
		Block:     "block-home",
		Name:      "subagent-build-home",
		Stage:     "build",
		Item:      "home",
		Caller:    "recado://local/manager",
		CWD:       f.repoDir,
		Host:      "local",
		BriefRead: true,
	})

	// Seed decoy under relative path in repoDir; must NOT be read.
	decoyDir := filepath.Join(f.repoDir, "relative", "state", "subagent", "windows")
	if err := os.MkdirAll(decoyDir, 0o755); err != nil {
		t.Fatalf("mkdir decoy: %v", err)
	}
	decoy := `{"version":1,"window":"win-decoy","block":"block-decoy","name":"subagent-build-decoy","stage":"build","item":"decoy","caller":"recado://local/m","cwd":"/tmp","host":"local","brief_read":true}`
	if err := os.WriteFile(filepath.Join(decoyDir, "decoy.json"), []byte(decoy), 0o644); err != nil {
		t.Fatalf("write decoy: %v", err)
	}

	stdout, stderr, code := f.run("ls")
	if code != 0 {
		t.Fatalf("ls exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	assertContains(t, stdout, "subagent-build-home")
	assertNotContains(t, stdout, "subagent-build-decoy")
}

func TestLSMissingRexAndRexBinDir(t *testing.T) {
	f := newFixture(t)
	f.setEnv("PATH", f.binDir)
	f.unsetEnv("REX_BIN_DIR")

	rexPath := filepath.Join(f.binDir, "rex")
	altDir := filepath.Join(f.root, "alt-rex")
	if err := os.MkdirAll(altDir, 0o755); err != nil {
		t.Fatalf("mkdir alt-rex: %v", err)
	}
	if err := os.Rename(rexPath, filepath.Join(altDir, "rex")); err != nil {
		t.Fatalf("move rex: %v", err)
	}

	_, stderr, code := f.run("ls")
	if code != 1 {
		t.Fatalf("expected exit 1 when rex missing, got %d; stderr:\n%s", code, stderr)
	}
	assertContains(t, stderr, "[subagent] rex not found on PATH or in REX_BIN_DIR")

	f.setEnv("REX_BIN_DIR", altDir)
	_, stderr, code = f.run("ls")
	if code != 0 {
		t.Fatalf("expected exit 0 with REX_BIN_DIR, got %d; stderr:\n%s", code, stderr)
	}
}

func TestLSRejectsExtraArgs(t *testing.T) {
	f := newFixture(t)
	_, stderr, code := f.run("ls", "extra")
	if code != 1 {
		t.Fatalf("expected exit 1, got %d; stderr:\n%s", code, stderr)
	}
	assertContains(t, stderr, "[subagent] ls takes no arguments")
}

func TestLSRemoteHostsConcurrentInTOMLOrder(t *testing.T) {
	f := newFixture(t)
	f.writeMachinesTOML(`
[machines.alpha]
kind = "ssh"
target = "alpha-host"

[machines.beta]
kind = "ssh"
target = "beta-host"

[machines.gamma]
kind = "ssh"
target = "gamma-host"
`)
	f.failSSHTarget("beta-host")
	f.setRexWindows("alpha", []stubWindow{{Label: "subagent-alpha-task", WindowID: "win-a"}})
	f.setRexWindows("gamma", []stubWindow{{Label: "subagent-gamma-task", WindowID: "win-g"}})

	// Hold alpha-host until gamma-host finishes so completion order differs from
	// machines.toml order without any timing sleeps.
	alphaGateFile := filepath.Join(f.root, "alpha-gate")
	alphaGate, releaseAlpha := newFIFOGate(t, alphaGateFile)
	_ = alphaGate
	origSSH := filepath.Join(f.binDir, "ssh.orig")
	if err := os.Rename(filepath.Join(f.binDir, "ssh"), origSSH); err != nil {
		t.Fatalf("rename ssh: %v", err)
	}
	writeExe(t, filepath.Join(f.binDir, "ssh"), `#!/bin/sh
set -u
target=""
prev=""
for arg in "$@"; do
    case "$arg" in
        -n) ;;
        -o) prev="-o" ;;
        *)
            if [ "$prev" = "-o" ]; then
                prev=""
            else
                target="$arg"
                break
            fi
            ;;
    esac
done
case "$target" in
    alpha-host)
        read _ < "$FIXTURE_DIR/alpha-gate" || true
        ;;
    gamma-host)
        status=0
        "`+origSSH+`" "$@" || status=$?
        printf '\n' > "$FIXTURE_DIR/alpha-gate"
        exit "$status"
        ;;
esac
exec "`+origSSH+`" "$@"
`)

	type lsResult struct {
		stdout string
		stderr string
		code   int
	}
	result := make(chan lsResult, 1)
	go func() {
		stdout, stderr, code := f.run("ls")
		result <- lsResult{stdout: stdout, stderr: stderr, code: code}
	}()

	var stdout, stderr string
	var code int
	select {
	case res := <-result:
		stdout, stderr, code = res.stdout, res.stderr, res.code
	case <-time.After(testWaitTimeout):
		releaseAlpha()
		<-result
		t.Fatalf("ls did not finish within %s", testWaitTimeout)
	}
	if code != 0 {
		t.Fatalf("ls exit code = %d, want 0; stderr:\n%s", code, stderr)
	}

	alphaIdx := strings.Index(stdout, "subagent-alpha-task")
	betaIdx := strings.Index(stdout, "beta unreachable")
	gammaIdx := strings.Index(stdout, "subagent-gamma-task")
	if alphaIdx < 0 || betaIdx < 0 || gammaIdx < 0 {
		t.Fatalf("missing expected remote host rows in stdout:\n%s", stdout)
	}
	if !(alphaIdx < betaIdx && betaIdx < gammaIdx) {
		t.Fatalf("expected machines.toml order (alpha < beta < gamma), got:\n%s", stdout)
	}
}

func TestLSReachesEveryHostNotOnlyFirst(t *testing.T) {
	f := newFixture(t)
	f.writeMachinesTOML(`
[machines.rpi]
kind = "ssh"
target = "vieitesrpi"

[machines.second]
kind = "ssh"
target = "secondhost"
`)
	f.failSSHTarget("secondhost")

	stdout, stderr, code := f.run("ls")
	if code != 0 {
		t.Fatalf("ls exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	assertContains(t, stdout, "second unreachable")
}

func TestLSRemoteRecordTaggedAndIgnoresRemoteStateDir(t *testing.T) {
	f := newFixture(t)
	f.writeMachinesTOML(`
[machines.rpi]
kind = "ssh"
target = "vieitesrpi"
`)
	f.seedRecord("win-rpi-1.json", stateRecord{
		Window:    "win-rpi-1",
		Block:     "block-rpi-1",
		Name:      "subagent-build-widget",
		Stage:     "build",
		Item:      "widget",
		Caller:    "recado://local/manager",
		CWD:       f.repoDir,
		Host:      "rpi",
		BriefRead: true,
	})

	// Seed a decoy state dir in a simulated remote home; ls must ignore it.
	remoteState := filepath.Join(f.root, "remote-home", ".local", "state", "subagent", "windows")
	if err := os.MkdirAll(remoteState, 0o755); err != nil {
		t.Fatalf("mkdir remote state: %v", err)
	}
	if err := os.WriteFile(filepath.Join(remoteState, "win-host-1.json"), []byte(`{"version":1,"window":"win-host-1","block":"b","name":"subagent-build-onhost","host":"local"}`), 0o644); err != nil {
		t.Fatalf("write remote decoy: %v", err)
	}

	stdout, stderr, code := f.run("ls")
	if code != 0 {
		t.Fatalf("ls exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	assertContains(t, stdout, "subagent-build-widget")
	assertNotContains(t, stdout, "subagent-build-onhost")
	fields := strings.Fields(strings.TrimSpace(stdout))
	if len(fields) == 0 || fields[len(fields)-1] != "rpi" {
		t.Fatalf("expected remote-launch row tagged rpi at end, got:\n%s", stdout)
	}
}

func TestLSLocalRecordWithUnreachableHost(t *testing.T) {
	f := newFixture(t)
	f.writeMachinesTOML(`
[machines.rpi]
kind = "ssh"
target = "vieitesrpi"
`)
	f.failSSHTarget("vieitesrpi")
	f.seedRecord("win-1.json", stateRecord{
		Window:    "win-1",
		Block:     "block-1",
		Name:      "subagent-build-local",
		Stage:     "build",
		Item:      "localitem",
		Caller:    "recado://local/manager",
		CWD:       f.repoDir,
		Host:      "local",
		BriefRead: true,
	})

	stdout, stderr, code := f.run("ls")
	if code != 0 {
		t.Fatalf("ls exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	assertContains(t, stdout, "subagent-build-local")
	var hasExactUnreachable bool
	for _, line := range strings.Split(strings.TrimSuffix(stdout, "\n"), "\n") {
		if line == "rpi unreachable" {
			hasExactUnreachable = true
		}
	}
	if !hasExactUnreachable {
		t.Fatalf("expected exact 'rpi unreachable' line, got:\n%s", stdout)
	}
}

func TestLSRemoteRecordChecksHostRexLiveness(t *testing.T) {
	f := newFixture(t)
	f.writeMachinesTOML(`
[machines.rpi]
kind = "ssh"
target = "vieitesrpi"
`)
	f.seedRecord("win-1.json", stateRecord{
		Window:    "win-1",
		Block:     "block-rpi-1",
		Name:      "subagent-build-remote",
		Stage:     "build",
		Item:      "remoteitem",
		Caller:    "recado://local/manager",
		CWD:       f.repoDir,
		Host:      "rpi",
		BriefRead: true,
	})
	f.setRexWindows("rpi", []stubWindow{{Label: "subagent-build-remote", WindowID: "win-1"}})

	stdout, stderr, code := f.run("ls")
	if code != 0 {
		t.Fatalf("ls exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	assertContains(t, stdout, "subagent-build-remote")
	assertNotContains(t, stdout, "untracked")
	if strings.Count(stdout, "subagent-build-remote") != 1 {
		t.Fatalf("expected tracked remote window once, got:\n%s", stdout)
	}
	assertContains(t, f.readLog("rex.log"), "rpi block call -b block-rpi-1 process")

	f.setRexProcessBlock("block-rpi-1", `{"last_exit":0}`)
	stdout, stderr, code = f.run("ls")
	if code != 0 {
		t.Fatalf("ls (exited remote) exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	if strings.TrimSpace(stdout) != "" {
		t.Fatalf("expected empty output when remote Subagent exited, got:\n%s", stdout)
	}
}

func TestLSRemoteRecordKeptUntilHostReachable(t *testing.T) {
	f := newFixture(t)
	f.writeMachinesTOML(`
[machines.rpi]
kind = "ssh"
target = "vieitesrpi"
`)
	f.seedRecord("win-1.json", stateRecord{
		Window:    "win-1",
		Block:     "block-rpi-1",
		Name:      "subagent-build-remote",
		Stage:     "build",
		Item:      "remoteitem",
		Caller:    "recado://local/manager",
		CWD:       f.repoDir,
		Host:      "rpi",
		BriefRead: true,
	})
	f.failRexServer("rpi")
	f.failSSHTarget("vieitesrpi")

	stdout, stderr, code := f.run("ls")
	if code != 0 {
		t.Fatalf("ls exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	assertContains(t, stdout, "subagent-build-remote")
	assertContains(t, stdout, "rpi unreachable")
}

func TestLSUntrackedRemoteWindowNotMaskedByLocalSameID(t *testing.T) {
	f := newFixture(t)
	f.writeMachinesTOML(`
[machines.rpi]
kind = "ssh"
target = "vieitesrpi"
`)
	f.seedRecord("local-win-1.json", stateRecord{
		Window:    "win-1",
		Block:     "block-local-1",
		Name:      "subagent-build-local",
		Stage:     "build",
		Item:      "localitem",
		Caller:    "recado://local/manager",
		CWD:       f.repoDir,
		Host:      "local",
		BriefRead: true,
	})
	f.setRexWindows("rpi", []stubWindow{{Label: "subagent-remote-orphan", WindowID: "win-1"}})

	stdout, stderr, code := f.run("ls")
	if code != 0 {
		t.Fatalf("ls exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	assertContains(t, stdout, "subagent-build-local")
	assertContains(t, stdout, "subagent-remote-orphan")
	assertContains(t, stdout, "untracked  rpi")
}

func TestLSMachinesTOMLIgnoresNonSSHAndIncomplete(t *testing.T) {
	f := newFixture(t)
	f.writeMachinesTOML(`
# Comment
[other]
kind = "ssh"
target = "ignored-other"

[machines.local]
kind = "local"
target = "localhost"

[machines.incomplete]
kind = "ssh"

[machines.badflag]
kind = "ssh"
target = "-oProxyCommand=evil"

[machines.rpi]
kind = "ssh"
target = "vieitesrpi"
`)

	stdout, stderr, code := f.run("ls")
	if code != 0 {
		t.Fatalf("ls exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	assertContains(t, stdout, "badflag unreachable")
	assertNotContains(t, stdout, "local unreachable")
	assertNotContains(t, stdout, "incomplete unreachable")
	sshLog := f.readLog("ssh.log")
	assertContains(t, sshLog, "vieitesrpi")
	assertNotContains(t, sshLog, "ignored-other")
	assertNotContains(t, sshLog, "localhost")
	assertNotContains(t, sshLog, "-oProxyCommand=evil")
}
