package main

import (
	"context"
	"fmt"
	"os"

	"subagent/internal/catalog"
)

const usageText = `Prepare and launch a Subagent in a Rex window.

Usage:
  subagent stages
      Print each Stage with its default harness, model, effort, fallback
      profile, and skills.

  subagent launch [--host HOST] [--stage STAGE [--axis AXIS]] --item ITEM [--cwd DIR]
                  [--harness HARNESS] [--model ROLE|MODEL] [--effort EFFORT] < BRIEF
      Build the prompt, open a Rex window in the caller's session, and print
      {"name", "window", "block", "report"} as JSON. The brief comes on stdin.
      --host runs the Subagent on a recado ssh machine HOST, or local, and
          skips Placement; without it, Placement chooses the Host.
      --stage selects a Stage's skills, role prompt, and default model profile.
          Omit --stage for an ad-hoc Subagent with no Stage skills injected.
      A preflight runs before the window opens: when the resolved harness cannot
      work now (agy quota spent), the launch switches to the Stage's fallback
      profile, or fails with the reason when the Stage has none or the caller
      chose a harness or a model id. A fallback keeps an explicit --effort; a
      role given with --model only loads a profile, so it does not block one.
      A fallback is recorded: the JSON gains
      "fallback":{"from":"HARNESS/MODEL/EFFORT","to":...,"reason":...}.
      --axis is required by --stage review, and rejected otherwise.
      --cwd defaults to the current directory.
      --harness overrides the harness: pi, agy, claude, or opencode.
      --model takes a role (builder, writer, critic) to swap the whole profile,
          or a harness-appropriate model id (e.g. provider/model for pi/opencode,
          gemini-4-neon-high for agy, opus or claude-sonnet-4-6 for claude).
      --effort overrides the thinking effort:
          off, minimal, low, medium, high, xhigh, or max. agy ignores it:
          each agy model id carries its effort (gemini-4-neon-high).
      Runs .agents/worktree-setup if executable; a failing hook stops the launch.

  subagent wait WINDOW|NAME [--idle-seconds SECONDS] [--stall-seconds SECONDS]
      Wait until the window's report file is non-empty and either a completion
      message arrives in recado inbox, the Subagent process exits, or the
      Subagent stays idle in recado agents for SECONDS (default 60), and
      prints {"window", "name", "report", "reason", "env_problems"} as JSON.
      It returns early with reason harness-error and the matching "line" when
      the window's final screen shows a quota, rate-limit, provider, network,
      or folder-trust error on a line the harness itself printed; ordinary
      work that merely contains such a word keeps the wait going. "line" is present for a
      harness-error result only. Before the report exists, it returns with
      reason stalled when no file in the Subagent's worktree has changed for
      --stall-seconds (default 1200; 0 turns it off): a tool call that hangs
      prints nothing and writes nothing, and would otherwise be waited on
      forever. For a remote Subagent the wait asks its Host, polls the remote
      report at most every 5 seconds while the local report is missing, copies
      it again before returning, and uses no stall detection. An unreachable
      Host counts as unknown, like an unreachable Rex.

  subagent fetch NAME
      Fetch a remote Subagent's branch from its Host into the local main checkout
      as a local branch of the same name, and copy its report back. A local
      Subagent says so and exits 0.

  subagent close WINDOW|NAME|recado://HOST/.../<name>
      Close the Subagent's Rex window, then stop the processes the window
      left running in its worktree (SIGINT, then SIGTERM after 3 seconds),
      printing every pid and command it stopped. Only that window's own process tree is stopped.
      A remote Subagent closes through rex -S HOST, then its remote worktree and
      branch are removed; removal is refused while the branch has commits not
      in the local repo or the worktree has uncommitted changes. It does not
      copy the report. recado://HOST/<name> is accepted for a known remote
      Host; unknown hosts are rejected.

  subagent ls
      List every open Subagent on this machine, then every Host in machines.toml
      over ssh: name, Stage (- when ad-hoc), item, window, caller, cwd, and Host.
      Subagents whose agent exited drop off; Rex windows titled subagent-* with
      no record show flagged untracked. An unreachable Host prints
      ` + "`HOST unreachable`" + `, and ls still exits 0.

  subagent place
      Measure the local Host and every ssh Host in machines.toml, print one
      status line per Host, and print the chosen Host or a wait: reason.

REX_BLOCK identifies the caller's Rex terminal (resolved via rex whoami), and recado whoami the caller's address.
`

func die(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "[subagent] "+format+"\n", args...)
	os.Exit(1)
}

func main() {
	if len(os.Args) < 2 || os.Args[1] == "" {
		fmt.Fprint(os.Stderr, usageText)
		os.Exit(2)
	}

	cmd := os.Args[1]
	args := os.Args[2:]

	switch cmd {
	case "stages":
		if len(args) != 0 {
			die("stages takes no arguments")
		}
		if err := catalog.PrintStages(os.Stdout); err != nil {
			die("%v", err)
		}
	case "launch":
		if err := runLaunch(context.Background(), args, os.Stdin, os.Stdout, os.Stderr); err != nil {
			die("%v", err)
		}
	case "wait":
		if err := runWait(context.Background(), args, os.Stdout); err != nil {
			die("%v", err)
		}
	case "fetch":
		if err := runFetch(context.Background(), os.Stderr, args); err != nil {
			die("%v", err)
		}
	case "close":
		code, err := runClose(context.Background(), os.Stderr, args)
		if err != nil {
			die("%v", err)
		}
		if code != 0 {
			os.Exit(code)
		}
	case "ls":
		if len(args) != 0 {
			die("ls takes no arguments")
		}
		if err := runLS(context.Background(), os.Stdout); err != nil {
			die("%v", err)
		}
	case "place":
		if len(args) != 0 {
			die("place takes no arguments")
		}
		code, err := runPlace(context.Background(), os.Stdout)
		if err != nil {
			die("%v", err)
		}
		if code != 0 {
			os.Exit(code)
		}
	case "help", "-h", "--help":
		fmt.Fprint(os.Stdout, usageText)
	default:
		fmt.Fprint(os.Stderr, usageText)
		die("unknown command: %s", cmd)
	}
}
