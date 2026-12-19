package subagent_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var binaryPath string

func TestMain(m *testing.M) {
	tmpDir, err := os.MkdirTemp("", "subagent-test-bin-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create temp bin dir: %v\n", err)
		os.Exit(1)
	}
	bin := filepath.Join(tmpDir, "subagent")
	build := exec.Command("go", "build", "-o", bin, "./cmd/subagent")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build subagent: %v\n%s\n", err, out)
		os.RemoveAll(tmpDir)
		os.Exit(1)
	}
	binaryPath = bin
	code := m.Run()
	os.RemoveAll(tmpDir)
	os.Exit(code)
}

type fixture struct {
	t        *testing.T
	root     string
	home     string
	stateDir string
	tmpDir   string
	binDir   string
	repoDir  string
	env      map[string]string
}

type stateRecord struct {
	Version      int       `json:"version"`
	Window       string    `json:"window"`
	Block        string    `json:"block"`
	Name         string    `json:"name"`
	Stage        string    `json:"stage"`
	Axis         string    `json:"axis,omitempty"`
	Item         string    `json:"item"`
	Caller       string    `json:"caller"`
	CWD          string    `json:"cwd"`
	Host         string    `json:"host"`
	Report       string    `json:"report"`
	RemoteReport string    `json:"remote_report,omitempty"`
	LaunchTime   time.Time `json:"launch_time"`
	BriefRead    bool      `json:"brief_read"`
}

type stubWindow struct {
	Label    string `json:"label"`
	WindowID string `json:"window_id"`
}

func newFixture(t *testing.T) *fixture {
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

	initGitRepo(t, repoDir)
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
			"HOME":           home,
			"XDG_STATE_HOME": stateDir,
			"TMPDIR":         tmpDir,
			"FIXTURE_DIR":    root,
			"PATH":           binDir + string(os.PathListSeparator) + os.Getenv("PATH"),
		},
	}
}

func initGitRepo(t *testing.T, dir string) {
	t.Helper()
	gitInit := exec.Command("git", "-C", dir, "init", "-q")
	if out, err := gitInit.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	gitCommit := exec.Command(
		"git", "-C", dir,
		"-c", "user.email=subagent@test",
		"-c", "user.name=subagent",
		"commit", "-q", "--allow-empty", "-m", "fixture",
	)
	if out, err := gitCommit.CombinedOutput(); err != nil {
		t.Fatalf("git commit: %v\n%s", err, out)
	}
}

func installStubs(t *testing.T, binDir string) {
	t.Helper()

	rexStub := `#!/bin/sh
set -eu
server=local
while [ "$#" -gt 0 ]; do
    case "$1" in
        -S) server="$2"; shift 2 ;;
        --autostart=*) shift ;;
        *) break ;;
    esac
done
printf '%s %s\n' "$server" "$*" >> "$FIXTURE_DIR/rex.log"
if [ -f "$FIXTURE_DIR/rex-fail-$server" ]; then
    exit 1
fi
sub="${1:-}"
[ "$#" -gt 0 ] && shift
case "$sub" in
    ls)
        if [ -f "$FIXTURE_DIR/rex-sessions-$server" ]; then
            cat "$FIXTURE_DIR/rex-sessions-$server"
        else
            printf 'main\n'
        fi
        ;;
    window)
        if [ "${1:-}" = close ]; then
            if [ -f "$FIXTURE_DIR/rex-close-fail-$server" ]; then
                printf 'Error: window target "%s" not found\n' "${2:-}" >&2
                exit 3
            fi
            if [ -f "$FIXTURE_DIR/rex-close-refusal-$server" ]; then
                printf 'Error: Rex session not found; window still open\n' >&2
                exit 1
            fi
            if [ -f "$FIXTURE_DIR/rex-close-error-$server" ]; then
                printf 'Rex connection reset; window still open\n' >&2
                exit 1
            fi
            exit 0
        fi
        if [ -f "$FIXTURE_DIR/rex-windows-$server.json" ]; then
            cat "$FIXTURE_DIR/rex-windows-$server.json"
        else
            printf '{"windows":[]}\n'
        fi
        ;;
    block)
        block=""
        prev=""
        for arg in "$@"; do
            if [ "$prev" = "-b" ]; then
                block="$arg"
                break
            fi
            prev="$arg"
        done
        if [ -n "$block" ] && [ -f "$FIXTURE_DIR/rex-process-$block.json" ]; then
            cat "$FIXTURE_DIR/rex-process-$block.json"
        elif [ -f "$FIXTURE_DIR/rex-process-$server.json" ]; then
            cat "$FIXTURE_DIR/rex-process-$server.json"
        else
            printf '{"last_exit":null}\n'
        fi
        ;;
    *)
        exit 1
        ;;
esac
`
	sshStub := `#!/bin/sh
set -eu
has_n=0
target=""
while [ "$#" -gt 0 ]; do
    case "$1" in
        -n) has_n=1; shift ;;
        -o) shift 2 ;;
        -*) shift ;;
        *) target="$1"; shift; break ;;
    esac
done
if [ "$has_n" -eq 0 ] && [ "${1:-}" = "true" ]; then
    cat >/dev/null
fi
printf '%s %s\n' "$target" "$*" >> "$FIXTURE_DIR/ssh.log"
if [ -f "$FIXTURE_DIR/ssh-delay-$target" ]; then
    sleep "$(cat "$FIXTURE_DIR/ssh-delay-$target")"
fi
if [ -f "$FIXTURE_DIR/ssh-fail-$target" ]; then
    exit 1
fi
if [ "${1:-}" != "true" ] && [ -n "${SSH_STUB_REMOTE_BIN:-}" ]; then
    if [ -n "${SSH_STUB_HOME:-}" ]; then
        mkdir -p "$SSH_STUB_HOME"
        HOME="$SSH_STUB_HOME"
        export HOME
    fi
    PATH="$SSH_STUB_REMOTE_BIN:$PATH"
    export PATH
    exec /bin/sh -c "$*"
fi
exit 0
`
	writeExe(t, filepath.Join(binDir, "rex"), rexStub)
	writeExe(t, filepath.Join(binDir, "ssh"), sshStub)
}

func writeExe(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write stub %s: %v", path, err)
	}
}

func (f *fixture) setEnv(key, val string) {
	f.env[key] = val
}

func (f *fixture) unsetEnv(key string) {
	delete(f.env, key)
}

func (f *fixture) run(args ...string) (stdout, stderr string, exitCode int) {
	f.t.Helper()
	cmd := exec.Command(binaryPath, args...)
	cmd.Dir = f.repoDir
	cmd.Env = f.buildEnv()
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	exitCode = 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			exitCode = exitErr.ExitCode()
		} else {
			f.t.Fatalf("run %v: %v", args, err)
		}
	}
	return outBuf.String(), errBuf.String(), exitCode
}

func (f *fixture) buildEnv() []string {
	env := make([]string, 0, len(f.env))
	for k, v := range f.env {
		env = append(env, k+"="+v)
	}
	return env
}

func (f *fixture) windowsDir() string {
	xdg := f.env["XDG_STATE_HOME"]
	if filepath.IsAbs(xdg) {
		return filepath.Join(xdg, "subagent", "windows")
	}
	return filepath.Join(f.home, ".local", "state", "subagent", "windows")
}

func (f *fixture) seedRecord(fileName string, rec stateRecord) {
	f.t.Helper()
	if fileName == "" {
		sum := sha256.Sum256([]byte(rec.Window))
		fileName = hex.EncodeToString(sum[:]) + ".json"
	}
	if rec.Version == 0 {
		rec.Version = 1
	}
	if rec.Host == "" {
		rec.Host = "local"
	}
	if rec.LaunchTime.IsZero() {
		rec.LaunchTime = time.Now().UTC()
	}
	data, err := json.Marshal(rec)
	if err != nil {
		f.t.Fatalf("marshal record: %v", err)
	}
	f.seedRawStateFile(fileName, string(data)+"\n")
}

func (f *fixture) seedRawStateFile(fileName, content string) {
	f.t.Helper()
	dir := f.windowsDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatalf("mkdir state dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, fileName), []byte(content), 0o644); err != nil {
		f.t.Fatalf("write state file: %v", err)
	}
}

func (f *fixture) writeMachinesTOML(content string) {
	f.t.Helper()
	path := filepath.Join(f.home, ".config", "recado", "machines.toml")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatalf("mkdir recado config: %v", err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		f.t.Fatalf("write machines.toml: %v", err)
	}
}

func (f *fixture) setRexWindows(server string, windows []stubWindow) {
	f.t.Helper()
	payload := struct {
		Windows []stubWindow `json:"windows"`
	}{Windows: windows}
	data, err := json.Marshal(payload)
	if err != nil {
		f.t.Fatalf("marshal windows: %v", err)
	}
	path := filepath.Join(f.root, "rex-windows-"+server+".json")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		f.t.Fatalf("write rex windows: %v", err)
	}
}

func (f *fixture) setRexProcessServer(server, jsonBody string) {
	f.t.Helper()
	path := filepath.Join(f.root, "rex-process-"+server+".json")
	if err := os.WriteFile(path, []byte(jsonBody), 0o644); err != nil {
		f.t.Fatalf("write rex process: %v", err)
	}
}

func (f *fixture) setRexProcessBlock(block, jsonBody string) {
	f.t.Helper()
	path := filepath.Join(f.root, "rex-process-"+block+".json")
	if err := os.WriteFile(path, []byte(jsonBody), 0o644); err != nil {
		f.t.Fatalf("write rex block process: %v", err)
	}
}

func (f *fixture) failRexServer(server string) {
	f.t.Helper()
	path := filepath.Join(f.root, "rex-fail-"+server)
	if err := os.WriteFile(path, []byte("1"), 0o644); err != nil {
		f.t.Fatalf("write rex fail: %v", err)
	}
}

func (f *fixture) failSSHTarget(target string) {
	f.t.Helper()
	path := filepath.Join(f.root, "ssh-fail-"+target)
	if err := os.WriteFile(path, []byte("1"), 0o644); err != nil {
		f.t.Fatalf("write ssh fail: %v", err)
	}
}

func (f *fixture) delaySSHTarget(target, seconds string) {
	f.t.Helper()
	path := filepath.Join(f.root, "ssh-delay-"+target)
	if err := os.WriteFile(path, []byte(seconds), 0o644); err != nil {
		f.t.Fatalf("write ssh delay: %v", err)
	}
}

func (f *fixture) readLog(name string) string {
	f.t.Helper()
	data, err := os.ReadFile(filepath.Join(f.root, name))
	if err != nil {
		if os.IsNotExist(err) {
			return ""
		}
		f.t.Fatalf("read log %s: %v", name, err)
	}
	return string(data)
}

func assertContains(t *testing.T, got, want string) {
	t.Helper()
	if !strings.Contains(got, want) {
		t.Fatalf("expected output to contain %q, got:\n%s", want, got)
	}
}

func assertNotContains(t *testing.T, got, unwanted string) {
	t.Helper()
	if strings.Contains(got, unwanted) {
		t.Fatalf("expected output NOT to contain %q, got:\n%s", unwanted, got)
	}
}
