package subagent_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type placeFixture struct {
	*fixture
	remoteBinDir  string
	remoteHomeDir string
	placeRoot     string
}

func newPlaceFixture(t *testing.T) *placeFixture {
	t.Helper()
	f := newFixture(t)

	remoteBinDir := filepath.Join(f.root, "remote-bin")
	remoteHomeDir := filepath.Join(f.root, "remote-home")
	placeRoot := filepath.Join(f.root, "place-root")

	for _, dir := range []string{
		remoteBinDir,
		remoteHomeDir,
		filepath.Join(placeRoot, "proc"),
		filepath.Join(placeRoot, "sys", "class", "thermal", "thermal_zone0"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}

	pf := &placeFixture{
		fixture:       f,
		remoteBinDir:  remoteBinDir,
		remoteHomeDir: remoteHomeDir,
		placeRoot:     placeRoot,
	}

	f.setEnv("SSH_STUB_HOME", remoteHomeDir)
	f.setEnv("SSH_STUB_REMOTE_BIN", remoteBinDir)
	f.setEnv("SUBAGENT_PLACE_ROOT", placeRoot)

	f.writeMachinesTOML(`
[machines.rpi]
kind = "ssh"
target = "vieitesrpi"
`)

	// Default local stubs: Darwin 8 cores, load 0.40, 8 GB RAM (~88% free).
	f.setEnv("UNAME_STUB", "Darwin")
	f.setEnv("SYSCTL_NCPU", "8")
	f.setEnv("SYSCTL_LOAD1", "0.40")
	f.setEnv("SYSCTL_MEMSIZE", "8589934592")
	f.setEnv("VM_STAT_FREE", "200000")
	f.setEnv("VM_STAT_INACTIVE", "200000")
	f.setEnv("VM_STAT_SPECULATIVE", "58752")

	// Default remote stubs: Linux 4 cores, load 0.10, 6.5 GB avail of 8 GB, 47.0C.
	f.setEnv("NPROC_STUB", "4")
	pf.setLinuxProc("0.10", 6815744, "47000")

	writeExe(t, filepath.Join(f.binDir, "uname"), `#!/bin/sh
printf '%s\n' "${UNAME_STUB:-Darwin}"
`)
	writeExe(t, filepath.Join(f.binDir, "sysctl"), `#!/bin/sh
set -eu
[ "${1:-}" = -n ] || exit 1
case "${2:-}" in
    hw.ncpu) printf '%s\n' "${SYSCTL_NCPU:-8}" ;;
    vm.loadavg) printf '{ %s 1.00 1.00 }\n' "${SYSCTL_LOAD1:-0.40}" ;;
    hw.memsize) printf '%s\n' "${SYSCTL_MEMSIZE:-8589934592}" ;;
    *) exit 1 ;;
esac
`)
	writeExe(t, filepath.Join(f.binDir, "vm_stat"), `#!/bin/sh
set -eu
printf 'Mach Virtual Memory Statistics: (page size of %s bytes)\n' "${VM_STAT_PAGE_SIZE:-16384}"
printf 'Pages free:                               %s.\n' "${VM_STAT_FREE:-200000}"
printf 'Pages inactive:                           %s.\n' "${VM_STAT_INACTIVE:-200000}"
printf 'Pages speculative:                        %s.\n' "${VM_STAT_SPECULATIVE:-58752}"
printf 'Pages wired down:                         0.\n'
`)
	writeExe(t, filepath.Join(f.binDir, "ps"), `#!/bin/sh
set -eu
if [ "${1:-}" = -axo ]; then
    case "${2:-}" in
        *sess*) printf '%s\n' "${PS_STUB_TABLE_SESS:-}" ;;
        *) printf '%s\n' "${PS_STUB_TABLE:-}" ;;
    esac
    exit 0
fi
exec /bin/ps "$@"
`)
	// Bogus uptime/free: Linux probe must read /proc/loadavg and /proc/meminfo instead.
	writeExe(t, filepath.Join(f.binDir, "uptime"), `#!/bin/sh
printf ' 00:00:00 up 1 day,  1 user,  load average: 9.99, 9.99, 9.99\n'
`)
	writeExe(t, filepath.Join(f.binDir, "free"), `#!/bin/sh
printf '              total        used        free      shared  buff/cache   available\n'
printf 'Mem:             100           0         100           0           0           0\n'
`)

	writeExe(t, filepath.Join(remoteBinDir, "uname"), `#!/bin/sh
printf '%s\n' "${REMOTE_UNAME_STUB:-Linux}"
`)
	writeExe(t, filepath.Join(remoteBinDir, "nproc"), `#!/bin/sh
printf '%s\n' "${NPROC_STUB:-4}"
`)

	return pf
}

func (pf *placeFixture) setLinuxProc(load1 string, availKB int64, tempMC string) {
	pf.t.Helper()
	meminfo := fmt.Sprintf("MemTotal:       8388608 kB\nMemAvailable:   %d kB\n", availKB)
	if err := os.WriteFile(filepath.Join(pf.placeRoot, "proc", "meminfo"), []byte(meminfo), 0o644); err != nil {
		pf.t.Fatalf("write meminfo: %v", err)
	}
	loadavg := load1 + " 0.00 0.00 1/100 12345\n"
	if err := os.WriteFile(filepath.Join(pf.placeRoot, "proc", "loadavg"), []byte(loadavg), 0o644); err != nil {
		pf.t.Fatalf("write loadavg: %v", err)
	}
	tempPath := filepath.Join(pf.placeRoot, "sys", "class", "thermal", "thermal_zone0", "temp")
	if tempMC != "" {
		if err := os.WriteFile(tempPath, []byte(tempMC+"\n"), 0o644); err != nil {
			pf.t.Fatalf("write temp: %v", err)
		}
	} else {
		_ = os.Remove(tempPath)
	}
}

func (pf *placeFixture) seedOpenRecord(window, block, host string, launchTime time.Time, childPID int) {
	pf.t.Helper()
	pf.seedRecord("", stateRecord{
		Window:     window,
		Block:      block,
		Name:       "subagent-" + window,
		Stage:      "build",
		Item:       "widget",
		Caller:     "recado://local/manager",
		CWD:        pf.repoDir,
		Host:       host,
		Report:     filepath.Join(pf.tmpDir, "report.md"),
		LaunchTime: launchTime,
		BriefRead:  true,
	})
	if childPID > 0 {
		pf.setRexProcessBlock(block, fmt.Sprintf(`{"last_exit":null,"child":{"pid":%d}}`, childPID))
	}
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) == 0 {
		return ""
	}
	return lines[len(lines)-1]
}

func hostLine(s, host string) string {
	for _, line := range strings.Split(s, "\n") {
		if strings.HasPrefix(line, host+" ") {
			return line
		}
	}
	return ""
}

func TestPlaceHelpAndExtraArgs(t *testing.T) {
	pf := newPlaceFixture(t)

	stdout, _, code := pf.run("help")
	if code != 0 {
		t.Fatalf("help exit code = %d, want 0", code)
	}
	assertContains(t, stdout, "subagent place")

	_, stderr, code := pf.run("place", "extra")
	if code != 1 {
		t.Fatalf("place extra exit code = %d, want 1; stderr:\n%s", code, stderr)
	}
	assertContains(t, stderr, "[subagent] place takes no arguments")

	// There is no --probe subcommand.
	_, stderr, code = pf.run("--probe")
	if code != 1 {
		t.Fatalf("--probe exit code = %d, want 1; stderr:\n%s", code, stderr)
	}
	assertContains(t, stderr, "[subagent] unknown command: --probe")
}

func TestPlaceMissingRexAndRexBinDir(t *testing.T) {
	pf := newPlaceFixture(t)
	// Avoid /bin and /usr/bin on PATH (on Debian usrmerge /bin -> /usr/bin can expose a real rex).
	safeBin := filepath.Join(pf.root, "safe-bin")
	if err := os.MkdirAll(safeBin, 0o755); err != nil {
		t.Fatalf("mkdir safe-bin: %v", err)
	}
	for _, tool := range []string{"sh", "cat"} {
		if target, err := exec.LookPath(tool); err == nil {
			if err := os.Symlink(target, filepath.Join(safeBin, tool)); err != nil {
				t.Fatalf("symlink %s: %v", tool, err)
			}
		}
	}
	pf.setEnv("PATH", pf.binDir+string(os.PathListSeparator)+safeBin)
	pf.unsetEnv("REX_BIN_DIR")

	altDir := filepath.Join(pf.root, "alt-rex")
	if err := os.MkdirAll(altDir, 0o755); err != nil {
		t.Fatalf("mkdir alt-rex: %v", err)
	}
	if err := os.Rename(filepath.Join(pf.binDir, "rex"), filepath.Join(altDir, "rex")); err != nil {
		t.Fatalf("move rex: %v", err)
	}

	_, stderr, code := pf.run("place")
	if code != 1 {
		t.Fatalf("missing rex exit code = %d, want 1; stderr:\n%s", code, stderr)
	}
	assertContains(t, stderr, "[subagent] rex not found on PATH or in REX_BIN_DIR")

	pf.setEnv("REX_BIN_DIR", altDir)
	pf.seedOpenRecord("win-local", "b-local", "local", time.Now().Add(-10*time.Minute), 100)
	pf.setEnv("PS_STUB_TABLE", "100 1 100 122880")
	stdout, stderr, code := pf.run("place")
	if code != 0 {
		t.Fatalf("place with REX_BIN_DIR exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	assertContains(t, stdout, "local: preferred count (open 1 < 5), local first")
	if got := strings.Count(pf.readLog("rex.log"), "local block call -b b-local process"); got != 1 {
		t.Fatalf("rex process call count = %d, want 1; log:\n%s", got, pf.readLog("rex.log"))
	}
}

func TestPlaceLoadRuleAndRecentLaunchCharge(t *testing.T) {
	oldTime := time.Now().Add(-10 * time.Minute)
	recentTime := time.Now().Add(-10 * time.Second)
	futureTime := time.Now().Add(30 * time.Second)

	t.Run("old launch not charged", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.failSSHTarget("vieitesrpi")
		pf.setEnv("SYSCTL_LOAD1", "5.2")
		pf.seedOpenRecord("win-local", "b-local", "local", oldTime, 100)
		pf.setEnv("PS_STUB_TABLE", "100 1 100 122880")

		stdout, stderr, code := pf.run("place")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		if !strings.HasPrefix(lastLine(stdout), "local:") {
			t.Fatalf("expected local chosen, got:\n%s", stdout)
		}
		assertContains(t, hostLine(stdout, "local"), "load=5.2/8")
		assertContains(t, hostLine(stdout, "local"), "open=1")
	})

	t.Run("launch between 2 and 4 minutes old not charged", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.failSSHTarget("vieitesrpi")
		pf.setEnv("SYSCTL_LOAD1", "5.2")
		pf.seedOpenRecord("win-local", "b-local", "local", time.Now().Add(-3*time.Minute), 100)
		pf.setEnv("PS_STUB_TABLE", "100 1 100 122880")

		stdout, stderr, code := pf.run("place")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		if !strings.HasPrefix(lastLine(stdout), "local:") {
			t.Fatalf("expected local chosen, got:\n%s", stdout)
		}
	})

	t.Run("recent launch gets +1 charge and fails", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.failSSHTarget("vieitesrpi")
		pf.setEnv("SYSCTL_LOAD1", "5.2")
		pf.seedOpenRecord("win-local", "b-local", "local", recentTime, 100)
		pf.setEnv("PS_STUB_TABLE", "100 1 100 122880")

		stdout, _, code := pf.run("place")
		if code == 0 {
			t.Fatalf("expected non-zero exit code; stdout:\n%s", stdout)
		}
		assertContains(t, hostLine(stdout, "local"), "load=5.2/8")
		assertContains(t, lastLine(stdout), "wait:")
		assertContains(t, lastLine(stdout), "load 0.775 > 0.75")
	})

	t.Run("exact 0.75 boundary passes", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.failSSHTarget("vieitesrpi")
		pf.setEnv("SYSCTL_LOAD1", "5.0")
		pf.seedOpenRecord("win-local", "b-local", "local", recentTime, 100)
		pf.setEnv("PS_STUB_TABLE", "100 1 100 122880")

		stdout, stderr, code := pf.run("place")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		if !strings.HasPrefix(lastLine(stdout), "local:") {
			t.Fatalf("expected local chosen, got:\n%s", stdout)
		}
	})

	t.Run("exited recent launch still charges load1", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.failSSHTarget("vieitesrpi")
		pf.setEnv("SYSCTL_LOAD1", "5.2")
		pf.seedRecord("", stateRecord{
			Window:     "win-exited",
			Block:      "b-exited",
			Name:       "subagent-exited",
			Stage:      "build",
			Item:       "widget",
			Caller:     "recado://local/manager",
			CWD:        pf.repoDir,
			Host:       "local",
			LaunchTime: recentTime,
			BriefRead:  true,
		})
		pf.setRexProcessBlock("b-exited", `{"last_exit":0}`)

		stdout, _, code := pf.run("place")
		if code == 0 {
			t.Fatalf("expected non-zero exit code; stdout:\n%s", stdout)
		}
		assertContains(t, hostLine(stdout, "local"), "open=0")
		assertContains(t, lastLine(stdout), "load 0.775 > 0.75")
	})

	t.Run("future launch time not charged", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.failSSHTarget("vieitesrpi")
		pf.setEnv("SYSCTL_LOAD1", "5.2")
		pf.seedOpenRecord("win-local", "b-local", "local", futureTime, 100)
		pf.setEnv("PS_STUB_TABLE", "100 1 100 122880")

		stdout, stderr, code := pf.run("place")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		if !strings.HasPrefix(lastLine(stdout), "local:") {
			t.Fatalf("expected local chosen, got:\n%s", stdout)
		}
	})
}

func TestPlaceLocalProbeReceivesBlockIDsAndCountsRSS(t *testing.T) {
	pf := newPlaceFixture(t)
	pf.failSSHTarget("vieitesrpi")
	pf.setEnv("SYSCTL_LOAD1", "0.40")
	pf.setEnv("VM_STAT_FREE", "200000")
	pf.setEnv("VM_STAT_INACTIVE", "0")
	pf.setEnv("VM_STAT_SPECULATIVE", "0")
	pf.seedOpenRecord("win-local", "b-local", "local", time.Now().Add(-10*time.Minute), 100)
	pf.setEnv("PS_STUB_TABLE", "100 1 100 900000")

	stdout, stderr, code := pf.run("place")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	if !strings.HasPrefix(lastLine(stdout), "local:") {
		t.Fatalf("expected local chosen, got:\n%s", stdout)
	}
	if got := strings.Count(pf.readLog("rex.log"), "local block call -b b-local process"); got != 1 {
		t.Fatalf("rex process call count = %d, want 1; log:\n%s", got, pf.readLog("rex.log"))
	}

	// With RSS = 0 (missing child pid), unspent 1 GB + 1 GB new > 1.925 GB left -> waits.
	pf.setRexProcessBlock("b-local", `{"last_exit":null}`)
	stdout, _, code = pf.run("place")
	if code == 0 {
		t.Fatalf("expected wait when RSS is not subtracted; stdout:\n%s", stdout)
	}
	assertContains(t, lastLine(stdout), "memory 1.9 GB left < 2.0 GB needed")
}

func TestPlaceMemoryRuleRpiExamples(t *testing.T) {
	oldTime := time.Now().Add(-10 * time.Minute)

	t.Run("4 open 2 mid-gate 6.5GB places rpi", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.setEnv("SYSCTL_LOAD1", "7.0")
		pf.seedOpenRecord("win-r1", "b-idle1", "rpi", oldTime, 200)
		pf.seedOpenRecord("win-r2", "b-idle2", "rpi", oldTime, 202)
		pf.seedOpenRecord("win-r3", "b-mid1", "rpi", oldTime, 100)
		pf.seedOpenRecord("win-r4", "b-mid2", "rpi", oldTime, 102)
		pf.setEnv("PS_STUB_TABLE_SESS", strings.Join([]string{
			"100 1 100 100 122880",
			"101 100 100 100 691200",
			"102 1 102 102 122880",
			"103 102 102 102 691200",
			"200 1 200 200 122880",
			"202 1 202 202 122880",
		}, "\n"))

		stdout, stderr, code := pf.run("place")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		if !strings.HasPrefix(lastLine(stdout), "rpi:") {
			t.Fatalf("expected rpi chosen, got:\n%s", stdout)
		}
		rpiRow := hostLine(stdout, "rpi")
		assertContains(t, rpiRow, "load=0.10/4")
		assertContains(t, rpiRow, "open=4")
		assertContains(t, rpiRow, "temp=47.0C")
	})

	t.Run("5 idle 6.5GB waits", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.setEnv("SYSCTL_LOAD1", "7.0")
		var psRows []string
		for n := 1; n <= 5; n++ {
			pid := 100 + n*2
			pf.seedOpenRecord(fmt.Sprintf("win-r%d", n), fmt.Sprintf("b-idle%d", n), "rpi", oldTime, pid)
			psRows = append(psRows, fmt.Sprintf("%d 1 %d %d 122880", pid, pid, pid))
		}
		pf.setEnv("PS_STUB_TABLE_SESS", strings.Join(psRows, "\n"))

		stdout, _, code := pf.run("place")
		if code == 0 {
			t.Fatalf("expected non-zero exit code; stdout:\n%s", stdout)
		}
		assertContains(t, hostLine(stdout, "rpi"), "open=5")
		assertContains(t, lastLine(stdout), "wait:")
		assertContains(t, lastLine(stdout), "memory")
	})
}

func TestPlaceMemoryExactBoundaryAccepted(t *testing.T) {
	pf := newPlaceFixture(t)
	pf.failSSHTarget("vieitesrpi")
	// 10 GiB total (10485760 KiB): 15% reserve is 1572864 KiB; 1048576 KiB budget -> 2621440 KiB = 163840 16 KiB pages.
	pf.setEnv("SYSCTL_MEMSIZE", "10737418240")
	pf.setEnv("VM_STAT_PAGE_SIZE", "16384")
	pf.setEnv("VM_STAT_FREE", "163840")
	pf.setEnv("VM_STAT_INACTIVE", "0")
	pf.setEnv("VM_STAT_SPECULATIVE", "0")

	stdout, stderr, code := pf.run("place")
	if code != 0 {
		t.Fatalf("expected exact memory boundary to pass, got code %d; stdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.HasPrefix(lastLine(stdout), "local:") {
		t.Fatalf("expected local chosen, got:\n%s", stdout)
	}
}

func TestPlaceDarwinProbeForcesCLocale(t *testing.T) {
	pf := newPlaceFixture(t)
	pf.failSSHTarget("vieitesrpi")
	pf.setEnv("LC_ALL", "es_ES.UTF-8")
	writeExe(t, filepath.Join(pf.binDir, "sysctl"), `#!/bin/sh
set -eu
[ "${1:-}" = -n ] || exit 1
case "${2:-}" in
    hw.ncpu) printf '%s\n' "${SYSCTL_NCPU:-8}" ;;
    vm.loadavg)
        if [ "${LC_ALL:-}" = "C" ]; then
            printf '{ 0.40 1.00 1.00 }\n'
        else
            printf '{ 0,40 1,00 1,00 }\n'
        fi
        ;;
    hw.memsize) printf '%s\n' "${SYSCTL_MEMSIZE:-8589934592}" ;;
    *) exit 1 ;;
esac
`)

	stdout, stderr, code := pf.run("place")
	if code != 0 {
		t.Fatalf("expected local reachable under LC_ALL=es_ES.UTF-8, got code %d; stdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	localRow := hostLine(stdout, "local")
	assertContains(t, localRow, "load=0.40/8")
	assertContains(t, localRow, "reachable")
	if !strings.HasPrefix(lastLine(stdout), "local:") {
		t.Fatalf("expected local chosen, got:\n%s", stdout)
	}
}

func TestPlaceTemperatureCutoff(t *testing.T) {
	t.Run("74.9C passes", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.setEnv("SYSCTL_LOAD1", "7.0")
		pf.setLinuxProc("0.10", 6815744, "74900")

		stdout, stderr, code := pf.run("place")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		assertContains(t, hostLine(stdout, "rpi"), "temp=74.9C")
		if !strings.HasPrefix(lastLine(stdout), "rpi:") {
			t.Fatalf("expected rpi chosen, got:\n%s", stdout)
		}
	})

	t.Run("75.0C waits", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.setEnv("SYSCTL_LOAD1", "7.0")
		pf.setLinuxProc("0.10", 6815744, "75000")

		stdout, _, code := pf.run("place")
		if code == 0 {
			t.Fatalf("expected non-zero exit code; stdout:\n%s", stdout)
		}
		assertContains(t, hostLine(stdout, "rpi"), "temp=75.0C")
		assertContains(t, lastLine(stdout), "wait:")
		assertContains(t, lastLine(stdout), "temperature 75.0C >= 75C")
	})

	t.Run("missing thermal file shows dash and passes", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.setEnv("SYSCTL_LOAD1", "7.0")
		pf.setLinuxProc("0.10", 6815744, "")

		stdout, stderr, code := pf.run("place")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		assertContains(t, hostLine(stdout, "rpi"), "temp=-")
		if !strings.HasPrefix(lastLine(stdout), "rpi:") {
			t.Fatalf("expected rpi chosen, got:\n%s", stdout)
		}
	})
}

func TestPlacePreferredCountAndTieBreaking(t *testing.T) {
	oldTime := time.Now().Add(-10 * time.Minute)

	t.Run("both preferred: local wins despite higher load", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.setEnv("SYSCTL_LOAD1", "4.0")
		pf.setLinuxProc("0.10", 6815744, "47000")

		stdout, stderr, code := pf.run("place")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		assertContains(t, hostLine(stdout, "rpi"), "reachable")
		if !strings.HasPrefix(lastLine(stdout), "local:") {
			t.Fatalf("expected local chosen, got:\n%s", stdout)
		}
	})

	t.Run("local over preferred count lets preferred rpi win", func(t *testing.T) {
		pf := newPlaceFixture(t)
		var psRows []string
		for n := 1; n <= 5; n++ {
			pid := 100 + n*2
			pf.seedOpenRecord(fmt.Sprintf("win-l%d", n), fmt.Sprintf("b-l%d", n), "local", oldTime, pid)
			psRows = append(psRows, fmt.Sprintf("%d 1 %d 122880", pid, pid))
		}
		pf.setEnv("PS_STUB_TABLE", strings.Join(psRows, "\n"))

		stdout, stderr, code := pf.run("place")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		assertContains(t, hostLine(stdout, "local"), "open=5")
		assertContains(t, hostLine(stdout, "rpi"), "open=0")
		if !strings.HasPrefix(lastLine(stdout), "rpi:") {
			t.Fatalf("expected rpi chosen, got:\n%s", stdout)
		}
		assertContains(t, lastLine(stdout), "preferred count (open 0 < 2), lowest load per core 0.025000")
	})

	t.Run("both over preferred count: local wins again", func(t *testing.T) {
		pf := newPlaceFixture(t)
		var localPS, remotePS []string
		for n := 1; n <= 5; n++ {
			pid := 100 + n*2
			pf.seedOpenRecord(fmt.Sprintf("win-l%d", n), fmt.Sprintf("b-l%d", n), "local", oldTime, pid)
			localPS = append(localPS, fmt.Sprintf("%d 1 %d 122880", pid, pid))
		}
		for n := 1; n <= 2; n++ {
			pid := 200 + n*2
			pf.seedOpenRecord(fmt.Sprintf("win-r%d", n), fmt.Sprintf("b-r%d", n), "rpi", oldTime, pid)
			remotePS = append(remotePS, fmt.Sprintf("%d 1 %d %d 122880", pid, pid, pid))
		}
		pf.setEnv("PS_STUB_TABLE", strings.Join(localPS, "\n"))
		pf.setEnv("PS_STUB_TABLE_SESS", strings.Join(remotePS, "\n"))

		stdout, stderr, code := pf.run("place")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		if !strings.HasPrefix(lastLine(stdout), "local:") {
			t.Fatalf("expected local chosen, got:\n%s", stdout)
		}
		assertContains(t, lastLine(stdout), "over preferred count (open 5 >= 5), local first")
	})

	t.Run("remotes break ties by lowest load per core then name", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.setEnv("SYSCTL_LOAD1", "7.0")
		pf.writeMachinesTOML(`
[machines.zeta]
kind = "ssh"
target = "zeta-host"

[machines.alpha]
kind = "ssh"
target = "alpha-host"
`)
		stdout, stderr, code := pf.run("place")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		if !strings.HasPrefix(lastLine(stdout), "alpha:") {
			t.Fatalf("expected alpha (lexicographical tie-break) chosen, got:\n%s", stdout)
		}
	})
}

func TestPlaceUnreachableHostAndUnknownRecords(t *testing.T) {
	oldTime := time.Now().Add(-10 * time.Minute)

	t.Run("unreachable rpi with overloaded local waits", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.setEnv("SYSCTL_LOAD1", "7.0")
		pf.failSSHTarget("vieitesrpi")

		stdout, _, code := pf.run("place")
		if code == 0 {
			t.Fatalf("expected non-zero exit code; stdout:\n%s", stdout)
		}
		assertContains(t, hostLine(stdout, "rpi"), "load=-/- mem=-% temp=- open=0 unreachable")
		assertContains(t, lastLine(stdout), "wait:")
		assertContains(t, lastLine(stdout), "rpi: unreachable")
	})

	t.Run("unreachable rpi with healthy local picks local", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.setEnv("SYSCTL_LOAD1", "0.40")
		pf.failSSHTarget("vieitesrpi")

		stdout, stderr, code := pf.run("place")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		assertContains(t, hostLine(stdout, "rpi"), "unreachable")
		if !strings.HasPrefix(lastLine(stdout), "local:") {
			t.Fatalf("expected local chosen, got:\n%s", stdout)
		}
	})

	t.Run("remote StatusUnknown counts open only when host unreachable", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.seedOpenRecord("win-r1", "b-r1", "rpi", oldTime, 0)
		pf.failRexServer("rpi")
		pf.failSSHTarget("vieitesrpi")

		stdout, stderr, code := pf.run("place")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		assertContains(t, hostLine(stdout, "rpi"), "open=1 unreachable")

		// Now make rpi SSH reachable while rex block call fails (StatusUnknown): open drops to 0.
		_ = os.Remove(filepath.Join(pf.root, "ssh-fail-vieitesrpi"))
		stdout, stderr, code = pf.run("place")
		if code != 0 {
			t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
		}
		assertContains(t, hostLine(stdout, "rpi"), "open=0 reachable")
	})
}

func TestPlaceLinuxLocalProbeIgnoresUptimeAndFree(t *testing.T) {
	pf := newPlaceFixture(t)
	pf.failSSHTarget("vieitesrpi")
	pf.setEnv("UNAME_STUB", "Linux")
	pf.setEnv("NPROC_STUB", "4")
	// Put nproc in binDir too for local Linux probe.
	writeExe(t, filepath.Join(pf.binDir, "nproc"), `#!/bin/sh
printf '%s\n' "${NPROC_STUB:-4}"
`)
	pf.setLinuxProc("0.25", 6291456, "52300")

	stdout, stderr, code := pf.run("place")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	localRow := hostLine(stdout, "local")
	assertContains(t, localRow, "load=0.25/4")
	assertContains(t, localRow, "mem=75%")
	assertContains(t, localRow, "temp=52.3C")
	assertNotContains(t, localRow, "9.99")
	if !strings.HasPrefix(lastLine(stdout), "local:") {
		t.Fatalf("expected local chosen, got:\n%s", stdout)
	}
}

func TestPlaceProcessTreeAndAncestorExclusion(t *testing.T) {
	pf := newPlaceFixture(t)
	pf.setEnv("SYSCTL_LOAD1", "7.0")
	// 2600000 - 15% of 8388608 (1258291.2) = 1341708.8 kB left.
	// With full 900000 kB RSS -> needed = 1048576 + 148576 = 1197152 kB <= 1341708.8 kB -> passes.
	// Missing any 200000 kB peer -> RSS <= 700000 kB -> needed >= 1397152 kB > 1341708.8 kB -> fails.
	pf.setLinuxProc("0.10", 2600000, "45000")
	pf.seedOpenRecord("win-r1", "b-r1", "rpi", time.Now().Add(-10*time.Minute), 100)

	// $PPID is the probe shell; 556 shares its process group and session (555).
	writeExe(t, filepath.Join(pf.binDir, "ps"), `#!/bin/sh
set -eu
if [ "${1:-}" = -axo ]; then
    case "${2:-}" in
        *sess*)
            cat <<EOF
$PPID 1 555 555 10000
556 1 555 555 500000
100 1 100 100 100000
101 100 101 100 200000
102 101 102 100 200000
103 1 100 999 200000
104 1 999 100 200000
200 1 200 200 500000
EOF
            ;;
        *)
            printf '%s\n' "${PS_STUB_TABLE:-}"
            ;;
    esac
    exit 0
fi
exec /bin/ps "$@"
`)

	stdout, stderr, code := pf.run("place")
	if code != 0 {
		t.Fatalf("expected tree (descendants + pgid + session peers) to pass, got code %d; stdout:\n%s\nstderr:\n%s", code, stdout, stderr)
	}
	if !strings.HasPrefix(lastLine(stdout), "rpi:") {
		t.Fatalf("expected rpi chosen, got:\n%s", stdout)
	}

	// Now prove ancestor's pgid/sess is NEVER pulled in:
	// Set root 100 to pgid=555, sess=555 (same as $PPID) and small RSS=100000,
	// while sibling 556 has pgid=555, sess=555, RSS=900000.
	// If ancestor group 555 were NOT blocked, 556 would push RSS to 1000000 and pass;
	// because 555 IS blocked, only root 100 (100000) counts -> needs 1997152 > 1341708 -> waits!
	writeExe(t, filepath.Join(pf.binDir, "ps"), `#!/bin/sh
set -eu
if [ "${1:-}" = -axo ]; then
    case "${2:-}" in
        *sess*)
            cat <<EOF
$PPID 1 555 555 10000
556 1 555 555 900000
100 1 555 555 100000
EOF
            ;;
        *)
            printf '%s\n' "${PS_STUB_TABLE:-}"
            ;;
    esac
    exit 0
fi
exec /bin/ps "$@"
`)
	stdout, _, code = pf.run("place")
	if code == 0 {
		t.Fatalf("expected ancestor pgid/sess 555 to be blocked so 556 is not counted; stdout:\n%s", stdout)
	}
	assertContains(t, lastLine(stdout), "memory")

	// Also verify malformed child.pid JSON values don't crash and fall back to 0 RSS.
	for _, badJSON := range []string{
		`{"last_exit":null,"child":{"pid":null}}`,
		`{"last_exit":null,"child":{"pid":"100"}}`,
		`{"last_exit":null,"child":{"pid":true}}`,
		`{"last_exit":null,"child":{"pid":0}}`,
	} {
		pf.setRexProcessBlock("b-r1", badJSON)
		stdout, _, code = pf.run("place")
		if code == 0 {
			t.Fatalf("expected wait for bad rex json %s; stdout:\n%s", badJSON, stdout)
		}
		assertContains(t, lastLine(stdout), "memory")
	}

	// Malformed JSON from rex means StatusUnknown -> not open when host is reachable.
	pf.setRexProcessBlock("b-r1", `{not json`)
	stdout, stderr, code = pf.run("place")
	if code != 0 {
		t.Fatalf("expected reachable host with malformed rex JSON to drop open count; stdout:\n%s\nstderr:\n%s", stdout, stderr)
	}
	assertContains(t, hostLine(stdout, "rpi"), "open=0")
}

func TestPlaceConcurrentProbesAndOrdering(t *testing.T) {
	pf := newPlaceFixture(t)
	pf.writeMachinesTOML(`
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
	pf.failSSHTarget("beta-host")

	// Wrap ssh to enforce a rendezvous between alpha-host and gamma-host:
	// if probes ran sequentially, the first host would time out waiting for the second.
	origSSH := filepath.Join(pf.binDir, "ssh.orig")
	if err := os.Rename(filepath.Join(pf.binDir, "ssh"), origSSH); err != nil {
		t.Fatalf("rename ssh: %v", err)
	}
	writeExe(t, filepath.Join(pf.binDir, "ssh"), `#!/bin/sh
set -eu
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
if [ "$target" = "alpha-host" ] || [ "$target" = "gamma-host" ]; then
    : > "$FIXTURE_DIR/$target.started"
    peer="alpha-host"
    [ "$target" = "alpha-host" ] && peer="gamma-host"
    i=0
    while [ ! -f "$FIXTURE_DIR/$peer.started" ]; do
        i=$((i + 1))
        if [ "$i" -ge 200 ]; then
            printf 'timed out waiting for concurrent peer %s\n' "$peer" >&2
            exit 1
        fi
        sleep 0.01
    done
fi
exec "`+origSSH+`" "$@"
`)

	stdout, stderr, code := pf.run("place")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
	}

	localIdx := strings.Index(stdout, "local ")
	alphaIdx := strings.Index(stdout, "alpha ")
	betaIdx := strings.Index(stdout, "beta ")
	gammaIdx := strings.Index(stdout, "gamma ")
	if localIdx < 0 || alphaIdx < 0 || betaIdx < 0 || gammaIdx < 0 {
		t.Fatalf("missing host lines in stdout:\n%s", stdout)
	}
	if !(localIdx < alphaIdx && alphaIdx < betaIdx && betaIdx < gammaIdx) {
		t.Fatalf("expected local then machines.toml order, got:\n%s", stdout)
	}
	assertContains(t, hostLine(stdout, "alpha"), "reachable")
	assertContains(t, hostLine(stdout, "beta"), "unreachable")
	assertContains(t, hostLine(stdout, "gamma"), "reachable")
}

func TestPlaceIgnoresLegacyRecordsAndNonSSHMachines(t *testing.T) {
	pf := newPlaceFixture(t)
	pf.seedRawStateFile("bad.json", "{not valid json")
	pf.seedRawStateFile("wrong-version.json", `{"version":99,"window":"win-v99","block":"b99","name":"subagent-v99"}`)
	pf.writeMachinesTOML(`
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

	stdout, stderr, code := pf.run("place")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	assertContains(t, hostLine(stdout, "local"), "open=0")
	assertContains(t, hostLine(stdout, "badflag"), "unreachable")
	assertContains(t, hostLine(stdout, "rpi"), "reachable")
	if hostLine(stdout, "incomplete") != "" {
		t.Fatalf("incomplete host should be ignored, got:\n%s", stdout)
	}
	if hostLine(stdout, "other") != "" {
		t.Fatalf("[other] section should be ignored, got:\n%s", stdout)
	}
	sshLog := pf.readLog("ssh.log")
	assertContains(t, sshLog, "vieitesrpi")
	assertNotContains(t, sshLog, "ignored-other")
	assertNotContains(t, sshLog, "localhost")
	assertNotContains(t, sshLog, "-oProxyCommand=evil")
}
