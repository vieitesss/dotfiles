---
name: subagents
description: Launch one or more Subagents in their own Rex windows — either for a Manager Stage or ad-hoc on any supported harness, model, and thinking effort — exchange messages over recado, and close them.
---

Launch each Subagent in its own Rex window. Message it over recado until you
accept its report, then close its window.

Always use `subagent` and `recado` even if your harness has its own built-in
subagent, swarm, or messaging tools (such as `agy`'s `invoke_subagent`, `swarm`,
or `send_message`).

`subagent` is a link in `~/.local/bin`. Without it, run
`bash ~/.agents/skills/subagents/scripts/subagent` instead.

## Harnesses

`recado` and `subagent` work across four harnesses once `recado skill setup`
has installed each harness's hooks or shim (for `agy`,
`~/.gemini/config/hooks.json` and `~/.gemini/config/skills/recado`).
`subagent launch` trusts the Subagent's workspace for `agy` with
`--settings '{"trustedWorkspaces":["<cwd>"]}'` (session-only, never saved),
using the workspace path on the Host when `--host` is given:

| Harness    | `--model` format                        | `--effort` flag passed                |
| ---------- | --------------------------------------- | ------------------------------------- |
| `pi`       | `<provider>/<model>`                    | `--thinking <effort>`                 |
| `agy`      | `<model>` (e.g. `gemini-4-neon-high`)   | none: the model id carries the effort (`--mode auto`) |
| `claude`   | alias (`opus`, `sonnet`) or full id     | `--effort <effort>` (`--permission-mode auto`) |
| `opencode` | `<provider>/<model>` (or `#variant`)    | none (encode variant in `--model` if supported) |

- `subagent`, `recado`, `gh`, and commands targeting sibling worktrees (`git`
  or package-manager commands outside the main checkout) reach state outside
  the workspace. On a sandboxed Harness such as `agy`, run those commands
  outside the sandbox directly rather than retrying after a sandbox denial.

## Launch

```bash
subagent stages                  # each Stage: harness, model, effort, fallback, and skills

subagent launch [--stage STAGE [--axis AXIS]] --item ITEM [--cwd DIR] \
  [--harness HARNESS] [--model ROLE|MODEL] [--effort EFFORT] < BRIEF_FILE
```

- `--stage` picks the Stage's skills, role prompt, and default Model profile
  (`subagent stages` lists all Stages, including `retro`). Omit `--stage` for
  an ad-hoc Subagent with no Stage skills injected (defaults to the `builder`
  profile unless overridden).
- `--axis` applies to `--stage review` only: `spec`, `quality`, or `break`.
  The `quality` axis runs the `review` skill's Standards and Debt briefs in one
  session. The `break` axis loads `interrogate` instead of `review`.
- `--item` names the Work Item or ad-hoc task. Leave the Stage name out:
  `batch`, not `batch-review`.
- `--cwd` defaults to the current directory. Create the worktree first and pass
  its path.
- `--harness` overrides the harness: `pi`, `agy`, `claude`, or `opencode`.
- `--model` accepts either a role (`builder`, `writer`, `critic`) to swap the
  whole Model profile (harness, model, and effort), or a harness-appropriate
  model id to override only the model.
- `--effort` overrides the thinking effort: `off`, `minimal`, `low`, `medium`,
  `high`, `xhigh`, or `max`. Explicit `--harness` and `--effort` override even
  when `--model ROLE` is also passed.
- Before it opens a window, `launch` runs a cheap preflight for the resolved
  harness: `agy usage` for a quota the account has already spent. A failed
  preflight switches the launch to the Stage's **fallback** profile and prints
  one line with the reason and the switch, or, when the Stage has no fallback,
  exits non-zero with the reason. `stages` prints each Stage's fallback (`-` for
  none). Only the `writer` role has one — `claude` / `claude-opus-5-5` /
  `medium`, the owner's choice when the `agy` Gemini quota ran out — so `write`
  and `retro` fall back. The fallback switches the harness and the model and
  keeps an explicit `--effort`, which is yours. A `--harness` or a model id
  given with `--model` never falls back: it refuses, so a choice of yours is
  never silently replaced. `--model` with a role name only loads a profile, so
  that profile's fallback still applies. A fallback is recorded where you read
  it: the launch line gains
  `"fallback":{"from":"HARNESS/MODEL/EFFORT","to":...,"reason":...}`, so the
  switch is visible to a Manager reading only stdout. Claude's folder trust is not preflighted:
  `~/.claude.json` does not say which folders Claude will accept, and `wait`
  catches the prompt when it appears.
- The brief goes on stdin; an empty one is refused. The launcher adds the tag,
  report path and recado commands.

To run multiple Subagents in parallel, call `subagent launch` once per Subagent
with a distinct `--item` and keep each returned `name` and `window`.

Example ad-hoc launches:

```bash
subagent launch --item cmp-claude --harness claude --model opus --effort high < brief.md
subagent launch --item cmp-agy --harness agy --model gemini-4-neon-high < brief.md
subagent launch --item cmp-pi --harness pi --model github-copilot/gpt-6.2-sol --effort high < brief.md
subagent launch --item cmp-oc --harness opencode --model anthropic/claude-sonnet-4-5 < brief.md
```

Launch prints JSON `{name, window, block, report}`, plus `fallback`
(`{from, to, reason}`, `HARNESS/MODEL/EFFORT`) when a preflight switched the
launch to a fallback profile. Keep `name` and `window`.
`report` is `.agents/reports/<item>-<stage>[-<axis>].md` (or
`.agents/reports/<item>.md` for ad-hoc launches) in the main checkout, suffixed
`-r2`, `-r3`, ... automatically if a prior report already exists. Stage reports
include "Choices made" and "Pre-existing" sections; Build reports include the
scoped test and lint gate commands and outputs behind their outcome.

Launch exits non-zero before anything runs when a Stage's skill is not
installed for `--cwd`, when `--harness`, `--model`, or `--effort` is invalid, or
when the resolved harness fails its preflight. It also exits non-zero when the
agent dies in its first 3 seconds, and prints the window's tail, or when it
cannot confirm that the brief was read. So a launch that exits 0 delivered the
whole brief. A launch that fails after its window opened leaves the window open:
run `subagent close WINDOW` before you relaunch.

## Messages

Every message from a Subagent starts with its tag:
`[subagent-<stage>-<pid> · <item> · <stage>[ <axis>]]` for Stage launches, or
`[subagent-adhoc-<pid> · <item>]` for ad-hoc launches. Use it to tell which
Subagent and task the message concerns.

- `TASK COMPLETE: <summary>`: the task is done. Read the report file for detail.
- `QUESTION: <question>`: the Subagent waits for your answer. Reply with
  `recado reply ID "ANSWER"`, using the ID from the question.

Send a follow-up with `recado send NAME "MESSAGE"`, using the `name` from
launch. Each follow-up earns a fresh TASK COMPLETE.

## Waiting

After a launch or a message, end your turn. The Subagent's next message
resumes you and is the only signal to act on. Check `recado inbox` only on
session start, after compaction, or on a user-initiated turn — never in empty
poll loops, and never by reading another Subagent's session status.

Each launched Subagent gets `$RECADO_MANAGER` in its environment, and its
prompt's `recado send` / `recado ask` commands reference `"$RECADO_MANAGER"` so
it never has to copy a UUID. To guard against a Subagent writing its report and
going idle without waking you, you can run `subagent wait WINDOW|NAME [--idle-seconds N]`
(default 60; `NAME` is the `name` launch prints) as a background command: it exits 0 with
`{"window","name","report","reason","env_problems"}` once the report file is non-empty and
either a completion message is in `recado inbox`, the process has exited, or
the agent has stayed `idle` in `recado agents` for `N` seconds. `env_problems`
counts the non-empty lines under the report's `## Environment problems` heading,
the fixed heading every Stage report carries (`none` under it when empty), and is
0 when the heading is missing: recurring friction reaches you without opening the
report.

A Subagent can stall on an approval only the user can give. It waits in its
window: tell the user to answer it there.

`wait` also returns early with `"reason":"harness-error"` and the matching
`"line"` when the window's final screen shows a harness error no Subagent will
get past: a quota or rate limit, a provider or network failure, or Claude's
folder-trust prompt. It reports the error even when the process has also exited, because the screen
says why it never wrote a report. Only the end of the visible screen is matched,
and only on a line the harness itself printed — agy's own quota sentence,
Claude's trust prompt, or a provider failure pi, claude, or opencode frames with
`Error:` or `API Error:`. Ordinary work that merely contains one of those words,
such as a passing test named `test_api_error_mapping`, keeps the wait going.
`"line"` appears on a harness-error result only.

Before the report exists, `wait` also returns with `"reason":"stalled"` when no
file in the Subagent's worktree (outside `.git` and `node_modules`) has changed
for `--stall-seconds` (default 1200; `0` turns it off). That is a Subagent stuck in one tool call, such as a test that loops
forever: it prints nothing new and never goes idle. Look at its window before
closing it, since a long read with no edits also ends this way.

## Fetch and Close

Once you accept the report, fetch a remote Subagent's work with
`subagent fetch NAME`. That fetches its branch from its Host's worktree into
the local main checkout as a local branch of the same name, and copies the
report from the Host to the local report path launch printed. It never
force-updates a diverged local branch: it refuses with the reason. On a local
Subagent it says so and exits 0.

Then run `subagent close WINDOW|NAME|recado://HOST…/<name>`. That can come
right after TASK COMPLETE. `close` resolves a window id, Subagent name, or a
recado address's last path segment; an unresolved target exits non-zero
(`no Subagent or window named X`) and leaves every record untouched.
`recado://HOST/<name>` is accepted for a known remote Host; unknown hosts are
rejected.

`close` also stops what the Subagent left running: the processes still alive in
its window's process tree, with a working directory inside its worktree — the
git worktree of the launch directory, so a launch from a subdirectory still
covers the whole worktree — get SIGINT, then SIGTERM after 3 seconds if they are
still there, and each is printed with its pid and command. A process that moves
out of the worktree during those 3 seconds is printed, never signalled. Anything
else in that worktree — another Subagent, your own checks — is left alone, and
so is a Subagent launched in the main checkout, where `close` says it is not
reaping. If Rex refuses the close, `close` prints the error, keeps the record
and stops nothing.
On a remote Subagent, `close` closes its window through `rex -S HOST`, then
removes the remote worktree and branch. While the branch has commits not in
the local repo, it refuses that removal, keeping the worktree, the branch and
the record, and says what is left: run `subagent fetch NAME`, then `close`
again. The window still closes.
A window that is already gone still closes cleanly. The tree is what Rex
reports, so a process reparented to init before `close` runs is not in it and
survives: that leftover is a known limit, not a reaping bug.

## Open Subagents and Placement

```bash
subagent ls              # every open Subagent: Stage, item, worktree, Host, and who launched it
```

`ls` reads what each launch recorded and Rex's live windows: every record whose
agent block is still alive, plus any Rex window titled `subagent-*` with no
record, flagged `untracked`, then every Host in `machines.toml` over ssh, each
row tagged with its Host. An unreachable Host prints one line,
`HOST unreachable`, and `ls` still exits 0. It answers "how many are open, and
whose" across every Manager. Never count `recado agents` output: it lists
agents from other projects too. A Subagent whose agent exited drops off.
`brief unread` on a row means its launch has not confirmed the brief.

Without `--host`, `subagent launch` asks `subagent-place` which Host takes the
next Subagent, by measured load and memory; `docs/adr/0010-subagents-placed-across-hosts-by-load.md`
has the rule. `--host HOST` skips Placement. It applies to Stage and ad-hoc
launches alike. When no Host takes another Subagent, `subagent-place` exits
non-zero with a `wait` reason: launch prints that reason, exits non-zero, and
opens no window. Treat the refusal like a Subagent still running: end your
turn, and launch again once a place frees. When none of the open ones is
yours, nothing of yours will wake you, so start one background command that
exits when a place frees, then end your turn:

```bash
until subagent-place >/dev/null; do sleep 30; done
```
