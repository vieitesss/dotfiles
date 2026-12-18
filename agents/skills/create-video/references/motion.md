# Motion

The vocabulary the storyboard names and the house mechanics the builder applies. Plan mode reads everything above **House mechanics**; build mode reads it all. Where a renderer guide's defaults differ, this file wins.

## Vocabulary

Every entrance names one technique. Mix them by role; fade-and-rise as the only motion language turns any video into slides.

| Technique | What it is | Reach for it when |
|---|---|---|
| Mask reveal | content appears through a moving mask edge or text line mask | headlines, hero type |
| Clip-path wipe | a shape (bar, circle, diagonal) uncovers the element | panels, images, scene breaks |
| Stagger | siblings arrive in sequence, 40–80 ms apart | lists, cards, grid cells, letters |
| Parallax layers | layers move at different rates as the camera moves | any scene with depth |
| Shared-element morph | one element becomes another, across or within scenes | continuity: card to card, icon to panel |
| Kinetic typography | words move, scale and rearrange as meaning | hooks, claims, punchlines |
| Perspective tilt | rotateX/rotateY at most 6°, settling flat | a UI panel or diagram arriving with weight |
| Rack focus | blur shifts between foreground and background | changing the subject without a cut |
| Gooey / metaballs | SVG filter merges blobs | connection, splitting, playful flows |
| Displacement | a noise map distorts an image in and out | atmosphere, texture, b-roll transitions |
| Draw-on | strokes draw along their path | connectors, arrows, diagrams |
| Simulated interaction | cursor, typing, toggles, state changes | the product in use |

Text in technical diagrams (formulas, labels, check lists) enters clean: row by row, each row landing with its tick. No scramble, glitch or decode effects on formulas or labels; they make the exact words unreadable at the moment they matter.

## Camera

The camera always moves: every beat declares at least one move in the plan and the build implements it. The camera decides where the eye goes, and it is how dead space gets fixed instead of tolerated.

- **Push-in:** scale 1.0 → about 1.06 toward the hero during a transition or beat entry, settling still before reading begins; push in on the part that is acting (a gate while its checks tick).
- **Pull-back:** start tight on a compact layout and widen as elements separate, so the frame stays full.
- **Pan:** travel across a diagram, table or terminal, landing on each part as it matters. Show a large diagram piece by piece; the whole view comes last, if at all.
- **Rack focus (focus shift):** blur the old subject, sharpen the new one.
- **Hold still on reading beats:** camera moves happen during transitions and beat changes, then hold completely still while formulas or labels are read. Never run a slow continuous micro-zoom over readable text: fractional CSS scale makes subpixel antialiasing shimmer.
- **Static** longer than 3 s inside a beat needs a reason written in the plan (a deadpan hold, a reading-heavy beat); the beat still carries a move.
- **Dead space:** a large empty region in a settled frame is a framing bug; reframe with a push-in or pull-back rather than adding filler.
- **Safe margins:** every named element stays fully inside the frame at every moment of a move, not just at the settled end. The camera never pushes an element so that it clips, or so that it covers or overlaps a panel it does not belong to (a thought bubble never sits over the gate).
- **Gentle by default:** moves are gentle push-in, pull-back or pan; anything larger (a whip, a zoom through, a big reframe) needs its reason in the plan.

## Depth

Cheap depth reads as production value: background slowest, cards mid, captions front, each layer moving at its own rate under the same camera move. Add a soft shadow or blur gradient between layers to separate planes.

## Visual language

Every element inherits the scene's style: line weight, fill, corner radius, type family. In a dark precision scene a thought bubble is a thin outline with monospace symbols, not a white cartoon fill. An element drawn in another style needs its reason in the plan's `Visual language` line.

## Hierarchy and legibility

- **One hero per scene** at large scale; everything else supports it (smaller, dimmer or later).
- **28 px minimum** for any readable text at 1080p (scale proportionally for other canvases); smaller text is texture and is styled as texture. Starting sizes at 1920x1080: titles 96–140 px, body 44–60 px, labels 28–36 px, margins 8–10%, about 8 words per line.
- **Too much to show** (a terminal, a table, a long diagram): push the camera into the lines that matter and dim or blur the rest; the full block is texture.
- Content stays inside the 90% action-safe box; key text inside the 80% title-safe box. Vertical keeps content in the middle 80%.

## Transitions

Choreographed, not crossfaded:

- **Shared-element morph:** this scene's card becomes the next scene's card.
- **Whip pan:** a fast camera move with motion blur hides the cut.
- **Mask wipe** in the brand color.
- **Zoom through:** the camera tracks into an element whose fill becomes the next frame.
- **Crossfade only through the background:** old content leaves, the background holds, new content enters. A crossfade between two busy layouts is a muddy double exposure.
- Hard cuts are a tone choice (`chaotic`, `yc-parody`) and land on a beat or a sound.

## House mechanics (build mode only)

Easing is the house style:

| Role | Ease |
|---|---|
| Entrances | `expo.out` |
| Camera moves | `power4.inOut` |
| Exits | an ease-in on the same family as the entrance, faster than it arrived |
| Deliberately playful pops | `back.out`; never the default |
| Elastic | sparingly, one moment per video at most |

- At least one camera move per beat, as declared in the plan; a beat with no move is a build bug.
- Entrances 300–600 ms, exits 200–300 ms; stagger 40–80 ms between siblings; a fast move carries a few pixels of motion blur along its axis.
- Arrive slow, leave clean: long-tailed arrivals, one smooth exit motion.
- Perspective tilt stays at or under 6° and resolves to 0° before the hold.
- Push-in scale stays at or under 1.06 on readable scenes; camera moves ease `power4.inOut` during transitions and settle still before reading beats (no slow continuous zoom over text).
- Parallax rates: background about 0.3x, mid layer 0.6x, front 1x of the camera travel.
- Text is rigid with its panel: a label lives inside its panel's layer and moves with it as one unit, never as its own parallax layer or a separate copy. Doubled, offset or trailing text is a build bug.
- Displacement budget: no text label moves more than ~7 px per frame at delivery resolution. If a morph or transition must travel further, lengthen it or move the camera with it to cut relative displacement.
- Check safe margins across the whole move: at the move's extreme scale and offset every named element is still fully in frame and clear of panels it does not belong to.
- fframes uses springs and `timeline!` instead of named eases: match the curve shape (fast attack, long tail for entrances; symmetric for camera moves) ([`fframes.md`](fframes.md)).
