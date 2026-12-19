package subagent_test

import (
	"os"
	"path/filepath"
	"testing"
)

func (f *fixture) setRexCloseMode(server, mode string) {
	f.t.Helper()
	for _, m := range []string{"fail", "refusal", "error"} {
		_ = os.Remove(filepath.Join(f.root, "rex-close-"+m+"-"+server))
	}
	if mode == "" {
		return
	}
	path := filepath.Join(f.root, "rex-close-"+mode+"-"+server)
	if err := os.WriteFile(path, []byte("1"), 0o644); err != nil {
		f.t.Fatalf("write rex close mode %s: %v", mode, err)
	}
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
	t.Run("requires exactly one argument", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.run("close")
		if code == 0 {
			t.Fatalf("expected non-zero exit for 0 args")
		}
		assertContains(t, stderr, "close needs exactly one WINDOW")

		_, stderr, code = f.run("close", "a", "b")
		if code == 0 {
			t.Fatalf("expected non-zero exit for 2 args")
		}
		assertContains(t, stderr, "close needs exactly one WINDOW")
	})

	t.Run("rejects unknown target and keeps records", func(t *testing.T) {
		f := newFixture(t)
		f.seedRecord("win-1.json", stateRecord{
			Window: "win-1",
			Block:  "block-1",
			Name:   "subagent-build-widget",
			Host:   "local",
		})
		_, stderr, code := f.run("close", "subagent-nonexistent")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "no Subagent or window named subagent-nonexistent")
		if len(f.stateFiles()) != 1 {
			t.Fatalf("expected win-1 record kept, got %v", f.stateFiles())
		}
		assertNotContains(t, f.readLog("rex.log"), "window close")
	})

	t.Run("rejects unknown host recado address", func(t *testing.T) {
		f := newFixture(t)
		f.seedRecord("win-1.json", stateRecord{Window: "win-1", Block: "b1", Name: "subagent-build-1234", Host: "local"})
		f.seedRecord("win-2.json", stateRecord{Window: "win-2", Block: "b2", Name: "subagent-other-5678", Host: "local"})

		_, stderr, code := f.run("close", "recado://other-machine/subagent-build-1234")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "no Subagent or window named recado://other-machine/subagent-build-1234")
		assertNotContains(t, f.readLog("rex.log"), "window close")
		if len(f.stateFiles()) != 2 {
			t.Fatalf("expected both records kept, got %v", f.stateFiles())
		}
	})

	t.Run("rejects empty target and trailing slash recado address", func(t *testing.T) {
		f := newFixture(t)
		f.seedRecord("win-1.json", stateRecord{Window: "win-1", Block: "b1", Name: "subagent-build-1234", Host: "local"})

		for _, target := range []string{"", "recado://local/subagent-build-1234/", "recado://local/", "recado://local"} {
			_, stderr, code := f.run("close", target)
			if code == 0 {
				t.Fatalf("expected non-zero exit for %q", target)
			}
			assertContains(t, stderr, "no Subagent or window named")
			assertNotContains(t, f.readLog("rex.log"), "window close")
			if len(f.stateFiles()) != 1 {
				t.Fatalf("expected record kept for %q, got %v", target, f.stateFiles())
			}
		}
	})

	t.Run("matches exact window id not state filename", func(t *testing.T) {
		f := newFixture(t)
		f.seedRecord("window_1.json", stateRecord{Window: "window:1", Block: "b1", Name: "subagent-build-1234", Host: "local"})
		f.seedRecord("win-2.json", stateRecord{Window: "win-2", Block: "b2", Name: "subagent-other-5678", Host: "local"})

		for _, target := range []string{"window_1", "window_1.json", "window/1"} {
			_, stderr, code := f.run("close", target)
			if code == 0 {
				t.Fatalf("expected non-zero exit for %q", target)
			}
			assertContains(t, stderr, "no Subagent or window named "+target)
			assertNotContains(t, f.readLog("rex.log"), "window close")
			if len(f.stateFiles()) != 2 {
				t.Fatalf("expected both records kept for %q, got %v", target, f.stateFiles())
			}
		}
	})

	t.Run("resolves recado://local/name and subagent name", func(t *testing.T) {
		f := newFixture(t)
		f.seedRecord("win-1.json", stateRecord{Window: "win-1", Block: "b1", Name: "subagent-build-widget", Host: "local"})

		stdout, stderr, code := f.run("close", "recado://local/subagent-build-widget")
		if code != 0 {
			t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
		}
		if stdout != "" {
			t.Fatalf("expected empty stdout, got %q", stdout)
		}
		assertContains(t, stderr, "closed window win-1")
		assertContains(t, f.readLog("rex.log"), "local window close win-1")
		if len(f.stateFiles()) != 0 {
			t.Fatalf("expected record removed, got %v", f.stateFiles())
		}
	})

	t.Run("non-local host exits non-zero with not built yet", func(t *testing.T) {
		f := newFixture(t)
		f.writeMachinesTOML("[machines.rpi]\nkind = \"ssh\"\ntarget = \"vieitesrpi\"\n")
		f.seedRecord("win-rpi.json", stateRecord{Window: "win-rpi", Block: "b-rpi", Name: "subagent-build-remote", Host: "rpi"})

		_, stderr, code := f.run("close", "recado://rpi/subagent-build-remote")
		if code == 0 {
			t.Fatalf("expected non-zero exit for remote host")
		}
		assertContains(t, stderr, "not built yet")
		assertNotContains(t, f.readLog("rex.log"), "window close")
		if len(f.stateFiles()) != 1 {
			t.Fatalf("expected remote record kept, got %v", f.stateFiles())
		}
	})

	t.Run("already gone window succeeds and drops record", func(t *testing.T) {
		f := newFixture(t)
		f.seedRecord("win-1.json", stateRecord{Window: "win-1", Block: "b1", Name: "subagent-build-widget", Host: "local"})
		f.setRexCloseMode("local", "fail")

		_, stderr, code := f.run("close", "win-1")
		if code != 0 {
			t.Fatalf("close exit=%d stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "already gone")
		if len(f.stateFiles()) != 0 {
			t.Fatalf("expected record removed, got %v", f.stateFiles())
		}
	})
}
