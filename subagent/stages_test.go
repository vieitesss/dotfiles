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
		label  string
		skills string
		role   string
	}{
		{"research", "research, why", "builder"},
		{"build", "tdd, coding, principles", "builder"},
		{"write", "writing-for-agents, unslop", "writer"},
		{"refine", "zero-tech-debt, principles", "critic"},
		{"review --axis spec", "review", "critic"},
		{"review --axis quality", "review", "critic"},
		{"review --axis break", "interrogate", "critic"},
		{"retro", "retro, writing-for-agents", "writer"},
	}

	if len(rows) != len(expected) {
		t.Fatalf("got %d stage rows, want %d\nstdout:\n%s", len(rows), len(expected), stdout)
	}

	type rowProfile struct {
		harness, model, effort, fallback string
	}
	roleProfiles := map[string]rowProfile{}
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
		if row.fallback != "-" {
			fb := parseModelProfile(t, row.fallback)
			if fb == nil || !knownHarnesses[fb.Harness] || fb.Model == "" || fb.Effort == "" {
				t.Errorf("row %q has invalid fallback %q", exp.label, row.fallback)
			}
		}
		if row.skills != exp.skills {
			t.Errorf("row %q skills = %q, want %q", exp.label, row.skills, exp.skills)
		}
		profile := rowProfile{harness: row.harness, model: row.model, effort: row.effort, fallback: row.fallback}
		if prev, ok := roleProfiles[exp.role]; ok {
			if prev != profile {
				t.Errorf("row %q profile = %+v, differs from role %s profile %+v", exp.label, profile, exp.role, prev)
			}
		} else {
			roleProfiles[exp.role] = profile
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
