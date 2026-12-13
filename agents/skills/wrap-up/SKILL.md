---
name: wrap-up
description: "Fold a finished Manager run's briefs and reports into the repo's GLOSSARY, ADRs, and coding standards, file open follow-ups as issues, then delete the run's session files and merged worktrees after the user approves. Use for /wrap-up, when a Manager has no Work Items left, or to clean up a repo's `.agents/` directory."
---

# Wrap-up

Run from the root of the main checkout. Stop if `subagent ls` shows an open
Subagent whose worktree is in this repo.

1. Read every file under `.agents/`.
2. Run the `domain-modeling` skill over them. Keep only facts the current code
   still bears out: domain terms go to `GLOSSARY.md`, decisions that pass its ADR
   test go to `docs/adr/`, rules a reviewer can check in a diff go to
   `CODING_STANDARDS.md`.
3. Collect open follow-ups: Pre-existing lines, unresolved findings, Retro
   actions, and unanswered questions. Drop any that the code or an existing
   issue already covers (`gh issue list --state all --search ...`). File the
   rest as GitHub issues. Without a GitHub remote, list them in step 5 instead.
4. Save session settings the user set, such as the Subagent cap or a Stage's
   model, to memory.
5. Show the user:
   - the diff of the domain files;
   - the issues filed and the memory saved;
   - the deletion list: the untracked files under `.agents/`
     (`git ls-files --others .agents`), plus each worktree whose branch is merged
     into main (`git worktree list`, `git branch --merged main`) and that branch.
6. Wait for the user's approval. Before each removal, resolve the path with
   `realpath` and confirm it is still on the approved list: a file inside this
   repo's `.agents/`, or a worktree path from `git worktree list` other than
   the main checkout. Then commit the domain files on main, remove
   each listed worktree with `git worktree remove` and its branch with
   `git branch -d`, and delete the listed files under `.agents/`.

Never delete a tracked file, a worktree with uncommitted changes, or a branch
not merged into main; name them in the final message.
