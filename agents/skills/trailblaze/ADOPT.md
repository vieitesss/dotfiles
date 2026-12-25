# Adopt existing issues

Turn issues the user is already working from into a map. They become its
**sources**: they stay open until their work is done, with their text and
discussion as they are, and the map points back at them. An issue describes
work; the map describes the thing that work produces, so translate each issue
instead of listing it.

## 1. Gather

Agree on the set with the user: issue numbers, a label, a milestone or a parent
issue. Read each one whole: body, comments, sub-issues, linked pull requests and
branches. Follow the issues they link to, and offer the related ones for the
set. If one is already a `trailblaze:map`, extend that map instead of making a
second.

Done when the user has agreed the set and you have read every issue in it.

## 2. Compare with the code

Issues go stale. For each one, find what is already merged, what is in progress
on a branch or pull request, and what no longer applies. Where the issue and the
code disagree, the code says what exists.

Done when every issue is marked done, in progress, not started or obsolete, with
the commit, branch or code that shows it.

## 3. Translate

Draft the map body in a temporary file, citing sources as SKILL.md describes:

| In the issues | On the map |
| --- | --- |
| The goal they share | **Destination** |
| A part that exists and the work will alter, bugs included | ⚫ `(changes)` |
| A new part, with its design agreed | 🔵 |
| A new part, with its design open | 🟡 with its questions |
| Work these issues already merged | 🟢, or ⚫ if it only altered an existing part |
| A choice made in the text or comments | **Decisions**: `user` if the user made or accepted it, otherwise `assumed` |
| An unanswered question or a disagreement | 🟡 question under its element |
| A vague wish | ⚪ |
| "Blocked by" | A relation if one part uses the other; otherwise the order of **Next** |
| Work in progress | First in **Next**, naming its branch or pull request |

Several issues may land on one element, and one issue may spread over several.
An `assumed` one-way door goes back to being a `(one-way)` question.
An epic with enough detail for its own map gets one, linked from the main map;
the epic itself stays a source.

Give every element its kind, and every build in **Next** its `touches` line.

Done when `scripts/draw-map --check` passes and every issue in the set is either
cited in the draft or on a list of those left out, each with its reason: done,
obsolete, duplicate or outside the destination.

## 4. Settle with the user

Show the draft Destination, where each issue landed (`#12 → Window, Stream`),
the list left out, and any issues that contradict each other. Then run the
`/grilling` session from **Draw the map**, only on what the issues leave open:
usually the destination, the contradictions and the gaps between issues. Keep
what they already settle.

If the issues share no destination, say so and propose one map per group.

Then create the map issue, draw it, and suggest the first item: work in progress
comes first unless the map shows it rests on an open one-way door. Check the
terms and decisions settled here against **Domain model** in SKILL.md for any not
yet recorded.

Drawing the map leaves the sources untouched. Offer to close the ones that are done, obsolete or
duplicates, and close only those the user approves, each with a comment giving
the reason and the evidence from step 2. The rest close as their items are
concluded. Then end the session.
