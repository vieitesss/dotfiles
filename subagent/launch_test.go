package subagent_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type launchResponse struct {
	Name     string `json:"name"`
	Window   string `json:"window"`
	Block    string `json:"block"`
	Report   string `json:"report"`
	Fallback *struct {
		From   string `json:"from"`
		To     string `json:"to"`
		Reason string `json:"reason"`
	} `json:"fallback,omitempty"`
}

func parseLaunchJSON(t *testing.T, stdout string) launchResponse {
	t.Helper()
	var resp launchResponse
	if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
		t.Fatalf("unmarshal launch JSON %q: %v", stdout, err)
	}
	return resp
}

func TestLaunchBuildStageBasic(t *testing.T) {
	f := newFixture(t)

	stdout, stderr, code := f.runWithStdin("Add the widget.\n",
		"launch", "--host", "local", "--stage", "build", "--item", "widget")
	if code != 0 {
		t.Fatalf("launch exit code = %d, want 0; stderr:\n%s", code, stderr)
	}

	resp := parseLaunchJSON(t, stdout)
	if !strings.HasPrefix(resp.Name, "subagent-build-") {
		t.Errorf("name = %q, want prefix subagent-build-", resp.Name)
	}
	if resp.Window != "win-1" || resp.Block != "blk-1" {
		t.Errorf("window/block = %q/%q, want win-1/blk-1", resp.Window, resp.Block)
	}
	wantReport := filepath.Join(f.repoDir, ".agents", "reports", "widget-build.md")
	if resp.Report != wantReport {
		t.Errorf("report = %q, want %q", resp.Report, wantReport)
	}
	if resp.Fallback != nil {
		t.Errorf("unexpected fallback: %+v", resp.Fallback)
	}

	if _, err := os.Stat(filepath.Join(f.repoDir, ".agents", "reports")); err != nil {
		t.Fatalf("reports dir missing: %v", err)
	}

	prompt := f.readLog("prompt.md")
	wantTag := "[" + resp.Name + " · widget · build]"
	assertContains(t, prompt, wantTag)
	assertContains(t, prompt, wantReport)
	assertContains(t, prompt, "Report through recado to recado://local/manager (`$RECADO_MANAGER` in your environment).")
	assertContains(t, prompt, `recado send "$RECADO_MANAGER" --kind complete`)
	assertContains(t, prompt, `recado ask "$RECADO_MANAGER"`)
	assertContains(t, prompt, "Add the widget.")
	assertContains(t, prompt, "Use the read and edit tools for files (not python heredocs or bash cat).")
	assertContains(t, prompt, "in codemode, summarize or filter in JS so each call returns under ~10 KB (matching lines or <=80-line slices, never raw multi-file dumps).")
	assertContains(t, prompt, "The brief is your approved plan.")
	assertContains(t, prompt, "commit your work on the branch")

	piLog := f.readLog("pi.log")
	assertContains(t, piLog, "--model=opencode-go/deepseek-v4.1-flash")
	assertContains(t, piLog, "--thinking=high")

	rexLog := f.readLog("rex.log")
	assertContains(t, rexLog, "window new -s session:test "+resp.Name)
	assertContains(t, rexLog, "--focus=false --keep-open --shell=none --json")

	lsOut, lsErr, lsCode := f.run("ls")
	if lsCode != 0 {
		t.Fatalf("ls exit code = %d, want 0; stderr:\n%s", lsCode, lsErr)
	}
	assertContains(t, lsOut, resp.Name)
	assertNotContains(t, lsOut, "brief unread")
}

func TestLaunchHelpAndValidationBeforeWindow(t *testing.T) {
	t.Run("help", func(t *testing.T) {
		f := newFixture(t)
		stdout, stderr, code := f.run("launch", "--help")
		if code != 0 {
			t.Fatalf("launch --help exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		assertContains(t, stdout, "Usage:")
		assertContains(t, stdout, "skips Placement; without it, Placement chooses the Host")
		assertContains(t, stdout, ".agents/worktree-setup")
		assertNotContains(t, stdout, "subagent-place")
		if f.readLog("rex.log") != "" {
			t.Fatalf("rex should not be called for --help")
		}
	})

	cases := []struct {
		name       string
		stdin      string
		args       []string
		wantStderr string
	}{
		{
			name:       "missing item",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--stage", "build"},
			wantStderr: "launch needs --item",
		},
		{
			name:       "missing flag value",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--item", "w", "--stage"},
			wantStderr: "flag needs an argument: -stage",
		},
		{
			name:       "unexpected argument",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--item", "w", "extra"},
			wantStderr: "launch: unexpected argument: extra",
		},
		{
			name:       "empty host",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host=", "--item", "w"},
			wantStderr: `invalid value "" for flag -host: an empty value is not allowed`,
		},
		{
			name:       "empty stage",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--stage=", "--item", "w"},
			wantStderr: `invalid value "" for flag -stage: an empty value is not allowed`,
		},
		{
			name:       "empty cwd",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--item", "w", "--cwd", ""},
			wantStderr: `invalid value "" for flag -cwd: an empty value is not allowed`,
		},
		{
			name:       "empty item",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--item="},
			wantStderr: `invalid value "" for flag -item: an empty value is not allowed`,
		},
		{
			name:       "unknown stage",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--stage", "deploy", "--item", "w"},
			wantStderr: "unknown stage: deploy; see `subagent stages`",
		},
		{
			name:       "review missing axis",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--stage", "review", "--item", "w"},
			wantStderr: "--stage review needs --axis spec|quality|break",
		},
		{
			name:       "review bad axis",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--stage", "review", "--axis", "standards", "--item", "w"},
			wantStderr: "--stage review takes --axis spec|quality|break",
		},
		{
			name:       "axis without stage",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--item", "w", "--axis", "spec"},
			wantStderr: "--axis requires --stage review",
		},
		{
			name:       "empty axis without stage",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--item", "w", "--axis", ""},
			wantStderr: `invalid value "" for flag -axis: an empty value is not allowed`,
		},
		{
			name:       "axis with non-review stage",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--stage", "build", "--axis", "spec", "--item", "w"},
			wantStderr: "--stage build takes no --axis",
		},
		{
			name:       "bad harness bogus",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--stage", "build", "--item", "w", "--harness", "bogus"},
			wantStderr: "--harness takes pi, agy, claude, or opencode",
		},
		{
			name:       "bad harness empty",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--stage", "build", "--item", "w", "--harness", ""},
			wantStderr: `invalid value "" for flag -harness: an empty value is not allowed`,
		},
		{
			name:       "bad harness space",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--stage", "build", "--item", "w", "--harness", "pi agy"},
			wantStderr: "--harness takes pi, agy, claude, or opencode",
		},
		{
			name:       "bad model space",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--stage", "build", "--item", "w", "--model", "a b"},
			wantStderr: "--model takes a role (builder, writer, critic)",
		},
		{
			name:       "bad model empty",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--stage", "build", "--item", "w", "--model", ""},
			wantStderr: `invalid value "" for flag -model: an empty value is not allowed`,
		},
		{
			name:       "bad effort turbo",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--stage", "build", "--item", "w", "--effort", "turbo"},
			wantStderr: "--effort takes off, minimal, low, medium, high, xhigh, or max",
		},
		{
			name:       "bad effort empty",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--stage", "build", "--item", "w", "--effort", ""},
			wantStderr: `invalid value "" for flag -effort: an empty value is not allowed`,
		},
		{
			name:       "bad effort space",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--stage", "build", "--item", "w", "--effort", "high max"},
			wantStderr: "--effort takes off, minimal, low, medium, high, xhigh, or max",
		},
		{
			name:       "empty brief",
			stdin:      "",
			args:       []string{"launch", "--host", "local", "--stage", "build", "--item", "w"},
			wantStderr: "the brief on stdin is empty",
		},
		{
			name:       "whitespace brief",
			stdin:      " \n\t\n",
			args:       []string{"launch", "--host", "local", "--stage", "build", "--item", "w"},
			wantStderr: "the brief on stdin is empty",
		},
		{
			name:       "missing cwd",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "local", "--stage", "build", "--item", "w", "--cwd", "/nonexistent/path/xyz"},
			wantStderr: "cwd is not a directory",
		},
		{
			name:       "unknown remote host",
			stdin:      "Do work.\n",
			args:       []string{"launch", "--host", "rpi", "--stage", "build", "--item", "w"},
			wantStderr: "unknown host: rpi",
		},
	}

	f := newFixture(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, stderr, code := f.runWithStdin(tc.stdin, tc.args...)
			if code == 0 {
				t.Fatalf("expected non-zero exit code, got 0")
			}
			assertContains(t, stderr, tc.wantStderr)
			if tc.name == "unknown remote host" {
				lines := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
				if len(lines) != 1 {
					t.Fatalf("expected 1-line stderr for %s, got %d lines:\n%s", tc.name, len(lines), stderr)
				}
			}
			if f.readLog("rex.log") != "" {
				t.Fatalf("rex should not be called on pre-launch failure; log:\n%s", f.readLog("rex.log"))
			}
		})
	}
}

func TestLaunchMissingSkillsFailBeforeLaunch(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name         string
		missingSkill string
		args         []string
	}{
		{
			name:         "build missing tdd",
			missingSkill: "tdd",
			args:         []string{"launch", "--host", "local", "--stage", "build", "--item", "widget"},
		},
		{
			name:         "build missing coding",
			missingSkill: "coding",
			args:         []string{"launch", "--host", "local", "--stage", "build", "--item", "widget"},
		},
		{
			name:         "review break missing interrogate",
			missingSkill: "interrogate",
			args:         []string{"launch", "--host", "local", "--stage", "review", "--axis", "break", "--item", "widget"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			if err := os.RemoveAll(filepath.Join(f.home, ".agents", "skills", tc.missingSkill)); err != nil {
				t.Fatalf("remove skill %s: %v", tc.missingSkill, err)
			}
			_, stderr, code := f.runWithStdin("Do the stage.\n", tc.args...)
			if code == 0 {
				t.Fatalf("expected non-zero exit code")
			}
			assertContains(t, stderr, "skills not installed")
			assertContains(t, stderr, tc.missingSkill)
			if f.readLog("rex.log") != "" {
				t.Fatalf("rex should not be called when skill missing")
			}
		})
	}
}

func TestLaunchStagesAxesSkillsAndSharedRules(t *testing.T) {
	t.Parallel()
	cases := []struct {
		stage      string
		axis       string
		wantSkills []string
		wantPrompt []string
		notPrompt  []string
		wantReport bool
	}{
		{
			stage:      "research",
			wantSkills: []string{"research/SKILL.md", "why/SKILL.md"},
		},
		{
			stage:      "build",
			wantSkills: []string{"tdd/SKILL.md", "coding/SKILL.md", "principles/SKILL.md"},
			wantPrompt: []string{
				"run lint, typecheck, and tests scoped to what you touched",
				"commit a failing regression test before the fix",
				"finish once the scoped automated gates are green and report the exact gate commands and outputs",
			},
		},
		{
			stage:      "write",
			wantSkills: []string{"writing-for-agents/SKILL.md", "unslop/SKILL.md"},
		},
		{
			stage:      "refine",
			wantSkills: []string{"zero-tech-debt/SKILL.md", "principles/SKILL.md"},
			wantPrompt: []string{"You run the Refine stage:"},
		},
		{
			stage:      "review",
			axis:       "spec",
			wantSkills: []string{"review/SKILL.md"},
			notPrompt:  []string{"interrogate/SKILL.md"},
			wantPrompt: []string{"Review stage, spec axis"},
			wantReport: true,
		},
		{
			stage:      "review",
			axis:       "quality",
			wantSkills: []string{"review/SKILL.md"},
			notPrompt:  []string{"interrogate/SKILL.md"},
			wantPrompt: []string{
				"Review stage, quality axis",
				"apply both the Standards and the Debt briefs yourself",
				"under separate `## Standards` and `## Debt` headings",
			},
			wantReport: true,
		},
		{
			stage:      "review",
			axis:       "break",
			wantSkills: []string{"interrogate/SKILL.md"},
			notPrompt:  []string{"review/SKILL.md"},
			wantPrompt: []string{"break-axis adversary the interrogate skill describes"},
		},
		{
			stage:      "retro",
			wantSkills: []string{"retro/SKILL.md", "writing-for-agents/SKILL.md"},
		},
	}

	sharedSnippets := []string{
		"The brief's done criterion is the whole bar",
		"add no gate, check, or scope above it",
		"Pre-existing",
		"one line each, never as a finding or a fix",
		"Every report carries a fixed `## Environment problems` heading",
		"with `none` under it when there are none",
		"even one you worked around",
		`make it and list it under "Choices made" with its reason`,
		"Product and irreversible choices stay questions: ask, end your turn, and wait for the answer",
		"Open the report with a summary block of at most 10 lines",
		"verdict (or outcome), what changed, must-fix count, decisions needed, environment problems count",
		"then `## ` sections",
		"Start a server only on a port the OS picks (port 0)",
		"never stop a process you did not start",
		"never print `.env` or another secrets file",
		"Never use `git stash`: the stash is shared by every worktree of the repo",
	}

	for _, tc := range cases {
		t.Run(tc.stage+"/"+tc.axis, func(t *testing.T) {
			f := newFixture(t)
			args := []string{"launch", "--host=local", "--stage=" + tc.stage, "--item=rules", "--harness=pi"}
			if tc.axis != "" {
				args = append(args, "--axis="+tc.axis)
			}
			stdout, stderr, code := f.runWithStdin("Do the stage.\n", args...)
			if code != 0 {
				t.Fatalf("stage %s/%s exit = %d, stderr:\n%s", tc.stage, tc.axis, code, stderr)
			}
			if tc.wantReport {
				assertContains(t, stdout, filepath.Join(f.repoDir, ".agents", "reports", "rules-"+tc.stage+"-"+tc.axis+".md"))
			}
			prompt := f.readLog("prompt.md")
			for _, sk := range tc.wantSkills {
				assertContains(t, prompt, sk)
			}
			for _, wp := range tc.wantPrompt {
				assertContains(t, prompt, wp)
			}
			for _, np := range tc.notPrompt {
				assertNotContains(t, prompt, np)
			}
			for _, sh := range sharedSnippets {
				assertContains(t, prompt, sh)
			}
		})
	}
}

func TestLaunchHarnessesEnvOverridesAndAdhoc(t *testing.T) {
	t.Parallel()
	t.Run("agy child env and workspace trust", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runWithStdin("Write the changelog.\n",
			"launch", "--host", "local", "--stage", "write", "--item", "widget", "--harness", "agy")
		if code != 0 {
			t.Fatalf("exit = %d, stderr:\n%s", code, stderr)
		}
		agyLog := f.readLog("agy.log")
		assertContains(t, agyLog, "--mode=auto")
		assertContains(t, agyLog, `--settings={"trustedWorkspaces":["`+f.repoDir+`"]}`)
		assertContains(t, agyLog, "\n-i\n")

		agyEnv := f.readLog("agy-env")
		for _, want := range []string{
			"RECADO_MANAGER=recado://local/manager",
			"GIT_EDITOR=true",
			"GIT_SEQUENCE_EDITOR=true",
			"GIT_TERMINAL_PROMPT=0",
			"GIT_PAGER=cat",
			"PAGER=cat",
			"GH_PROMPT_DISABLED=1",
			"CI=<unset>",
			"CLAUDECODE=<unset>",
		} {
			assertContains(t, agyEnv, want)
		}
	})

	t.Run("explicit overrides on retro", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runWithStdin("Retrospect the launcher session.\n",
			"launch", "--host", "local", "--stage", "retro", "--item", "retro-2",
			"--harness", "agy", "--model", "gemini-4-neon-high", "--effort", "medium")
		if code != 0 {
			t.Fatalf("exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, f.readLog("agy.log"), "--model=gemini-4-neon-high")
		prompt := f.readLog("prompt.md")
		assertContains(t, prompt, "You run the Retro stage:")
		assertContains(t, prompt, "retro/SKILL.md")
		assertContains(t, prompt, "writing-for-agents/SKILL.md")
		assertContains(t, prompt, "Retrospect the launcher session.")
	})

	t.Run("model role swaps full profile", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runWithStdin("Draft the guide.\n",
			"launch", "--host", "local", "--stage", "build", "--item", "widget", "--model", "writer", "--effort", "low")
		if code != 0 {
			t.Fatalf("exit = %d, stderr:\n%s", code, stderr)
		}
		agyLog := f.readLog("agy.log")
		assertContains(t, agyLog, "--model=gemini-4-neon-medium")
	})

	t.Run("adhoc claude and opencode without skills", func(t *testing.T) {
		f := newFixture(t)
		if err := os.RemoveAll(filepath.Join(f.home, ".agents", "skills")); err != nil {
			t.Fatalf("remove skills: %v", err)
		}
		stdout, stderr, code := f.runWithStdin("Compare approach A.\n",
			"launch", "--host", "local", "--item", "cmp-claude", "--harness", "claude", "--model", "opus", "--effort", "xhigh")
		if code != 0 {
			t.Fatalf("claude exit = %d, stderr:\n%s", code, stderr)
		}
		claudeLog := f.readLog("claude.log")
		assertContains(t, claudeLog, "--model=opus")
		assertContains(t, claudeLog, "--effort=xhigh")
		assertContains(t, claudeLog, "--permission-mode=auto")
		assertContains(t, f.readLog("claude-env"), "CLAUDECODE=<unset>")

		prompt := f.readLog("prompt.md")
		assertContains(t, prompt, "· cmp-claude]")
		assertContains(t, prompt, "Compare approach A.")
		assertContains(t, prompt, "Start a server only on a port the OS picks (port 0)")
		assertContains(t, prompt, "never stop a process you did not start")
		assertNotContains(t, prompt, "Read and follow these skills:")
		assertNotContains(t, prompt, "summary block of at most 10 lines")

		resp := parseLaunchJSON(t, stdout)
		if !strings.HasPrefix(resp.Name, "subagent-adhoc-") {
			t.Errorf("name = %q, want subagent-adhoc-*", resp.Name)
		}
		wantReport := filepath.Join(f.repoDir, ".agents", "reports", "cmp-claude.md")
		if resp.Report != wantReport {
			t.Errorf("report = %q, want %q", resp.Report, wantReport)
		}

		stdout, stderr, code = f.runWithStdin("Compare approach B.\n",
			"launch", "--host", "local", "--item", "cmp-oc", "--harness", "opencode", "--model", "anthropic/claude-sonnet-4-5")
		if code != 0 {
			t.Fatalf("opencode exit = %d, stderr:\n%s", code, stderr)
		}
		ocLog := f.readLog("opencode.log")
		assertContains(t, ocLog, "subcmd=mini")
		assertContains(t, ocLog, "--model=anthropic/claude-sonnet-4-5")
		assertContains(t, f.readLog("prompt.md"), "Compare approach B.")
		_ = stdout
	})

	t.Run("json escaping for quote in repo path", func(t *testing.T) {
		f := newFixture(t)
		quotedRepo := filepath.Join(f.root, `a"b`)
		if err := os.Rename(f.repoDir, quotedRepo); err != nil {
			t.Fatalf("rename repo: %v", err)
		}
		stdout, stderr, code := f.runInDir(quotedRepo, "Add the widget.\n",
			"launch", "--host", "local", "--stage", "build", "--item", "widget")
		if code != 0 {
			t.Fatalf("exit = %d, stderr:\n%s", code, stderr)
		}
		resp := parseLaunchJSON(t, stdout)
		wantReport := filepath.Join(quotedRepo, ".agents", "reports", "widget-build.md")
		if resp.Window != "win-1" || resp.Block != "blk-1" || resp.Report != wantReport {
			t.Fatalf("unexpected launch response: %+v, want report %q", resp, wantReport)
		}
		assertContains(t, f.readLog("prompt.md"), "--meta 'report="+wantReport+"'")
	})

	t.Run("shell quoting single-quotes newlines in item", func(t *testing.T) {
		f := newFixture(t)
		_, stderr, code := f.runWithStdin("Quoted item.\n",
			"launch", "--host", "local", "--stage", "build", "--item", "line1\nline2")
		if code != 0 {
			t.Fatalf("exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, f.readLog("prompt.md"), "--meta 'item=line1\nline2'")
	})
}

func TestLaunchPreflightAndFallback(t *testing.T) {
	t.Parallel()
	exhaustedGemini := "Gemini Models\tWeekly Limit Remaining\t0%\t2026-12-12T21:54:19Z\nGemini Models\tFive Hour Limit Remaining\tdisabled\t\nClaude and GPT models\tWeekly Limit Remaining\t100%\t1970-01-01T00:00:00Z\n"
	exhaustedOtherFamily := "Gemini Models\tWeekly Limit Remaining\t100%\t1970-01-01T00:00:00Z\nClaude and GPT models\tWeekly Limit Remaining\t0%\t2026-12-12T21:54:19Z\n"

	t.Run("write falls back on exhausted gemini quota and records JSON fallback", func(t *testing.T) {
		f := newFixture(t)
		f.writeFixtureFile("agy-usage", exhaustedGemini)
		stdout, stderr, code := f.runWithStdin("Write the changelog.\n",
			"launch", "--host", "local", "--stage", "write", "--item", "changelog")
		if code != 0 {
			t.Fatalf("exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "agy quota exhausted: Gemini Models Weekly Limit Remaining")
		assertContains(t, stderr, "falling back to claude/claude-opus-5-5/medium")
		if strings.Count(stderr, "falling back to") != 1 {
			t.Fatalf("expected one fallback line, got:\n%s", stderr)
		}
		claudeLog := f.readLog("claude.log")
		assertContains(t, claudeLog, "--model=claude-opus-5-5")
		assertContains(t, claudeLog, "--effort=medium")
		if f.readLog("agy.log") != "" {
			t.Fatalf("agy should not run after fallback; log:\n%s", f.readLog("agy.log"))
		}
		resp := parseLaunchJSON(t, stdout)
		if !strings.HasPrefix(resp.Name, "subagent-write-") {
			t.Errorf("name = %q, want subagent-write-*", resp.Name)
		}
		if resp.Fallback == nil ||
			resp.Fallback.From != "agy/gemini-4-neon-medium/medium" ||
			resp.Fallback.To != "claude/claude-opus-5-5/medium" ||
			resp.Fallback.Reason != "agy quota exhausted: Gemini Models Weekly Limit Remaining" {
			t.Fatalf("unexpected fallback JSON: %+v", resp.Fallback)
		}
	})

	t.Run("other model family quota does not trigger fallback", func(t *testing.T) {
		f := newFixture(t)
		f.writeFixtureFile("agy-usage", exhaustedOtherFamily)
		stdout, stderr, code := f.runWithStdin("Write the changelog.\n",
			"launch", "--host", "local", "--stage", "write", "--item", "changelog")
		if code != 0 {
			t.Fatalf("exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, f.readLog("agy.log"), "--model=gemini-4-neon-medium")
		if f.readLog("claude.log") != "" {
			t.Fatalf("claude should not run when gemini quota is available")
		}
		assertNotContains(t, stdout, `"fallback"`)
	})

	t.Run("agy usage failure triggers fallback", func(t *testing.T) {
		f := newFixture(t)
		f.writeFixtureFile("agy-usage-fail", "1")
		_, stderr, code := f.runWithStdin("Write the follow-up.\n",
			"launch", "--host", "local", "--stage", "write", "--item", "changelog2")
		if code != 0 {
			t.Fatalf("exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "agy usage failed: Error: cannot reach the quota service")
		assertContains(t, stderr, "falling back to claude/claude-opus-5-5/medium")
	})

	t.Run("fallback keeps explicit effort", func(t *testing.T) {
		f := newFixture(t)
		f.writeFixtureFile("agy-usage", exhaustedGemini)
		_, stderr, code := f.runWithStdin("Write the changelog.\n",
			"launch", "--host", "local", "--stage", "write", "--item", "changelog", "--effort", "high")
		if code != 0 {
			t.Fatalf("exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "falling back to claude/claude-opus-5-5/high")
		claudeLog := f.readLog("claude.log")
		assertContains(t, claudeLog, "--model=claude-opus-5-5")
		assertContains(t, claudeLog, "--effort=high")
	})

	t.Run("explicit harness refuses fallback", func(t *testing.T) {
		f := newFixture(t)
		f.writeFixtureFile("agy-usage", exhaustedGemini)
		_, stderr, code := f.runWithStdin("Write the changelog.\n",
			"launch", "--host", "local", "--stage", "write", "--item", "changelog", "--harness", "agy")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "harness preflight failed: agy quota exhausted")
		assertContains(t, stderr, "chosen on the command line, not replaced by the fallback")
		if f.readLog("rex.log") != "" {
			t.Fatalf("rex should not be called on preflight failure")
		}
	})

	t.Run("explicit concrete model refuses fallback", func(t *testing.T) {
		f := newFixture(t)
		f.writeFixtureFile("agy-usage", exhaustedGemini)
		_, stderr, code := f.runWithStdin("Write the changelog.\n",
			"launch", "--host", "local", "--stage", "write", "--item", "changelog", "--model", "gemini-4-neon-high")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "harness preflight failed: agy quota exhausted")
		if f.readLog("claude.log") != "" {
			t.Fatalf("refused launch should not fall back")
		}
	})

	t.Run("model role allows fallback", func(t *testing.T) {
		f := newFixture(t)
		f.writeFixtureFile("agy-usage", exhaustedGemini)
		_, stderr, code := f.runWithStdin("Write the changelog.\n",
			"launch", "--host", "local", "--stage", "write", "--item", "changelog", "--model", "writer")
		if code != 0 {
			t.Fatalf("exit = %d, stderr:\n%s", code, stderr)
		}
		assertContains(t, stderr, "falling back to claude/claude-opus-5-5/medium")
		assertContains(t, f.readLog("claude.log"), "--model=claude-opus-5-5")
		assertNotContains(t, stderr, "chosen on the command line")
	})

	t.Run("stage without fallback fails preflight", func(t *testing.T) {
		f := newFixture(t)
		f.writeFixtureFile("agy-usage", exhaustedGemini)
		_, stderr, code := f.runWithStdin("Refine.\n",
			"launch", "--host", "local", "--stage", "refine", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "harness preflight failed: agy quota exhausted")
		assertNotContains(t, stderr, "chosen on the command line")
	})
}

func TestLaunchRexAndRecadoPrechecks(t *testing.T) {
	t.Parallel()
	t.Run("missing REX_BLOCK", func(t *testing.T) {
		f := newFixture(t)
		f.unsetEnv("REX_BLOCK")
		_, stderr, code := f.runWithStdin("Missing REX_BLOCK.\n",
			"launch", "--host", "local", "--stage", "build", "--item", "rex-block-missing")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "REX_BLOCK")
		if f.readLog("rex.log") != "" {
			t.Fatalf("rex should not be called when REX_BLOCK is unset")
		}
	})

	t.Run("rex whoami fails", func(t *testing.T) {
		f := newFixture(t)
		f.writeFixtureFile("rex-whoami-fail", "1")
		_, stderr, code := f.runWithStdin("whoami fails.\n",
			"launch", "--host", "local", "--stage", "build", "--item", "rex-whoami-fail")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "rex whoami")
		assertNotContains(t, f.readLog("rex.log"), "window")
	})

	t.Run("rex whoami omits session_id", func(t *testing.T) {
		f := newFixture(t)
		f.writeFixtureFile("rex-whoami.json", `{"block_id":"block:test"}`)
		_, stderr, code := f.runWithStdin("whoami omits session_id.\n",
			"launch", "--host", "local", "--stage", "build", "--item", "rex-whoami-no-session")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "session_id")
		assertNotContains(t, f.readLog("rex.log"), "window")
	})

	t.Run("recado whoami fails", func(t *testing.T) {
		f := newFixture(t)
		f.writeFixtureFile("recado-whoami-fail", "1")
		_, stderr, code := f.runWithStdin("recado fails.\n",
			"launch", "--host", "local", "--stage", "build", "--item", "recado-fail")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "recado whoami")
		assertNotContains(t, f.readLog("rex.log"), "window")
	})

	t.Run("recado missing from PATH", func(t *testing.T) {
		f := newFixture(t)
		if err := os.Remove(filepath.Join(f.binDir, "recado")); err != nil {
			t.Fatalf("remove recado stub: %v", err)
		}
		f.setEnv("PATH", f.binDir)
		_, stderr, code := f.runWithStdin("no recado.\n",
			"launch", "--host", "local", "--stage", "build", "--item", "no-recado")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "recado is not on PATH")
		if f.readLog("rex.log") != "" {
			t.Fatalf("rex should not be called when recado is missing")
		}
	})
}

func TestLaunchWorktreeCWDAndHook(t *testing.T) {
	t.Parallel()
	createWorktree := func(t *testing.T, f *fixture) string {
		t.Helper()
		wtDir := filepath.Join(f.root, "wt")
		cmd := exec.Command("git", "-C", f.repoDir, "worktree", "add", "-q", "-b", "wt-branch", wtDir)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git worktree add: %v\n%s", err, out)
		}
		return wtDir
	}

	writeHook := func(t *testing.T, dir, body string, mode os.FileMode) string {
		t.Helper()
		hookPath := filepath.Join(dir, ".agents", "worktree-setup")
		if err := os.MkdirAll(filepath.Dir(hookPath), 0o755); err != nil {
			t.Fatalf("mkdir hook dir: %v", err)
		}
		if err := os.WriteFile(hookPath, []byte(body), mode); err != nil {
			t.Fatalf("write hook %s: %v", hookPath, err)
		}
		return hookPath
	}

	t.Run("worktree cwd writes report to main checkout and trusts worktree", func(t *testing.T) {
		f := newFixture(t)
		wtDir := createWorktree(t, f)
		stdout, stderr, code := f.runWithStdin("Work in worktree.\n",
			"launch", "--host", "local", "--stage", "write", "--item", "wt", "--cwd="+wtDir)
		if code != 0 {
			t.Fatalf("exit = %d, stderr:\n%s", code, stderr)
		}
		resp := parseLaunchJSON(t, stdout)
		wantReport := filepath.Join(f.repoDir, ".agents", "reports", "wt-write.md")
		if resp.Report != wantReport {
			t.Errorf("report = %q, want %q", resp.Report, wantReport)
		}
		assertContains(t, f.readLog("agy.log"), `--settings={"trustedWorkspaces":["`+wtDir+`"]}`)
		lsOut, _, lsCode := f.run("ls")
		if lsCode != 0 {
			t.Fatalf("ls failed")
		}
		assertContains(t, lsOut, wtDir)

		rec := f.onlyRecord()
		if rec.Main != f.repoDir {
			t.Errorf("record Main = %q, want %q", rec.Main, f.repoDir)
		}
		if rec.CWD != wtDir {
			t.Errorf("record CWD = %q, want %q", rec.CWD, wtDir)
		}
	})

	t.Run("hook precedence prefers launch worktree over main checkout", func(t *testing.T) {
		f := newFixture(t)
		wtDir := createWorktree(t, f)
		marker := filepath.Join(f.root, "hook-marker")
		writeHook(t, f.repoDir, fmt.Sprintf("#!/bin/sh\nprintf 'main:%%s\\n' \"$(pwd -P)\" >> %q\n", marker), 0o755)
		writeHook(t, wtDir, fmt.Sprintf("#!/bin/sh\nprintf 'wt:%%s\\n' \"$(pwd -P)\" >> %q\n", marker), 0o755)

		_, stderr, code := f.runWithStdin("Hook test.\n",
			"launch", "--host", "local", "--stage", "build", "--item", "hook", "--cwd", wtDir)
		if code != 0 {
			t.Fatalf("exit = %d, stderr:\n%s", code, stderr)
		}
		got := f.readLog("hook-marker")
		if got != "wt:"+wtDir+"\n" {
			t.Fatalf("hook marker = %q, want %q", got, "wt:"+wtDir+"\n")
		}
	})

	t.Run("hook falls back to main checkout when missing or non-executable in worktree", func(t *testing.T) {
		f := newFixture(t)
		wtDir := createWorktree(t, f)
		marker := filepath.Join(f.root, "hook-marker")
		writeHook(t, f.repoDir, fmt.Sprintf("#!/bin/sh\nprintf 'main:%%s\\n' \"$(pwd -P)\" >> %q\n", marker), 0o755)
		writeHook(t, wtDir, "#!/bin/sh\nexit 99\n", 0o644)

		_, stderr, code := f.runWithStdin("Hook fallback test.\n",
			"launch", "--host", "local", "--stage", "build", "--item", "hook-fb", "--cwd", wtDir)
		if code != 0 {
			t.Fatalf("exit = %d, stderr:\n%s", code, stderr)
		}
		got := f.readLog("hook-marker")
		if got != "main:"+wtDir+"\n" {
			t.Fatalf("hook marker = %q, want %q", got, "main:"+wtDir+"\n")
		}
	})

	t.Run("hook failure stops launch with output and no window", func(t *testing.T) {
		f := newFixture(t)
		wtDir := createWorktree(t, f)
		hookPath := writeHook(t, wtDir, "#!/bin/sh\necho 'hook dependency missing' >&2\nexit 7\n", 0o755)

		_, stderr, code := f.runWithStdin("Hook fail test.\n",
			"launch", "--host", "local", "--stage", "build", "--item", "hook-fail", "--cwd", wtDir)
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "worktree setup failed ("+hookPath+") in "+wtDir+" (exit 7)")
		assertContains(t, stderr, "hook dependency missing")
		assertNotContains(t, f.readLog("rex.log"), "window")
	})

	t.Run("hook runs after preflight and outside lock", func(t *testing.T) {
		f := newFixture(t)
		marker := filepath.Join(f.root, "hook-ran")
		writeHook(t, f.repoDir, fmt.Sprintf("#!/bin/sh\nprintf 'ran\\n' > %q\n", marker), 0o755)
		f.writeFixtureFile("agy-usage", "Gemini Models\tWeekly Limit Remaining\t0%\t2026-12-12T21:54:19Z\n")

		_, _, code := f.runWithStdin("Preflight fails first.\n",
			"launch", "--host", "local", "--stage", "refine", "--item", "hook-order")
		if code == 0 {
			t.Fatalf("expected preflight failure")
		}
		if f.readLog("hook-ran") != "" {
			t.Fatalf("hook must not run when preflight fails")
		}

		// Now verify hook executes even while the launch lock is held externally.
		lockPath := filepath.Join(f.stateDir, "subagent", "launch.lock")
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

		done := make(chan int, 1)
		go func() {
			_, _, c := f.runWithStdin("Hook outside lock.\n",
				"launch", "--host", "local", "--stage", "build", "--item", "hook-lock")
			done <- c
		}()

		for f.readLog("hook-ran") == "" {
			select {
			case c := <-done:
				t.Fatalf("launch exited (%d) before hook ran", c)
			default:
			}
		}
		_ = syscall.Flock(int(lockFile.Fd()), syscall.LOCK_UN)
		_ = lockFile.Close()
		if c := <-done; c != 0 {
			t.Fatalf("launch exit = %d, want 0", c)
		}
	})

	t.Run("hook runs after rex and recado checks", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			setup func(f *fixture)
		}{
			{name: "missing REX_BLOCK", setup: func(f *fixture) { f.unsetEnv("REX_BLOCK") }},
			{name: "rex whoami fails", setup: func(f *fixture) { f.writeFixtureFile("rex-whoami-fail", "1") }},
			{name: "recado whoami fails", setup: func(f *fixture) { f.writeFixtureFile("recado-whoami-fail", "1") }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := newFixture(t)
				marker := filepath.Join(f.root, "hook-ran")
				writeHook(t, f.repoDir, fmt.Sprintf("#!/bin/sh\nprintf 'ran\\n' > %q\n", marker), 0o755)
				tc.setup(f)

				_, _, code := f.runWithStdin("Precheck fails first.\n",
					"launch", "--host", "local", "--stage", "build", "--item", "hook-precheck")
				if code == 0 {
					t.Fatalf("expected non-zero exit")
				}
				if f.readLog("hook-ran") != "" {
					t.Fatalf("hook ran despite %s", tc.name)
				}
			})
		}
	})

	t.Run("hook with background child returns when hook exits", func(t *testing.T) {
		f := newFixture(t)
		pidFile := filepath.Join(f.root, "bg.pid")
		t.Cleanup(func() {
			data, err := os.ReadFile(pidFile)
			if err == nil {
				var pid int
				if _, err := fmt.Sscanf(strings.TrimSpace(string(data)), "%d", &pid); err == nil && pid > 0 {
					_ = syscall.Kill(pid, syscall.SIGTERM)
				}
			}
		})
		writeHook(t, f.repoDir, fmt.Sprintf("#!/bin/sh\nsleep 120 &\necho $! > %q\nexit 0\n", pidFile), 0o755)

		type result struct {
			stderr string
			code   int
		}
		done := make(chan result, 1)
		go func() {
			_, stderr, code := f.runWithStdin("Background child in hook.\n",
				"launch", "--host", "local", "--stage", "build", "--item", "hook-bg")
			done <- result{stderr: stderr, code: code}
		}()

		select {
		case res := <-done:
			if res.code != 0 {
				t.Fatalf("launch exit = %d, want 0; stderr:\n%s", res.code, res.stderr)
			}
		case <-time.After(testWaitTimeout):
			t.Fatalf("launch blocked waiting on hook's background child")
		}
		data, err := os.ReadFile(pidFile)
		if err != nil {
			t.Fatalf("read hook child pid file: %v", err)
		}
		var pid int
		if _, err := fmt.Sscanf(strings.TrimSpace(string(data)), "%d", &pid); err != nil || pid <= 0 {
			t.Fatalf("hook child pid file = %q, want positive pid", data)
		}
		if !pidAlive(pid) {
			t.Fatalf("launch returned after hook background child %d exited; launch must not wait for it", pid)
		}
	})

	t.Run("hook that cannot start reports reason instead of exit 1", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			body       string
			wantReason string
		}{
			{name: "no shebang", body: "echo ok\n", wantReason: "exec format error"},
			{name: "missing interpreter", body: "#!/no/such/interpreter\n", wantReason: "no such file or directory"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := newFixture(t)
				hookPath := writeHook(t, f.repoDir, tc.body, 0o755)

				_, stderr, code := f.runWithStdin("Unstartable hook.\n",
					"launch", "--host", "local", "--stage", "build", "--item", "hook-unstartable")
				if code == 0 {
					t.Fatalf("expected non-zero exit")
				}
				assertContains(t, stderr, "worktree setup failed ("+hookPath+")")
				assertContains(t, stderr, tc.wantReason)
				assertNotContains(t, stderr, "(exit 1)")
			})
		}
	})
}

func TestLaunchSkillLookupPrecedence(t *testing.T) {
	f := newFixture(t)
	wtDir := filepath.Join(f.root, "wt")
	if out, err := exec.Command("git", "-C", f.repoDir, "worktree", "add", "-q", "-b", "wt-skills", wtDir).CombinedOutput(); err != nil {
		t.Fatalf("git worktree add: %v\n%s", err, out)
	}
	cwdSkill := filepath.Join(wtDir, ".agents", "skills", "tdd", "SKILL.md")
	mainSkill := filepath.Join(f.repoDir, ".agents", "skills", "coding", "SKILL.md")
	for _, p := range []string{cwdSkill, mainSkill} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatalf("mkdir skill: %v", err)
		}
		if err := os.WriteFile(p, []byte("---\nname: override\n---\n"), 0o644); err != nil {
			t.Fatalf("write skill: %v", err)
		}
	}

	_, stderr, code := f.runWithStdin("Skill precedence.\n",
		"launch", "--host", "local", "--stage", "build", "--item", "sk", "--cwd", wtDir)
	if code != 0 {
		t.Fatalf("exit = %d, stderr:\n%s", code, stderr)
	}
	prompt := f.readLog("prompt.md")
	assertContains(t, prompt, "- tdd: "+cwdSkill)
	assertContains(t, prompt, "- coding: "+mainSkill)
	assertContains(t, prompt, "- principles: "+filepath.Join(f.home, ".agents", "skills", "principles", "SKILL.md"))
}

func TestLaunchStartupDeathAndTimings(t *testing.T) {
	t.Parallel()
	t.Run("immediate startup crash prints capture tail", func(t *testing.T) {
		f := newFixture(t)
		f.setRexProcessServer("local", `{"last_exit":1}`)
		_, stderr, code := f.runWithStdin("Find out how the widget is built.\n",
			"launch", "--host", "local", "--stage", "research", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "agent start failed")
		assertContains(t, stderr, "simulated agent crash on startup")
		assertContains(t, stderr, "window win-1 is left open")
	})

	t.Run("early death removes unread prompt file", func(t *testing.T) {
		f := newFixture(t)
		f.writeFixtureFile("rex-skip-child", "1")
		f.setRexProcessServer("local", `{"last_exit":1}`)
		_, stderr, code := f.runWithStdin("Crash before reading brief.\n",
			"launch", "--host", "local", "--stage", "build", "--item", "early-death")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "agent start failed")
		tmpEntries, err := os.ReadDir(f.tmpDir)
		if err != nil {
			t.Fatalf("readdir tmpdir: %v", err)
		}
		if len(tmpEntries) > 0 {
			t.Fatalf("early death left prompt file in TMPDIR: %v", tmpEntries)
		}
	})

	t.Run("SUBAGENT_STARTUP_POLLS controls poll count", func(t *testing.T) {
		f := newFixture(t)
		f.setEnv("SUBAGENT_STARTUP_POLLS", "3")
		f.setEnv("SUBAGENT_POLL_MS", "2")
		f.writeFixtureFile("rex-alive-polls", "3")
		_, stderr, code := f.runWithStdin("Crash on 4th check.\n",
			"launch", "--host", "local", "--stage", "build", "--item", "polls")
		if code == 0 {
			t.Fatalf("expected non-zero exit when process dies before final check")
		}
		assertContains(t, stderr, "agent start failed")

		if err := os.Remove(filepath.Join(f.root, "rex-calls")); err != nil && !os.IsNotExist(err) {
			t.Fatalf("remove rex-calls: %v", err)
		}
		f.writeFixtureFile("rex-alive-polls", "4")
		_, stderr, code = f.runWithStdin("Survives all checks.\n",
			"launch", "--host", "local", "--stage", "build", "--item", "polls-ok")
		if code != 0 {
			t.Fatalf("expected exit 0 when process survives all polls; stderr:\n%s", stderr)
		}
	})
}

func TestLaunchBriefReadTimeout(t *testing.T) {
	f := newFixture(t)
	f.writeFixtureFile("rex-skip-child", "1")
	f.setEnv("SUBAGENT_BRIEF_POLLS", "2")
	f.setEnv("SUBAGENT_POLL_MS", "2")

	_, stderr, code := f.runWithStdin("Build it.\n",
		"launch", "--host", "local", "--stage", "build", "--item", "widget")
	if code == 0 {
		t.Fatalf("expected non-zero exit")
	}
	assertContains(t, stderr, "cannot confirm that subagent-build-")
	lsOut, _, lsCode := f.run("ls")
	if lsCode != 0 {
		t.Fatalf("ls failed")
	}
	assertContains(t, lsOut, "brief unread")
}

func TestLaunchReportAutoIncrement(t *testing.T) {
	f := newFixture(t)
	reportsDir := filepath.Join(f.repoDir, ".agents", "reports")
	if err := os.MkdirAll(reportsDir, 0o755); err != nil {
		t.Fatalf("mkdir reports: %v", err)
	}
	if err := os.WriteFile(filepath.Join(reportsDir, "widget-build.md"), nil, 0o644); err != nil {
		t.Fatalf("seed r1: %v", err)
	}

	stdout, stderr, code := f.runWithStdin("Second round.\n",
		"launch", "--host", "local", "--stage", "build", "--item", "widget")
	if code != 0 {
		t.Fatalf("r2 exit = %d, stderr:\n%s", code, stderr)
	}
	r2 := filepath.Join(reportsDir, "widget-build-r2.md")
	if got := parseLaunchJSON(t, stdout).Report; got != r2 {
		t.Fatalf("r2 report = %q, want %q", got, r2)
	}
	assertContains(t, f.readLog("prompt.md"), r2)

	stdout, stderr, code = f.runWithStdin("Third round.\n",
		"launch", "--host", "local", "--stage", "build", "--item", "widget")
	if code != 0 {
		t.Fatalf("r3 exit = %d, stderr:\n%s", code, stderr)
	}
	r3 := filepath.Join(reportsDir, "widget-build-r3.md")
	if got := parseLaunchJSON(t, stdout).Report; got != r3 {
		t.Fatalf("r3 report = %q, want %q", got, r3)
	}
}

func TestLaunchConcurrentDistinctReports(t *testing.T) {
	f := newFixture(t)
	const n = 4
	results := make([]launchResponse, n)
	errs := make([]string, n)

	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			stdout, stderr, code := f.runWithStdin(fmt.Sprintf("Concurrent %d.\n", idx),
				"launch", "--host", "local", "--stage", "build", "--item", "widget")
			if code != 0 {
				errs[idx] = fmt.Sprintf("exit %d: %s", code, stderr)
				return
			}
			var resp launchResponse
			if err := json.Unmarshal([]byte(stdout), &resp); err != nil {
				errs[idx] = fmt.Sprintf("json %q: %v", stdout, err)
				return
			}
			results[idx] = resp
		}(i)
	}
	wg.Wait()

	for i, e := range errs {
		if e != "" {
			t.Fatalf("launch %d failed: %s", i, e)
		}
	}

	reportsDir := filepath.Join(f.repoDir, ".agents", "reports")
	wantReports := []string{
		filepath.Join(reportsDir, "widget-build.md"),
		filepath.Join(reportsDir, "widget-build-r2.md"),
		filepath.Join(reportsDir, "widget-build-r3.md"),
		filepath.Join(reportsDir, "widget-build-r4.md"),
	}
	gotReports := make([]string, n)
	windows := map[string]bool{}
	for i, r := range results {
		gotReports[i] = r.Report
		if windows[r.Window] {
			t.Fatalf("duplicate window %q", r.Window)
		}
		windows[r.Window] = true
		if _, err := os.Stat(r.Report); !os.IsNotExist(err) {
			t.Fatalf("report %s should not be pre-created on disk (err=%v)", r.Report, err)
		}
	}
	sort.Strings(gotReports)
	sort.Strings(wantReports)
	for i := range wantReports {
		if gotReports[i] != wantReports[i] {
			t.Fatalf("reports = %v, want %v", gotReports, wantReports)
		}
	}
}

func TestLaunchFailedWindowLeavesNoReportOrRecord(t *testing.T) {
	f := newFixture(t)
	f.writeFixtureFile("rex-window-new-fail", "simulated rex failure\n")
	_, stderr, code := f.runWithStdin("Fail window new.\n",
		"launch", "--host", "local", "--stage", "build", "--item", "widget")
	if code == 0 {
		t.Fatalf("expected non-zero exit")
	}
	assertContains(t, stderr, "rex window new failed")
	reportPath := filepath.Join(f.repoDir, ".agents", "reports", "widget-build.md")
	if _, err := os.Stat(reportPath); !os.IsNotExist(err) {
		t.Fatalf("failed launch left report file %s", reportPath)
	}
	if _, err := os.Stat(f.windowsDir()); !os.IsNotExist(err) {
		entries, _ := os.ReadDir(f.windowsDir())
		if len(entries) > 0 {
			t.Fatalf("failed launch left state records: %v", entries)
		}
	}
	tmpEntries, err := os.ReadDir(f.tmpDir)
	if err != nil {
		t.Fatalf("readdir tmpdir: %v", err)
	}
	if len(tmpEntries) > 0 {
		t.Fatalf("failed launch left prompt files in TMPDIR: %v", tmpEntries)
	}
}

func TestLaunchRexWindowNewAcceptsWaitDelay(t *testing.T) {
	f := newFixture(t)
	_, releaseHolder := newFIFOGate(t, filepath.Join(f.root, "rex-holder"))
	t.Cleanup(releaseHolder)
	holderPIDFile := filepath.Join(f.root, "rex-holder.pid")
	t.Cleanup(func() { killRecordedPID(t, holderPIDFile) })

	rexPath := filepath.Join(f.binDir, "rex")
	data, err := os.ReadFile(rexPath)
	if err != nil {
		t.Fatalf("read rex stub: %v", err)
	}
	marker := `printf '{"window_id":"win-%s","block_ids":["blk-%s"]}\n' "$n" "$n"`
	if !strings.Contains(string(data), marker) {
		t.Fatalf("rex stub missing window JSON printf")
	}
	wrapped := strings.Replace(string(data), marker,
		`( read _ < "$FIXTURE_DIR/rex-holder" ) & echo $! > "$FIXTURE_DIR/rex-holder.pid"`+"\n                "+marker, 1)
	writeExe(t, rexPath, wrapped)

	stdout, stderr, code := f.runWithStdin("Brief.\n",
		"launch", "--host", "local", "--stage", "build", "--item", "widget")
	if code != 0 {
		t.Fatalf("launch exit = %d, stderr:\n%s", code, stderr)
	}
	resp := parseLaunchJSON(t, stdout)
	rec := f.onlyRecord()
	if rec.Window != resp.Window {
		t.Fatalf("record window = %q, want %q", rec.Window, resp.Window)
	}
}

func TestLaunchWindowNewFailureAfterOpenKeepsPrompt(t *testing.T) {
	f := newFixture(t)
	f.writeFixtureFile("rex-skip-child", "1")
	rexPath := filepath.Join(f.binDir, "rex")
	data, err := os.ReadFile(rexPath)
	if err != nil {
		t.Fatalf("read rex stub: %v", err)
	}
	marker := `printf '{"window_id":"win-%s","block_ids":["blk-%s"]}\n' "$n" "$n"`
	if !strings.Contains(string(data), marker) {
		t.Fatal("rex stub missing window JSON printf")
	}
	wrapped := strings.Replace(string(data), marker, `printf 'Error: connection lost\n' >&2; exit 1`, 1)
	writeExe(t, rexPath, wrapped)

	_, stderr, code := f.runWithStdin("Brief.\n",
		"launch", "--host", "local", "--stage", "build", "--item", "widget")
	if code == 0 {
		t.Fatalf("expected non-zero exit")
	}
	assertContains(t, stderr, "rex window new failed")
	assertContains(t, stderr, "still open on local")
	tmpEntries, err := os.ReadDir(f.tmpDir)
	if err != nil {
		t.Fatalf("readdir tmpdir: %v", err)
	}
	if len(tmpEntries) != 1 {
		t.Fatalf("expected kept prompt file in TMPDIR, got %v", tmpEntries)
	}
	assertContains(t, stderr, filepath.Join(f.tmpDir, tmpEntries[0].Name()))
	if recs := f.readRecords(); len(recs) != 0 {
		t.Fatalf("expected no state records, got %+v", recs)
	}
}

func TestLaunchUnreadableWindowOutputKeepsPromptAndReportsPath(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		output string
	}{
		{name: "non-json", output: "not json\n"},
		{name: "missing block_ids", output: `{"window_id":"win-1"}` + "\n"},
		{name: "empty block_ids", output: `{"window_id":"win-1","block_ids":[]}` + "\n"},
		{name: "empty block_id entry", output: `{"window_id":"win-1","block_ids":[""]}` + "\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.writeFixtureFile("rex-window-new-bad", tc.output)
			_, stderr, code := f.runWithStdin("Bad window output.\n",
				"launch", "--host", "local", "--stage", "build", "--item", "widget")
			if code == 0 {
				t.Fatalf("expected non-zero exit for %s", tc.name)
			}
			assertContains(t, stderr, "cannot read rex window new output")

			tmpEntries, err := os.ReadDir(f.tmpDir)
			if err != nil {
				t.Fatalf("readdir tmpdir: %v", err)
			}
			if len(tmpEntries) != 1 {
				t.Fatalf("expected 1 kept prompt file in TMPDIR, got %d: %v", len(tmpEntries), tmpEntries)
			}
			keptPath := filepath.Join(f.tmpDir, tmpEntries[0].Name())
			assertContains(t, stderr, keptPath)

			if _, err := os.Stat(f.windowsDir()); !os.IsNotExist(err) {
				entries, _ := os.ReadDir(f.windowsDir())
				if len(entries) > 0 {
					t.Fatalf("unreadable window output left state records: %v", entries)
				}
			}
		})
	}
}

func TestLaunchRefusesNULBrief(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		stdin string
	}{
		{name: "embedded NUL", stdin: "first\x00second\n"},
		{name: "leading NUL", stdin: "\x00brief\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			hookMarker := filepath.Join(f.root, "hook-ran")
			hookPath := filepath.Join(f.repoDir, ".agents", "worktree-setup")
			if err := os.MkdirAll(filepath.Dir(hookPath), 0o755); err != nil {
				t.Fatalf("mkdir hook dir: %v", err)
			}
			if err := os.WriteFile(hookPath, []byte(fmt.Sprintf("#!/bin/sh\n: > %q\n", hookMarker)), 0o755); err != nil {
				t.Fatalf("write hook: %v", err)
			}

			_, stderr, code := f.runWithStdin(tc.stdin,
				"launch", "--stage", "build", "--item", "nul-brief")
			if code == 0 {
				t.Fatalf("expected non-zero exit code for NUL brief")
			}
			assertContains(t, stderr, "NUL")
			if f.readLog("hook-ran") != "" {
				t.Fatalf("worktree-setup hook ran despite NUL brief")
			}
			if f.readLog("rex.log") != "" {
				t.Fatalf("rex ran despite NUL brief:\n%s", f.readLog("rex.log"))
			}
			if f.readLog("recado.log") != "" {
				t.Fatalf("recado ran despite NUL brief:\n%s", f.readLog("recado.log"))
			}
			if f.readLog("pi.log") != "" {
				t.Fatalf("pi ran despite NUL brief:\n%s", f.readLog("pi.log"))
			}
			tmpEntries, err := os.ReadDir(f.tmpDir)
			if err != nil {
				t.Fatalf("readdir tmpdir: %v", err)
			}
			if len(tmpEntries) > 0 {
				t.Fatalf("NUL brief left prompt files in TMPDIR: %v", tmpEntries)
			}
		})
	}
}

func TestLaunchIgnoredSignalsDoNotStopLaunch(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		sig  syscall.Signal
	}{
		{name: "SIGHUP", sig: syscall.SIGHUP},
		{name: "SIGINT", sig: syscall.SIGINT},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			_, releaseGate := newFIFOGate(t, filepath.Join(f.root, "rex-gate"))
			pidFile := filepath.Join(f.root, "rex-gate.pid")
			rexPath := filepath.Join(f.binDir, "rex")
			data, err := os.ReadFile(rexPath)
			if err != nil {
				t.Fatalf("read rex stub: %v", err)
			}
			newMarker := "            new)\n"
			if !strings.Contains(string(data), newMarker) {
				t.Fatal("rex stub missing window new branch")
			}
			wrapped := strings.Replace(string(data), newMarker,
				"            new)\n"+
					"                exec 3< \"$FIXTURE_DIR/rex-gate\"\n"+
					"                echo $$ > \"$FIXTURE_DIR/rex-gate.pid\"\n"+
					"                : > \"$FIXTURE_DIR/rex-gating\"\n"+
					"                read -r _ <&3 || true\n"+
					"                exec 3<&-\n", 1)
			writeExe(t, rexPath, wrapped)

			cmd := exec.Command("/bin/sh", "-c", fmt.Sprintf("trap '' HUP INT; exec '%s' launch --host local --stage build --item ignored-signal", binaryPath))
			cmd.Dir = f.repoDir
			cmd.Env = f.buildEnv()
			cmd.Stdin = strings.NewReader("Ignored signal.\n")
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
				killRecordedPID(t, pidFile)
				if !waited {
					select {
					case <-waitDone:
					case <-time.After(testWaitTimeout):
					}
				}
			})

			waitForFile(t, filepath.Join(f.root, "rex-gating"))
			rexPID := waitForPIDFile(t, pidFile)
			if err := cmd.Process.Signal(tc.sig); err != nil {
				t.Fatalf("send %s: %v", tc.name, err)
			}

			select {
			case err := <-waitDone:
				waited = true
				t.Fatalf("launch exited after ignored %s: %v\nstderr:\n%s", tc.name, err, stderr.String())
			case <-time.After(time.Second):
			}
			if !pidAlive(rexPID) {
				t.Fatalf("rex window new was canceled after ignored %s", tc.name)
			}

			releaseGate()
			select {
			case err := <-waitDone:
				waited = true
				if err != nil {
					t.Fatalf("launch failed after ignored %s: %v\nstderr:\n%s", tc.name, err, stderr.String())
				}
			case <-time.After(testWaitTimeout):
				_ = cmd.Process.Kill()
				<-waitDone
				waited = true
				t.Fatalf("launch did not finish after ignored %s", tc.name)
			}
			resp := parseLaunchJSON(t, stdout.String())
			rec := f.onlyRecord()
			if rec.Window != resp.Window {
				t.Fatalf("record window = %q, want %q", rec.Window, resp.Window)
			}
		})
	}
}

func TestLaunchSignalWhileWindowOpens(t *testing.T) {
	t.Parallel()
	signals := []struct {
		name string
		sig  os.Signal
	}{
		{name: "SIGINT", sig: syscall.SIGINT},
		{name: "SIGTERM", sig: syscall.SIGTERM},
		{name: "SIGHUP", sig: syscall.SIGHUP},
	}

	for _, tc := range signals {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			_, releaseStopRex := newFIFOGate(t, filepath.Join(f.root, "stop-rex"))
			tryChild, releaseTryChild := newFIFOGate(t, filepath.Join(f.root, "try-child"))
			_ = tryChild
			childPIDFile := filepath.Join(f.root, "rex-child.pid")
			t.Cleanup(func() { killRecordedPID(t, childPIDFile) })

			writeExe(t, filepath.Join(f.binDir, "rex"), `#!/bin/sh
set -eu
while [ "$#" -gt 0 ]; do
    case "$1" in
        -S) shift 2 ;;
        --autostart=*) shift ;;
        *) break ;;
    esac
done
sub="${1:-}"
[ "$#" -gt 0 ] && shift
case "$sub" in
    whoami)
        printf '{"session_id":"session:test","block_id":"block:test"}\n'
        ;;
    window)
        case "${1:-}" in
            new)
                while [ "$#" -gt 0 ]; do
                    case "$1" in
                        --) shift; break ;;
                        *) shift ;;
                    esac
                done
                (
                    exec 3< "$FIXTURE_DIR/try-child"
                    : > "$FIXTURE_DIR/try-child-waiting"
                    read -r _ <&3 || true
                    "$@" >/dev/null 2>&1 || true
                    : > "$FIXTURE_DIR/child-done"
                ) </dev/null >/dev/null 2>&1 &
                echo $! > "$FIXTURE_DIR/rex-child.pid"
                : > "$FIXTURE_DIR/opening"
                read _ < "$FIXTURE_DIR/stop-rex" || true
                ;;
            ls)
                printf '{"windows":[]}\n'
                ;;
            *)
                exit 1
                ;;
        esac
        ;;
    *)
        exit 1
        ;;
esac
`)

			cmd := exec.Command(binaryPath, "launch", "--host", "local", "--stage", "build", "--item", "sig")
			cmd.Dir = f.repoDir
			cmd.Env = f.buildEnv()
			cmd.Stdin = strings.NewReader("Signal while window opens.\n")
			if err := cmd.Start(); err != nil {
				t.Fatalf("start launch: %v", err)
			}
			waitDone := make(chan error, 1)
			go func() { waitDone <- cmd.Wait() }()
			waited := false
			t.Cleanup(func() {
				_ = cmd.Process.Kill()
				releaseStopRex()
				releaseTryChild()
				if !waited {
					select {
					case <-waitDone:
					case <-time.After(testWaitTimeout):
					}
				}
			})

			waitForCondition(t, "rex window open to block and wait for child release", func() bool {
				_, openingErr := os.Stat(filepath.Join(f.root, "opening"))
				_, waitingErr := os.Stat(filepath.Join(f.root, "try-child-waiting"))
				return openingErr == nil && waitingErr == nil
			})

			if err := cmd.Process.Signal(tc.sig); err != nil {
				t.Fatalf("send %s: %v", tc.name, err)
			}

			select {
			case err := <-waitDone:
				waited = true
				if err == nil {
					t.Fatalf("expected non-zero exit after %s", tc.name)
				}
			case <-time.After(testWaitTimeout):
				_ = cmd.Process.Kill()
				<-waitDone
				waited = true
				t.Fatalf("launch did not exit within %s after %s", testWaitTimeout, tc.name)
			}

			tmpEntries, err := os.ReadDir(f.tmpDir)
			if err != nil {
				t.Fatalf("readdir tmpdir: %v", err)
			}
			if len(tmpEntries) > 0 {
				t.Fatalf("prompt file survived %s in TMPDIR: %v", tc.name, tmpEntries)
			}
			if _, err := os.Stat(f.windowsDir()); !os.IsNotExist(err) {
				entries, _ := os.ReadDir(f.windowsDir())
				if len(entries) > 0 {
					t.Fatalf("signal left state records: %v", entries)
				}
			}

			releaseTryChild()
			waitForFile(t, filepath.Join(f.root, "child-done"))
			if f.readLog("pi.log") != "" || f.readLog("prompt.md") != "" {
				t.Fatalf("agent started despite %s removing prompt file", tc.name)
			}
		})
	}
}

func TestLaunchSignalAfterWindowOpenStopsPromptly(t *testing.T) {
	f := newFixture(t)
	f.setEnv("SUBAGENT_STARTUP_POLLS", "1")
	f.setEnv("SUBAGENT_POLL_MS", "1500")
	marker := filepath.Join(f.root, "confirming-start")
	wrapRexOnBlock(t, f, fmt.Sprintf(": > %q", marker))

	cmd := exec.Command(binaryPath, "launch", "--host", "local", "--stage", "build", "--item", "startup-sig")
	cmd.Dir = f.repoDir
	cmd.Env = f.buildEnv()
	cmd.Stdin = strings.NewReader("Signal after window opens.\n")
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
			t.Fatalf("expected non-zero exit after SIGTERM after window open; stderr:\n%s", stderr.String())
		}
		if recs := f.readRecords(); len(recs) != 1 {
			t.Fatalf("expected the opened window record to remain after SIGTERM, got %+v", recs)
		}
	case <-time.After(testWaitTimeout):
		_ = cmd.Process.Kill()
		<-waitDone
		waited = true
		t.Fatalf("launch did not stop within %s after SIGTERM after window open; stderr:\n%s", testWaitTimeout, stderr.String())
	}
}

func TestWaitAndCloseStopOnSignal(t *testing.T) {
	t.Parallel()
	t.Run("wait stops on SIGTERM", func(t *testing.T) {
		f := newFixture(t)
		f.setEnv("SUBAGENT_WAIT_POLL_MS", "10000")
		f.seedRecord("", stateRecord{
			Window: "win-sig",
			Block:  "blk-sig",
			Name:   "subagent-adhoc-sig",
			Item:   "sig",
			Caller: "recado://local/manager",
			CWD:    f.repoDir,
			Report: filepath.Join(f.repoDir, ".agents", "reports", "sig.md"),
		})

		cmd := exec.Command(binaryPath, "wait", "win-sig")
		cmd.Dir = f.repoDir
		cmd.Env = f.buildEnv()
		if err := cmd.Start(); err != nil {
			t.Fatalf("start wait: %v", err)
		}

		waitForCondition(t, "wait to poll rex", func() bool {
			return strings.Contains(f.readLog("rex.log"), "block call -b blk-sig process")
		})

		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("send SIGTERM: %v", err)
		}
		waitDone := make(chan error, 1)
		go func() { waitDone <- cmd.Wait() }()
		select {
		case err := <-waitDone:
			if err == nil {
				t.Fatalf("expected non-zero exit from wait on SIGTERM")
			}
		case <-time.After(testWaitTimeout):
			_ = cmd.Process.Kill()
			<-waitDone
			t.Fatalf("wait did not stop within %s after SIGTERM", testWaitTimeout)
		}
	})

	t.Run("close stops on SIGTERM", func(t *testing.T) {
		f := newFixture(t)
		_, releaseStopRex := newFIFOGate(t, filepath.Join(f.root, "stop-rex"))
		stubPIDFile := filepath.Join(f.root, "closing-rex.pid")
		t.Cleanup(func() { killRecordedPID(t, stubPIDFile) })
		f.seedRecord("", stateRecord{
			Window: "win-sig",
			Block:  "blk-sig",
			Name:   "subagent-adhoc-sig",
			Item:   "sig",
			Caller: "recado://local/manager",
			CWD:    f.repoDir,
			Report: filepath.Join(f.repoDir, ".agents", "reports", "sig.md"),
		})
		writeExe(t, filepath.Join(f.binDir, "rex"), `#!/bin/sh
set -eu
while [ "$#" -gt 0 ]; do
    case "$1" in
        -S) shift 2 ;;
        --autostart=*) shift ;;
        *) break ;;
    esac
done
case "${1:-}" in
    block) printf '{"last_exit":null}\n' ;;
    window)
        [ "${2:-}" = "close" ] || exit 1
        echo $$ > "$FIXTURE_DIR/closing-rex.pid"
        : > "$FIXTURE_DIR/closing"
        read _ < "$FIXTURE_DIR/stop-rex" || true
        ;;
    *) exit 1 ;;
esac
`)

		cmd := exec.Command(binaryPath, "close", "win-sig")
		cmd.Dir = f.repoDir
		cmd.Env = f.buildEnv()
		if err := cmd.Start(); err != nil {
			t.Fatalf("start close: %v", err)
		}
		waitDone := make(chan error, 1)
		go func() { waitDone <- cmd.Wait() }()
		waited := false
		t.Cleanup(func() {
			_ = cmd.Process.Kill()
			releaseStopRex()
			if !waited {
				select {
				case <-waitDone:
				case <-time.After(testWaitTimeout):
				}
			}
		})

		waitForFile(t, filepath.Join(f.root, "closing"))
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatalf("send SIGTERM: %v", err)
		}
		select {
		case err := <-waitDone:
			waited = true
			if err == nil {
				t.Fatalf("expected non-zero exit from close on SIGTERM")
			}
		case <-time.After(testWaitTimeout):
			_ = cmd.Process.Kill()
			<-waitDone
			waited = true
			t.Fatalf("close did not stop within %s after SIGTERM", testWaitTimeout)
		}
	})
}

func TestLaunchPlacement(t *testing.T) {
	t.Parallel()
	t.Run("placement wait refuses launch before opening window", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.setEnv("SYSCTL_LOAD1", "12.00")
		pf.failSSHTarget("vieitesrpi")

		_, stderr, code := pf.runWithStdin("Build it.\n",
			"launch", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "wait:")
		assertNotContains(t, pf.readLog("rex.log"), "window")
		if _, err := os.Stat(pf.windowsDir()); !os.IsNotExist(err) {
			t.Fatalf("placement refusal must not create state dir %s", pf.windowsDir())
		}
	})

	t.Run("placement error exits non-zero and opens no window", func(t *testing.T) {
		pf := newPlaceFixture(t)
		if err := os.Remove(filepath.Join(pf.binDir, "rex")); err != nil {
			t.Fatalf("remove rex: %v", err)
		}
		pf.setEnv("PATH", pf.binDir)

		_, stderr, code := pf.runWithStdin("Build it.\n",
			"launch", "--stage", "build", "--item", "widget")
		if code == 0 {
			t.Fatalf("expected non-zero exit")
		}
		assertContains(t, stderr, "rex not found")
	})

	t.Run("placement chooses local and launches here", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.failSSHTarget("vieitesrpi")

		stdout, stderr, code := pf.runWithStdin("Build via placement.\n",
			"launch", "--stage", "build", "--item", "placed-local")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		resp := parseLaunchJSON(t, stdout)
		if resp.Window != "win-1" || resp.Block != "blk-1" {
			t.Fatalf("unexpected launch response: %+v", resp)
		}
		assertContains(t, pf.readLog("ssh.log"), "vieitesrpi")
	})

	t.Run("placement chooses remote host and launches on it", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.setEnv("SYSCTL_LOAD1", "12.00")
		workRepo := filepath.Join(pf.home, "work")
		initGitRepo(t, workRepo)
		installStageSkills(t, pf.remoteHomeDir)
		writeExe(t, filepath.Join(pf.remoteBinDir, "mise"), "#!/bin/sh\nprintf '%s\\n' \"$*\" >> \"$FIXTURE_DIR/mise.log\"\n")

		stdout, stderr, code := pf.runWithStdin("Build on rpi.\n",
			"launch", "--stage", "build", "--item", "placed-rpi", "--cwd", workRepo)
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		resp := parseLaunchJSON(t, stdout)
		wantWT := filepath.Join(pf.remoteHomeDir, "personal", "work-"+resp.Name)
		assertContains(t, pf.readLog("ssh.log"), "vieitesrpi")
		assertContains(t, pf.readLog("ssh.log"), "worktree add")
		rexLog := pf.readLog("rex.log")
		assertContains(t, rexLog, "rpi window new -s session:remote-subagents "+resp.Name+" -c "+wantWT)
		rec := pf.onlyRecord()
		if rec.Host != "rpi" {
			t.Errorf("record Host = %q, want rpi", rec.Host)
		}
		if rec.Main != workRepo {
			t.Errorf("record Main = %q, want %q", rec.Main, workRepo)
		}
	})

	t.Run("explicit --host local skips placement", func(t *testing.T) {
		pf := newPlaceFixture(t)
		pf.setEnv("SYSCTL_LOAD1", "12.00")

		stdout, stderr, code := pf.runWithStdin("Build locally despite overload.\n",
			"launch", "--host", "local", "--stage", "build", "--item", "explicit-local")
		if code != 0 {
			t.Fatalf("exit = %d, want 0; stderr:\n%s", code, stderr)
		}
		resp := parseLaunchJSON(t, stdout)
		if resp.Window != "win-1" {
			t.Fatalf("unexpected launch response: %+v", resp)
		}
		if pf.readLog("ssh.log") != "" {
			t.Fatalf("explicit --host local should not run placement ssh probe; log:\n%s", pf.readLog("ssh.log"))
		}
	})
}

func TestLaunchRecoversKilledLockHolder(t *testing.T) {
	if os.Getenv("SUBAGENT_TEST_HOLD_LOCK") == "1" {
		lockPath := os.Getenv("SUBAGENT_TEST_LOCK_PATH")
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			os.Exit(2)
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			os.Exit(3)
		}
		fmt.Println("LOCKED")
		select {}
	}

	f := newFixture(t)
	lockPath := filepath.Join(f.stateDir, "subagent", "launch.lock")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("mkdir lock dir: %v", err)
	}

	holder := exec.Command(os.Args[0], "-test.run=^TestLaunchRecoversKilledLockHolder$")
	holder.Env = append(os.Environ(),
		"SUBAGENT_TEST_HOLD_LOCK=1",
		"SUBAGENT_TEST_LOCK_PATH="+lockPath,
	)
	stdoutPipe, err := holder.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	if err := holder.Start(); err != nil {
		t.Fatalf("start holder: %v", err)
	}
	defer func() {
		if holder.Process != nil {
			_ = holder.Process.Kill()
			_ = holder.Wait()
		}
	}()

	buf := make([]byte, 32)
	n, err := stdoutPipe.Read(buf)
	if err != nil || !strings.Contains(string(buf[:n]), "LOCKED") {
		t.Fatalf("holder did not acquire lock: n=%d err=%v out=%q", n, err, string(buf[:n]))
	}

	type launchOut struct {
		stdout string
		stderr string
		code   int
	}
	done := make(chan launchOut, 1)
	go func() {
		so, se, c := f.runWithStdin("Wait for dead lock.\n",
			"launch", "--host", "local", "--stage", "build", "--item", "lock-recover")
		done <- launchOut{so, se, c}
	}()

	// Kill the lock holder; kernel releases flock and launch should proceed.
	if err := holder.Process.Kill(); err != nil {
		t.Fatalf("kill holder: %v", err)
	}
	_ = holder.Wait()

	res := <-done
	if res.code != 0 {
		t.Fatalf("launch exit = %d, want 0; stderr:\n%s", res.code, res.stderr)
	}
	resp := parseLaunchJSON(t, res.stdout)
	if resp.Window != "win-1" {
		t.Fatalf("unexpected window %q", resp.Window)
	}
}

func TestLaunchStateRecordStoresPlainStageAndAxis(t *testing.T) {
	f := newFixture(t)

	stdout, stderr, code := f.runWithStdin("Review quality.\n",
		"launch", "--host", "local", "--stage", "review", "--axis", "quality", "--item", "widget")
	if code != 0 {
		t.Fatalf("review launch exit = %d, stderr:\n%s", code, stderr)
	}
	reviewResp := parseLaunchJSON(t, stdout)

	stdout, stderr, code = f.runWithStdin("Adhoc task.\n",
		"launch", "--host", "local", "--item", "adhoc-task", "--harness", "pi")
	if code != 0 {
		t.Fatalf("adhoc launch exit = %d, stderr:\n%s", code, stderr)
	}
	adhocResp := parseLaunchJSON(t, stdout)

	entries, err := os.ReadDir(f.windowsDir())
	if err != nil {
		t.Fatalf("readdir windows: %v", err)
	}
	byWindow := make(map[string]stateRecord)
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(f.windowsDir(), entry.Name()))
		if err != nil {
			t.Fatalf("read state %s: %v", entry.Name(), err)
		}
		var rec stateRecord
		if err := json.Unmarshal(data, &rec); err != nil {
			t.Fatalf("unmarshal state %s: %v", entry.Name(), err)
		}
		byWindow[rec.Window] = rec
	}

	revRec, ok := byWindow[reviewResp.Window]
	if !ok {
		t.Fatalf("missing state record for review window %s", reviewResp.Window)
	}
	if revRec.Stage != "review" || revRec.Axis != "quality" {
		t.Errorf("review record stage/axis = %q/%q, want \"review\"/\"quality\"", revRec.Stage, revRec.Axis)
	}

	adhocRec, ok := byWindow[adhocResp.Window]
	if !ok {
		t.Fatalf("missing state record for adhoc window %s", adhocResp.Window)
	}
	if adhocRec.Stage != "" || adhocRec.Axis != "" {
		t.Errorf("adhoc record stage/axis = %q/%q, want \"\"/\"\"", adhocRec.Stage, adhocRec.Axis)
	}

	lsOut, lsErr, lsCode := f.run("ls")
	if lsCode != 0 {
		t.Fatalf("ls exit = %d, stderr:\n%s", lsCode, lsErr)
	}
	assertContains(t, lsOut, "review quality")
	for _, line := range strings.Split(strings.TrimSuffix(lsOut, "\n"), "\n") {
		if strings.Contains(line, adhocResp.Name) {
			fields := strings.Fields(line)
			if len(fields) < 2 || fields[1] != "-" {
				t.Errorf("adhoc ls row = %q, want stage column \"-\"", line)
			}
		}
	}
}

func TestLaunchSucceedsWithBashLockDirectoryPresent(t *testing.T) {
	f := newFixture(t)
	bashLockDir := filepath.Join(f.stateDir, "subagent", "lock")
	if err := os.MkdirAll(bashLockDir, 0o755); err != nil {
		t.Fatalf("mkdir bash lock dir: %v", err)
	}

	stdout, stderr, code := f.runWithStdin("Launch alongside bash lock dir.\n",
		"launch", "--host", "local", "--stage", "build", "--item", "lockdir")
	if code != 0 {
		t.Fatalf("launch exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	resp := parseLaunchJSON(t, stdout)
	if resp.Window != "win-1" {
		t.Fatalf("unexpected window %q", resp.Window)
	}
}

func TestLaunchTagEscapingInRecadoCommands(t *testing.T) {
	f := newFixture(t)
	item := "a\"b$c`d\\e"
	stdout, stderr, code := f.runWithStdin("Check tag escaping.\n",
		"launch", "--host", "local", "--stage", "build", "--item", item)
	if code != 0 {
		t.Fatalf("launch exit = %d, want 0; stderr:\n%s", code, stderr)
	}
	resp := parseLaunchJSON(t, stdout)
	prompt := f.readLog("prompt.md")

	wantRawTag := "[" + resp.Name + " · " + item + " · build]"
	assertContains(t, prompt, wantRawTag)

	wantEscapedTag := `[` + resp.Name + ` · a\"b\$c\` + "`" + `d\\e · build]`
	var foundSend, foundAsk bool
	for _, line := range strings.Split(prompt, "\n") {
		if strings.HasPrefix(line, `recado send "$RECADO_MANAGER" --kind complete`) {
			foundSend = true
			assertContains(t, line, `"`+wantEscapedTag+` TASK COMPLETE: <one line>"`)
		}
		if strings.HasPrefix(line, `recado ask "$RECADO_MANAGER"`) {
			foundAsk = true
			assertContains(t, line, `"`+wantEscapedTag+` QUESTION: <question>"`)
		}
	}
	if !foundSend || !foundAsk {
		t.Fatalf("missing recado commands in prompt (send=%v ask=%v):\n%s", foundSend, foundAsk, prompt)
	}
}

func TestLaunchRefineRunsStagesProfile(t *testing.T) {
	f := newFixture(t)
	stagesOut, stagesErr, stagesCode := f.run("stages")
	if stagesCode != 0 {
		t.Fatalf("stages exit = %d, stderr:\n%s", stagesCode, stagesErr)
	}
	var wantHarness, wantModel, wantEffort string
	for _, line := range strings.Split(strings.TrimSuffix(stagesOut, "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 7 && fields[0] == "refine" && fields[1] == "harness" && fields[3] == "model" && fields[5] == "effort" {
			wantHarness = fields[2]
			wantModel = fields[4]
			wantEffort = fields[6]
			break
		}
	}
	if wantHarness == "" || wantModel == "" || wantEffort == "" {
		t.Fatalf("could not parse refine row from stages output:\n%s", stagesOut)
	}

	_, stderr, code := f.runWithStdin("Refine the code.\n",
		"launch", "--host", "local", "--stage", "refine", "--item", "ref-prof")
	if code != 0 {
		t.Fatalf("launch exit = %d, stderr:\n%s", code, stderr)
	}
	assertContains(t, stderr, fmt.Sprintf("harness %s model %s effort %s", wantHarness, wantModel, wantEffort))
	assertContains(t, f.readLog(wantHarness+".log"), "--model="+wantModel)
}

func TestLaunchRelativeXDGStateHomeWritesUnderHome(t *testing.T) {
	f := newFixture(t)
	f.setEnv("XDG_STATE_HOME", "relative/state")

	stdout, stderr, code := f.runWithStdin("Relative XDG.\n",
		"launch", "--host", "local", "--stage", "build", "--item", "rel-xdg")
	if code != 0 {
		t.Fatalf("launch exit = %d, stderr:\n%s", code, stderr)
	}
	resp := parseLaunchJSON(t, stdout)

	if _, err := os.Stat(filepath.Join(f.repoDir, "relative")); !os.IsNotExist(err) {
		t.Fatalf("relative XDG_STATE_HOME created directory under cwd: %v", err)
	}
	entries, err := os.ReadDir(f.windowsDir())
	if err != nil {
		t.Fatalf("readdir HOME windows dir %s: %v", f.windowsDir(), err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 state record under %s, got %d: %v", f.windowsDir(), len(entries), entries)
	}
	lsOut, lsErr, lsCode := f.run("ls")
	if lsCode != 0 {
		t.Fatalf("ls exit = %d, stderr:\n%s", lsCode, lsErr)
	}
	assertContains(t, lsOut, resp.Name)
}

func TestLaunchSIGPIPEStderrLeavesNoPromptFile(t *testing.T) {
	f := newFixture(t)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("close pipe reader: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })

	cmd := exec.Command(binaryPath, "launch", "--host", "local", "--stage", "build", "--item", "sigpipe")
	cmd.Dir = f.repoDir
	cmd.Env = f.buildEnv()
	cmd.Stdin = strings.NewReader("No stderr reader.\n")
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = w
	if err := cmd.Start(); err != nil {
		t.Fatalf("start launch: %v", err)
	}
	_ = w.Close()
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	select {
	case err := <-waitDone:
		if err == nil {
			t.Fatalf("expected non-zero exit when stderr pipe is closed")
		}
	case <-time.After(testWaitTimeout):
		_ = cmd.Process.Kill()
		<-waitDone
		t.Fatalf("launch did not exit when stderr pipe is closed")
	}
	assertContains(t, f.readLog("rex.log"), "whoami")
	tmpEntries, err := os.ReadDir(f.tmpDir)
	if err != nil {
		t.Fatalf("readdir tmpdir: %v", err)
	}
	if len(tmpEntries) > 0 {
		t.Fatalf("stderr SIGPIPE left prompt files in TMPDIR: %v", tmpEntries)
	}
	if recs := f.readRecords(); len(recs) != 0 {
		t.Fatalf("expected no state records, got %+v", recs)
	}
}

func TestLaunchSignalWhileReadingStdin(t *testing.T) {
	f := newFixture(t)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	t.Cleanup(func() {
		_ = w.Close()
		_ = r.Close()
	})

	cmd := exec.Command(binaryPath, "launch", "--host", "local", "--stage", "build", "--item", "stdin-sig")
	cmd.Dir = f.repoDir
	cmd.Env = f.buildEnv()
	cmd.Stdin = r
	if err := cmd.Start(); err != nil {
		t.Fatalf("start launch: %v", err)
	}
	_ = r.Close()

	writeDone := make(chan error, 1)
	go func() {
		_, err := w.Write(bytes.Repeat([]byte("a"), 512*1024))
		writeDone <- err
	}()
	select {
	case err := <-writeDone:
		if err != nil {
			t.Fatalf("write stdin: %v", err)
		}
	case <-time.After(testWaitTimeout):
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("launch did not read stdin within %s", testWaitTimeout)
	}

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("send SIGTERM: %v", err)
	}
	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	select {
	case err := <-waitDone:
		if err == nil {
			t.Fatalf("expected non-zero exit after SIGTERM while reading stdin")
		}
	case <-time.After(testWaitTimeout):
		_ = cmd.Process.Kill()
		<-waitDone
		t.Fatalf("launch did not stop within %s on SIGTERM while reading stdin", testWaitTimeout)
	}
}

func TestLaunchSignalWhileWaitingForLock(t *testing.T) {
	f := newFixture(t)
	lockPath := filepath.Join(f.stateDir, "subagent", "launch.lock")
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

	watcher := newLineWatcher("waiting for another launch to finish")
	cmd := exec.Command(binaryPath, "launch", "--host", "local", "--stage", "build", "--item", "lock-sig")
	cmd.Dir = f.repoDir
	cmd.Env = f.buildEnv()
	cmd.Stdin = strings.NewReader("Wait for launch lock.\n")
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
			t.Fatalf("expected non-zero exit after SIGTERM while waiting for lock; stderr:\n%s", watcher.String())
		}
		if strings.Contains(watcher.String(), "has held") {
			t.Fatalf("launch failed by lock timeout instead of SIGTERM:\n%s", watcher.String())
		}
		if !strings.Contains(watcher.String(), "context canceled") {
			t.Fatalf("launch did not exit from SIGTERM while waiting for lock; stderr:\n%s", watcher.String())
		}
	case <-time.After(testWaitTimeout):
		_ = cmd.Process.Kill()
		<-waitDone
		waited = true
		t.Fatalf("launch did not stop within %s on SIGTERM while waiting for lock; stderr:\n%s", testWaitTimeout, watcher.String())
	}
}

func TestCloseInterruptedDuringGraceSendsNoFurtherSignals(t *testing.T) {
	f := newFixture(t)
	wt := filepath.Join(f.root, "wt")
	createWorktree(t, f.repoDir, wt, "wt")

	readyFile := filepath.Join(f.root, "stubborn.ready")
	gotIntFile := filepath.Join(f.root, "got.int")
	gotTermFile := filepath.Join(f.root, "got.term")
	gotUsr1File := filepath.Join(f.root, "got.usr1")
	_, releaseStubbornGate := newFIFOGate(t, filepath.Join(f.root, "stubborn.gate"))
	script := fmt.Sprintf(
		`trap ': > %q' INT; trap ': > %q; exit 1' TERM; trap ': > %q' USR1; echo $$ > %q; while :; do read -r _ < %q || true; done`,
		gotIntFile, gotTermFile, gotUsr1File, readyFile, filepath.Join(f.root, "stubborn.gate"),
	)
	stubborn := startProcInDir(t, wt, "bash", "-c", script)
	_ = waitForPIDFile(t, readyFile)
	t.Cleanup(releaseStubbornGate)

	f.seedRecord("", stateRecord{
		Window: "win-1",
		Block:  "block-1",
		Name:   "subagent-build-grace",
		Item:   "grace",
		Caller: "recado://local/manager",
		CWD:    wt,
		Host:   "local",
	})
	f.setRexProcessBlock("block-1", fmt.Sprintf(`{"last_exit":null,"child":{"pid":%d}}`, stubborn.pid))
	f.setEnv("SUBAGENT_REAP_GRACE_MS", "5000")
	f.setEnv("SUBAGENT_REAP_POLL_MS", "20")

	cmd := exec.Command(binaryPath, "close", "win-1")
	cmd.Dir = f.repoDir
	cmd.Env = f.buildEnv()
	if err := cmd.Start(); err != nil {
		t.Fatalf("start close: %v", err)
	}

	waitForFile(t, gotIntFile)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("send SIGTERM: %v", err)
	}

	waitDone := make(chan error, 1)
	go func() { waitDone <- cmd.Wait() }()
	select {
	case err := <-waitDone:
		if err == nil {
			t.Fatalf("expected non-zero exit when close is interrupted during grace period")
		}
	case <-time.After(testWaitTimeout):
		_ = cmd.Process.Kill()
		<-waitDone
		t.Fatalf("close did not exit within %s after SIGTERM", testWaitTimeout)
	}

	if err := syscall.Kill(stubborn.pid, syscall.SIGUSR1); err != nil {
		t.Fatalf("interrupted close terminated child process before grace period ended: %v", err)
	}
	waitForFile(t, gotUsr1File)
	if _, err := os.Stat(gotTermFile); !os.IsNotExist(err) {
		t.Fatalf("interrupted close sent SIGTERM to child process before grace period ended")
	}
	if !stubborn.alive() {
		t.Fatalf("interrupted close killed child process before grace period ended")
	}
}
