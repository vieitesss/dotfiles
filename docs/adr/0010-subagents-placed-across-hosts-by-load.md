# Subagents are placed across Hosts by measured load and memory

A Subagent may run on any Host: the local machine or a recado machine.
`subagent-place` reads each Host's load, memory, temperature and open
Subagents and names the Host for the next one, or says to wait.
`subagent launch` asks it when no `--host` is given, and prepares the
worktree on a remote Host over SSH, creating the repo there by push if it
is missing. Placement only reads; everything that changes a Host's state
stays in `subagent`. This replaces [ADR 0007](0007-bash-launcher-rex-only.md)'s
"local only" clause; the rest of 0007 holds.

A Host takes another Subagent when load1 per core, counting launches of the
last two minutes as +1 each, is at most 0.75, its temperature is under 75 °C
where readable, and its memory left after a 15% reserve covers every open
Subagent's unspent budget plus a new one. The budget is 1 GB per Subagent, from
a forge-view `bun run check` that took 675 MB at peak on the rpi, plus a
~120 MB harness. A Subagent is charged its budget minus the RSS its process tree
already holds, because available memory already shows a running gate.
`floor(cores / 1.5)` is a Host's preferred count: Hosts under it are chosen
first, and memory decides how far past it a Host can go. `subagent cap` is gone.

## Considered options

- **A fixed cap per Host (Mac 2, rpi 2).** Rejected: the rpi had over 4 GB free
  and idled while the Mac's gates timed out at load1 19.6 (forge-view #65).
- **Charge every Subagent the full budget.** Rejected: it counts a running gate
  twice, once in available memory and once in the budget, so it is strictest
  exactly when a Host is busiest.
- **Learn each repo's peak with a background sampler.** Rejected for now: gate
  processes exit in under a minute, so it needs a resident sampler. A heavier
  repo raises the one constant instead.
- **One `subagent-host` script that places, launches, fetches and cleans.**
  Rejected: it mixes deciding with acting. Placement stays testable from fake
  `uptime`/`free`/`vm_stat` output, and `subagent` stays the only writer of
  Host state.

## Consequences

- A remote Host needs Rex, recado and its harness hooks, the dotfiles skills,
  `mise`, and SSH from the Manager's machine.
- The Manager gets work back with `subagent fetch`; `close` refuses to remove a
  remote worktree whose branch hasn't been fetched.
- `subagent ls` asks every Host over SSH, so an unreachable Host shows up as
  unreachable rather than as zero Subagents.
- The 1 GB budget is forge-view's. A repo with heavier gates needs it raised.
- Subagent records stay on the launching machine; a remote Host holds only the
  worktree and its Rex window. `subagent ls` lists another Manager's remote
  Subagents on a Host as `untracked`, and `fetch`/`close` work only from the
  machine that launched.
