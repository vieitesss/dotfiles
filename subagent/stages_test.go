package subagent_test

import (
	"regexp"
	"strings"
	"testing"
)

func TestStages(t *testing.T) {
	f := newFixture(t)

	stdout, stderr, code := f.run("stages")
	if code != 0 {
		t.Fatalf("stages exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	if stderr != "" {
		t.Fatalf("unexpected stderr:\n%s", stderr)
	}

	rowPattern := regexp.MustCompile(`^(.+?)\s+harness (\S+)\s+model (\S+)\s+effort (\S+)\s+fallback (\S+)\s+skills (.+)$`)
	rows := map[string]struct {
		harness  string
		model    string
		effort   string
		fallback string
		skills   string
	}{}
	for _, line := range strings.Split(strings.TrimSuffix(stdout, "\n"), "\n") {
		m := rowPattern.FindStringSubmatch(line)
		if m == nil {
			t.Fatalf("unexpected stages row format: %q", line)
		}
		label := strings.TrimSpace(m[1])
		rows[label] = struct {
			harness  string
			model    string
			effort   string
			fallback string
			skills   string
		}{
			harness:  m[2],
			model:    m[3],
			effort:   m[4],
			fallback: m[5],
			skills:   m[6],
		}
	}

	knownHarnesses := map[string]bool{
		"pi": true, "agy": true, "claude": true, "opencode": true,
	}

	expected := []struct {
		label    string
		skills   string
		fallback string
	}{
		{"research", "research, why", "-"},
		{"build", "tdd, coding, principles", "-"},
		{"write", "writing-for-agents, unslop", "claude/claude-opus-5-5/medium"},
		{"refine", "zero-tech-debt, principles", "-"},
		{"review --axis spec", "review", "-"},
		{"review --axis quality", "review", "-"},
		{"review --axis break", "interrogate", "-"},
		{"retro", "retro, writing-for-agents", "claude/claude-opus-5-5/medium"},
	}

	if len(rows) != len(expected) {
		t.Fatalf("got %d stage rows, want %d\nstdout:\n%s", len(rows), len(expected), stdout)
	}

	for _, exp := range expected {
		row, ok := rows[exp.label]
		if !ok {
			t.Fatalf("missing stages row %q", exp.label)
		}
		if !knownHarnesses[row.harness] {
			t.Errorf("row %q has unknown harness %q", exp.label, row.harness)
		}
		if row.model == "" || row.effort == "" {
			t.Errorf("row %q lacks model (%q) or effort (%q)", exp.label, row.model, row.effort)
		}
		if row.skills != exp.skills {
			t.Errorf("row %q skills = %q, want %q", exp.label, row.skills, exp.skills)
		}
		if row.fallback != exp.fallback {
			t.Errorf("row %q fallback = %q, want %q", exp.label, row.fallback, exp.fallback)
		}
	}
}

func TestStagesRejectsExtraArgs(t *testing.T) {
	f := newFixture(t)

	_, stderr, code := f.run("stages", "extra")
	if code == 0 {
		t.Fatalf("expected non-zero exit code for stages with extra args")
	}
	assertContains(t, stderr, "[subagent] stages takes no arguments")
}

func TestHelpAndUnknownCommands(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		wantCode   int
		wantStdout string
		wantStderr string
	}{
		{
			name:       "help",
			args:       []string{"help"},
			wantCode:   0,
			wantStdout: "Usage:\n",
		},
		{
			name:       "short -h",
			args:       []string{"-h"},
			wantCode:   0,
			wantStdout: "Usage:\n",
		},
		{
			name:       "long --help",
			args:       []string{"--help"},
			wantCode:   0,
			wantStdout: "Usage:\n",
		},
		{
			name:       "empty args",
			args:       nil,
			wantCode:   2,
			wantStderr: "Usage:\n",
		},
		{
			name:       "unknown cap",
			args:       []string{"cap"},
			wantCode:   1,
			wantStderr: "unknown command: cap",
		},
		{
			name:       "unbuilt launch is unknown",
			args:       []string{"launch"},
			wantCode:   1,
			wantStderr: "unknown command: launch",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			stdout, stderr, code := f.run(tc.args...)
			if code != tc.wantCode {
				t.Fatalf("exit code = %d, want %d\nstdout:\n%s\nstderr:\n%s", code, tc.wantCode, stdout, stderr)
			}
			if tc.wantStdout != "" {
				assertContains(t, stdout, tc.wantStdout)
			}
			if tc.wantStderr != "" {
				assertContains(t, stderr, tc.wantStderr)
			}
		})
	}
}
