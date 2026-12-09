# Usability rules

Each rule ends with its check: a script field, the cold walk, or the screenshot. A script field past its budget is `proven`; a screenshot-only verdict is `judged`.

## Journeys

- **Short path:** the optimal path is at most the essential steps plus one. Each extra step is friction, unless it guards an irreversible action. *Check: journey table.*
- **Findable path:** the cold walker reaches the goal within the optimal path plus two, with no backtrack. Each hesitation, backtrack, or wrong guess is friction at that step. *Check: walk.*
- **User's words:** the control for the next step carries the words the walker looked for, or a close synonym. *Check: walk, "looked for" vs ARIA name.*
- **Common case first:** fields default to the most common value, and the most frequent action is the one most visible on the screen. *Check: walk, screenshot.*
- **Primary action in view:** the action that moves the journey forward is visible at first paint without scrolling, on desktop and mobile. *Check: screenshot.*
- **Safe undo:** irreversible actions ask for confirmation or offer undo; every error message names how to recover. *Check: walk.*

## Layout and alignment

- **Shared edges:** items in one group share a left edge, centre, or right edge (rows: top, centre, or bottom). Offsets of 1–4 px read as mistakes; intentional offsets are 8 px or more. *Check: `misaligned`, `textEdges`.*
- **Grouping by space:** gaps inside a group are smaller than gaps between groups, and spacing values come from a small scale. *Check: screenshot.*
- **Fits the viewport:** nothing scrolls sideways or gets cut off at 390 px or 1280 px wide. Truncated text keeps its full value reachable (tooltip, expand, or detail view). *Check: `horizontalOverflow`, `clipped`.*

## Hierarchy and text

- **One entry point:** each screen has one most prominent heading or element, and at most four text levels. *Check: `textStyles`, screenshot.*
- **Distinct ranks:** secondary text differs from primary text in at least two of size, weight, and colour. Two styles within 2 px of size, the same weight, and similar colour read as one rank by mistake: merge them or separate them. *Check: `nearDuplicateStyles`.*
- **Readable secondary text:** every text reaches 4.5:1 contrast (3:1 at 24 px, or 18.66 px bold). *Check: `lowContrast`.*
- **Meaning beyond colour:** state carried by colour also has text, an icon, or a shape. *Check: screenshot.*

## Feedback and state

- **Instant acknowledgement:** every action shows a visible response within 100 ms; work over 1 s shows progress. *Check: walk, [`../web-perf/VERIFY.md`](../web-perf/VERIFY.md).*
- **Complete states:** empty, loading, and error states exist, and each tells the user the next action. *Check: walk, feature map.*
- **Where am I:** the current location, selection, and mode are always visible. *Check: screenshot.*
- **Explained limits:** a disabled control shows why it is disabled and how to enable it. *Check: screenshot.*

## Input

- **Target size:** targets are at least 24×24 CSS px. Undersized with `spacingOk: false` is proven friction; undersized primary actions are judged friction even with spacing. Touch primary actions reach 44×44 px. *Check: `smallTargets`.*
- **Keyboard complete:** every journey completes with the keyboard alone, with a visible focus ring at each stop. *Check: walk driven by keys.*

## Start and speed

- **Fast to usable:** web, `timeToUsableMs` ≤ 1000 on desktop and ≤ 2500 with `--mobile`. TUI and interactive CLI, median ≤ 200 and p95 ≤ 500. Loading budgets (LCP, INP, CLS) belong to `web-perf`. *Check: `timeToUsableMs`.*
- **Usable while loading:** the shell and the primary action render first; the rest streams in after without moving what is already there. *Check: screenshots at `timeToUsableMs` and after settle.*

## Terminal UIs and CLIs

- **Discoverable keys:** the screen shows the main keybindings (footer or status line) or a `?` that lists them. *Check: final screen.*
- **Fits 80x24:** at 80x24 no line wraps or is cut. *Check: `fullWidthLines` > 0 is a candidate; confirm on the final screen.*
- **Consistent exits:** `Esc` or `q` backs out one level everywhere, and `Ctrl-C` exits cleanly with the terminal restored. *Check: walk.*
- **Readable in both themes:** dimmed or coloured secondary text stays readable on dark and light terminals. *Check: final screen under both.*
- **Helpful CLI:** `--help` shows usage with one example; an error names the fix; default output is for humans, with a flag for machine output. *Check: walk.*
