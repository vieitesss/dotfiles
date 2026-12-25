---
name: trailblaze
description: Grow an unclear idea into a working app from a living map on the issue tracker. Grill to draw the map, then grill, prototype or build one item at a time. Can start from existing issues.
disable-model-invocation: true
---

# Trailblaze

An idea has a **destination** but no clear path. Draw a first **map** in a
grilling session, then clear it one **item** at a time. Building starts as
soon as one item is decided, while the rest of the map is still open: what
runs today informs what gets decided tomorrow.

## The map

The map shows the thing as it will be once built: its **elements** (modules,
screens, services, stores, outside systems) and the relations between them,
new and existing side by side. It is an issue labelled `trailblaze:map`, and is
what a new session reads first.

```markdown
## Destination

A Rex client written in Blood, with its own window

## Elements

- ⚫ **Rex server** (system): Runs the sessions and terminals
- 🟢 **Stream** (worker): Live terminal output
  - reads from → **Socket**
- ⚫ **Socket** (worker, changes): WebSocket over a Unix socket
  - connects to → **Rex server**
- 🔵 **Window** (screen): Shows one live terminal → #15
  - draws output from → **Stream**
  - 🟡 Which GPU library? (one-way)
- 🔵 **Tab bar** (screen): Switches between terminals
  - part of → **Window**
- ⚪ **Notifications**

## Decisions

- **Stream** (two-way, assumed): <what was chosen, over what, and why>

## Next

- Window, which GPU library: grill (#16)
- Tab bar, switch terminals: build
  - touches: **Tab bar**, **Stream**, **Socket**, **Rex server**

## Done

- #14 Stream, live output: works for one terminal; reconnecting is left to Socket
  - touches: **Stream**, **Socket**, **Rex server**
```

Each top-level line under **Elements** is one element, with a unique name and a
few words on what it does:

- ⚫ **already there**: in the codebase, or an outside system, before this map.
  Add `(changes)` when the work will alter it.
- 🟢 **built**: made by this map, and running.
- 🔵 **to build**: decided.
- 🟡 **undecided**: whether or how it should exist is an open question.
- ⚪ **fog**: suspected, too vague to ask about yet.

After the name, in brackets, goes its **kind**, which picks its row in the
drawing, from what the user sees down to what the work stands on. With
`changes`, write `(worker, changes)`. Only fog can go without one.

- `screen`: the user sees or touches it: a window, a page, a widget, a command.
- `worker`: does something out of sight: a module, a service, a scheduled job.
- `store`: holds things: a database, files, a repo, saved history.
- `system`: outside this work and used by it: an OS service, an API, hardware.

Indented under it:

- `<verb> → **<element>**`: a relation, worded so the line reads as a sentence.
- `part of → **<element>**`: it belongs to that element and has the same kind, so
  it is drawn inside it. Anything else that sounds like containment, such as
  running inside a host, is an ordinary relation.
- `🟡 <question>`: an open question about the element. Once answered, replace it
  with an entry in **Decisions**. Add `(one-way)` when it is a one-way door.

An element with no relations is one you can't place yet. Add its relations when
they become clear.

A **Decisions** entry starts with the exact name of its element, then the kind
of door and who decided: `user` or `assumed`.

A **Done** entry is one finished item: its issue, its name and its conclusion in
one line. The full conclusion lives in that issue.

A build in **Next** has a `- touches: **<element>**, …` line under it, naming
every element its slice runs through; it moves to **Done** with the item. The
drawing lights up that path when the user picks the slice. A slice that skips a
row the item should reach is not vertical yet: widen it, or say why.

A map can have **sources**: ordinary issues that asked for the work before the
map did. Cite one as `(#12)` in the element's description, the question or the
decision it led to; `→ #12` is only for maps. Read an item's sources before
working on it.

### Growing it

Start with only the elements the destination needs, and the existing ones they
touch. Find those in the code. Add elements, relations and detail as decisions
or results raise them, so the user watches the thing take shape.

When an element needs more detail than one box can show, give it its own map: a
sub-issue with the same label and layout, linked at the end of its line with
`→ #<issue>`. The main map stays the overview.

### Keeping it current

The map is live: whoever runs the session, `/trailblaze` or a Manager on any
other work, updates it as soon as something on it stops being true, whatever
the cause. Each event is its own update, made before the next piece of work
starts:

| What happened | On the map |
| --- | --- |
| Work on an element merged | 🔵 → 🟢 once all that was decided for it runs; drop `(changes)` once no change to it is left. Otherwise keep the status and put what is left in **Next** |
| An item finished | Move it from **Next** to **Done**, with its conclusion and the `touches` it really had |
| A question was answered, or a door settled or reversed | Replace the question with a **Decisions** entry, correct what it touched, and move the element to the status it now has |
| The code turned out different from the map, or a new part, relation or question appeared | Correct or add it |
| An element was renamed, split, merged or dropped | Change it and every line that names it |
| Built work was reverted or found not to work | 🟢 → 🔵, or 🟡 when its design is open again, with the repair in **Next** |
| Existing code now needs altering, bugs included | Add `(changes)` and the work in **Next** |

Update the map that holds the element, which may be a linked one, and the main
map too when its own line for that element changes. Only the session the user
talks to edits the map; a Subagent reports what changed.

### Editing it

1. Fetch the current body into a temporary file; the user or another session
   may have edited it.
2. Change only the lines that changed. Renaming an element means renaming it in
   every relation and decision that mentions it.
3. Run `scripts/draw-map --check <file>` and fix what it reports.
4. Publish the file as the issue's body, then draw the map.

### Drawing it

`scripts/draw-map <issue>`, in this skill's folder, draws a GitHub map and the
maps it links to as one HTML page and prints its path. Pass `--open` the first
time in a session: it opens the page unless a tab already has it, from this
session or another. After that, draw without it; the open tab picks up each
redraw when the user returns to it. Always open the map through `--open`, which
is what checks for the tab. For another tracker, use `draw-map --json` (run `draw-map` for
its usage).

### Issue tracker

When `ISSUE_TRACKER.md` exists in this skill's folder, follow it for every
issue operation. Otherwise use GitHub through `gh`.

When the user names a different tracker, write that file from what they tell
you: which repos or projects it covers, and how to create, read, update, label,
link, comment on and close an issue. Ask for whatever is missing. Update it when they
correct you, and delete it when they go back to GitHub.

## Doors

Every decision is a door:

- **Two-way**: cheap to walk back, such as a layout, a name or an internal
  structure. Choose, record it as `assumed`, and keep building. Ask when it
  turns on the user's taste or intent.
- **One-way**: costly to walk back, such as a stored data format, a public
  interface, a core dependency or a security model. The user decides, in a
  grilling session, before anything is built on it.

When unsure, treat it as one-way. Look for a way to make a one-way door
two-way, such as a thin seam around a dependency, and offer it.

Installing software, spending money or changing anything outside the repo is
always the user's call.

## Domain model

The map closes when the work is done; the glossary, the ADRs and the coding
standards stay with the code. Read the ones that exist before grilling or
building, and use their terms for the map's elements.

Run the `domain-modeling` skill in every session, alongside `/grilling` or
`/prototype` too, as soon as:

- a term is coined, sharpened or used against the glossary;
- a door is settled or reversed: its **Decisions** entry stays on the map, and
  it also gets an ADR when it passes that skill's ADR test;
- a rule for the code is agreed.

Commit what the user approves before the session ends, so the next one reads it.

## Sessions

One session does one thing: draws the map, or works one item. The map and the
item's issue carry everything to the next session, so write down there whatever
it will need.

End each session by telling the user to start a new one, with the exact command:
`/trailblaze #<map>`, plus the item you suggest next. If they ask for another
item here, recommend the new session and let them choose.

A session given a map reads it and goes to **Work an item**. If it was given an
item too, that is the pick.

## Draw the map

When the work already has issues, follow [`ADOPT.md`](ADOPT.md) to draw the map
from them. Otherwise:

1. Run a `/grilling` session, **breadth-first**, on the destination and the big
   areas under it. Go as deep as those need. Questions inside one area wait
   until its item comes up, when there is something running to judge them by.
2. The session is done when the destination is agreed, every big area is on the
   map as an element, and at least one item can be worked now.
3. Create the map issue, draw it, and check the session's terms and decisions
   against **Domain model** for any not yet recorded. Then suggest the first
   item and end the session.

## Work an item

1. **Pick** the item with the user: offer 2-3 from **Next**, each with what it
   would settle or make work, and your recommendation. Prefer whatever gets
   something running soonest, or settles the riskiest unknown. An item left in
   progress comes first.

   The item needs an issue of its own. Use its source when that asks for this
   item and nothing more; otherwise create a sub-issue of the map saying what the
   item settles or makes work. Cite it in the item's **Next** line.
2. **Clear it** by its kind:
   - **Grill**: it is a one-way door, or depends on the user's intent. Run
     `/grilling` on this item until it is settled.
   - **Prototype**: it is easier to judge by seeing or trying. Use the
     `/prototype` skill, then record the verdict as a decision.
   - **Build**: it is decided. Implement it as the Manager: read
     `../manager/SKILL.md` and follow it for the whole build, however small. The
     user picking the item is their go-ahead; only they can invoke that skill,
     so read the file instead. Its goal is this item as a **vertical slice**: a
     narrow, complete path through every layer that the user can run. This is
     real code that later slices extend. Give it the item's issue, its sources
     and the decisions that bind it, and have Subagents bring back any one-way
     door as a Question. Run the slice yourself before showing it.
   - **Research**: it waits on a fact. Find it yourself.

   When a one-way door turns up halfway through, stop there and grill it.
3. **Show** the result. For a slice: the command to run, what to read in order
   (`file:line`), and its known limits. Answer the user's questions from the code
   you just built. The item is done when they accept the result.
4. **Finish the map**: it has been updated along the way, so make the item's
   own update from **Keeping it current**, then reread the whole map against
   this result: place what can now be placed, turn any fog that is now clear
   into questions, and refresh **Next**. Check the session's
   terms and decisions against **Domain model** for any not yet recorded.
5. **Conclude the issue**: comment on it and close it. The comment gives the
   outcome, the decisions with their reasons, the commits or pull request, how it
   was checked, and what is left with where it went on the map. Close a source
   the same way once everything it asked for is built.
6. End the session, after the Manager's wrap-up when the item was a build.

If the session has to stop before the item is done, comment on its issue with
what is done, what is left and the branch, and leave it open and in **Next**.

The map is done when, in it and in the maps it links to, every element is built
or already there, no question is open and no `(changes)` is left. Close the map
issues then, each with a conclusion, and offer to close any source still open.
