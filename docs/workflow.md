# Agent workflow

How a goal moves from the user's request to a changed, reviewed branch. Terms
are defined in [GLOSSARY.md](../GLOSSARY.md). The decisions behind this shape
are [ADR 0006](adr/0006-manager-always-delegates.md),
[ADR 0009](adr/0009-review-quality-axis.md),
[ADR 0010](adr/0010-subagents-placed-across-hosts-by-load.md),
[ADR 0011](adr/0011-subagent-is-a-stage-instance.md), and
[ADR 0012](adr/0012-one-go-binary-on-rex.md).

## Flow

Rounded boxes run in the Manager's own session. Hexagons are Subagents: each
is a fresh session for one Stage of one Work Item, started by
`recado subagent launch --stage <stage>` in a Rex window on the Host Placement chooses.

```mermaid
flowchart TD
    req([User ready to implement]) --> mgr(["/manager invoked"])
    mgr --> restate(["Restate goal and smallest change<br/>split it into Work Items"])
    restate --> next(["Take the next Work Item"])
    next --> facts{"Needs outside facts?"}
    facts -- yes --> research{{"Research (builder)"}}
    facts -- no --> kind{"Code, prose, or retro?"}
    research --> kind
    kind -- prose --> write{{"Write (writer)"}}
    write --> done
    kind -- retro --> retro{{"Retro (read-only)"}}
    retro --> done
    kind -- code --> build{{"Build (builder)<br/>ends with Verdict"}}
    build --> verdict{"Manager reruns Verdict command<br/>VERIFIED?"}
    verdict -- "NOT VERIFIED / INCONCLUSIVE" --> build
    verdict -- VERIFIED --> refinep{"Build reshaped an existing module?<br/>Skip for new code, hotfixes, small fixes"}
    refinep -- yes --> refine{{"Refine (critic)"}}
    refinep -- no --> review
    refine --> review

    subgraph review [Review: fresh reviewers, one per axis, read-only]
        spec{{"Spec: always"}}
        quality{{"Quality (Standards + Debt): several modules or reshaped"}}
        breakax{{"Break: runtime-behaviour diffs, proof-only"}}
    end

    review --> findings{"Findings?<br/>Manager reruns break commands"}
    findings -- none --> prove(["Manager may run tests and lint"])
    prove --> done
    findings -- "needs the user" --> ask(["Ask the user"])
    ask --> findings
    findings -- "Spec / Quality / Break" --> fixbuild{{"Build: fresh fix round"}}
    fixbuild --> verify{{"Review: at most one<br/>verification round"}}
    verify -- clean --> prove
    verify -- "findings remain" --> followup(["Create one follow-up issue;<br/>block on user if merge-blocking"])

    done(["Work Item done"]) --> more{"More Work Items?"}
    more -- yes --> next
    more -- no --> report(["Decision-first report:<br/>waits, Verdicts, open calls"])
    report --> wrapup(["wrap-up: fold briefs and reports into GLOSSARY,<br/>ADRs, CODING_STANDARDS; delete .agents/ after approval"])
    wrapup --> ship(["Outside /manager: babysit drives PR to merge-ready"])
```

Defaults the flow leaves implicit:

- The Manager is invoked only when the user is ready to implement. Shaping,
  design, diagnosis (including a `usability` audit, whose findings become Work
  Items), planning, and shipping happen outside it. After the
  Manager reports, `babysit` owns shipping the PR through conflicts, review
  threads, and CI.
- Every Build report ends with a Verdict (`VERIFIED`, `NOT VERIFIED`, or
  `INCONCLUSIVE`) backed by a command and its observed output on the real code
  or interface. The Manager reruns that command before accepting the report.
  `INCONCLUSIVE` is not done.
- Review follows Build (and Refine when Refine ran), never Write or Retro. Spec
  always runs. Quality, one reviewer applying the `review` skill's Standards
  and Debt briefs under separate headings, runs in parallel with Spec when the
  change spans several modules or reshapes one. Break runs in parallel for diffs that
  change runtime behaviour; it loads `interrogate`, keeps only findings proven
  by a rerunnable command, and the Manager reruns each finding's command before
  accepting it.
- Every Review brief names the repo's verification skill (`verify-*`) when one
  exists. Spec drives each acceptance criterion through it when the diff
  changes a user-facing surface, and Break exercises the surface through it.
  Without one, Review skips the surface drive and says so, and the Manager's
  report suggests `/create-verification-skill`. A drive that fails because the
  verification skill is stale goes under Pre-existing and becomes a
  `maintain-verification-skill` Work Item.
- Retro runs a read-only retrospective of a session and writes one report; it
  never edits code and skips Review.
- Refine is a standalone `zero-tech-debt` cleanup pass on an existing Work Item
  diff, never a fix round for Review findings. All Review findings (Spec,
  Quality, and Break) go to a fresh Build Subagent.
- Verification after a fix round runs one Review scoped to the original
  findings (never `r3`/`r4` Review rounds); if findings remain, non-blocking
  ones become one follow-up issue before merge, while merge-blocking ones get
  at most one targeted final Build round verified by the Manager (or a
  follow-up issue and a question to the user if any repro still fails).
- Subagent reports include "Choices made" (reversible implementation choices
  the Subagent made with its reason) and "Pre-existing" (one line per problem
  that already behaved the same on the diff base, never reported as a finding
  or fixed in place). The Manager turns "Pre-existing" lines into separate
  follow-up Work Items instead of blocking the merge. Product and irreversible
  choices remain Questions.
- Subagent reports also include "Environment problems": one line per tool,
  command, credential, file, or service that failed or misbehaved during the
  Stage, even when the Subagent worked around it, with the command and its
  output. The summary block counts them. They never block acceptance; the
  Manager uses them as evidence when it offers environment fixes after
  friction, and Retro briefs point at them.
- Every round uses fresh Subagents. A follow-up before the Manager accepts a
  report goes to the same Subagent.
- Work Items on disjoint code run in parallel, each in its own worktree.
  Overlapping Work Items run one after another in one worktree. The Manager
  merges each finished branch.
- At most one Subagent edits a worktree at a time. Read-only Stages (Research,
  Review, Retro) share it.
- Each Stage's default Model profile (harness, model, and thinking effort for
  builder, writer, or critic) is fixed in the Stage and profile tables of
  recado's `internal/launch/catalog/catalog.go`. The Manager keeps those defaults
  unless the user explicitly asks to override `--harness`, `--model`, or
  `--effort`.
- When an open `trailblaze:map` issue covers the work, the Manager updates it
  after every merge, finished Work Item, ruling or discovery that changes
  something on it, before the next Stage. Subagents report such changes and
  never edit the map.
- When a Subagent's report is accepted, the Manager runs `recado subagent fetch NAME`
  and merges branch `NAME` if the Subagent was remote, then closes its window.
- The Manager asks the user instead of looping when a decision belongs to the
  user, when a remaining finding blocks merge after verification, or when
  reviewers disagree with the spec itself.

Some Stage skills (grilling, tdd, review, zero-tech-debt and others) are not in
this repository: they come from the shared checkout at `~/work/prefapp/skills`.
`ls -l ~/.agents/skills` shows which checkout supplies each installed skill, and
`just doctor` reports repo-owned links that dangle.

## Sessions

Every Subagent talks only to the Manager; the user talks only to the Manager.
Sessions hand work over through files: the brief going in on stdin to
`recado subagent launch`, the report coming out at
`.agents/reports/<item>-<stage>[-<axis>].md`, and the diff in the worktree. All messages between the Manager and Subagents
travel over recado, on this Host or across configured remote Hosts.

```mermaid
sequenceDiagram
    actor U as User
    participant M as Manager
    participant L as Reports
    participant B as Subagent: Build
    participant R as Subagent: Refine
    participant V as Subagents: Review

    U->>M: /manager + goal
    M->>U: restate goal and smallest change
    M->>B: recado subagent launch --stage build --item I
    B-->>M: QUESTION (product or irreversible choice)
    M-->>B: answer (or ask the User first)
    B->>L: write build report (Verdict, Choices made, Pre-existing, Environment problems)
    B-->>M: TASK COMPLETE
    M-->>B: follow-up if Verdict rerun fails or INCONCLUSIVE
    B-->>M: TASK COMPLETE
    M->>B: recado subagent fetch NAME + merge (if remote), then recado subagent close WINDOW
    M->>R: recado subagent launch --stage refine (only if Build reshaped an existing module)
    R->>L: write refine report
    R-->>M: TASK COMPLETE
    M->>R: recado subagent fetch NAME + merge (if remote), then recado subagent close WINDOW
    M->>V: recado subagent launch --stage review, one per axis (spec, quality, break)
    V->>L: write findings (break keeps only proven failures)
    V-->>M: TASK COMPLETE
    M->>V: recado subagent close WINDOW
    Note over M: Manager reruns each break command, sends verified findings to a fresh Build, then at most one verification Review
    Note over M: Pre-existing lines become follow-up Work Items, and Manager marks the Work Item done
    M->>U: decision-first report: what waits on user, Work Item Verdicts, calls with pick, evidence, and risk
    Note over U: Outside /manager: run babysit to drive the PR through conflicts, threads, and CI
```
