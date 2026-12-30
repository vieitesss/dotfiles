# Look

## The look round

1. Pick **six story moments**: before the product, its arrival, the best line, the hardest place to show, the payoff, the end card.
2. Draw them in **three looks that differ in kind** (material, light, how the world is built), not in accent colour. Same moments, same framing, so the user compares looks and nothing else.
3. Draw fast: HTML or SVG screenshots at 1920x1080 are fine, using only what the film can do ([`bloodshot.md`](bloodshot.md)): flat and gradient fills, soft glows, extruded sides, type.
4. Fix what fails the frame rules below before anyone sees it, then compose **one sheet**, a numbered row per look, plus each look's frames at full size.

A single unclear moment gets the same treatment later: three stills of that moment, solved three ways, before the film changes.

When the user points at a reference video, take the quality they name (its simplicity, its rhythm) and leave its style.

## Frame rules

- **One hero**, large. Everything else is smaller, dimmer or later.
- **Mostly neutral.** At least 85% near-neutral pixels; the accent under 5% and only for its one meaning. Check the accent against the characters' own colours: a product orange beside an orange character means nothing.
- **One visual language.** Line weight, corner radius, light direction and typeface are shared by everything in the film.
- **Legible on a phone.** Text meant to be read is at least 28 px at 1080p; lines 44 px and up; headlines 90 px and up. Smaller text is texture.
- **Clear space.** Words stay off faces and borders. Named things stay whole in frame, inside a 5% margin, also at the far end of a camera move.
- **Postable.** Any settled frame could be shared alone.

## 2D with depth

One light from the top left; an extruded side in a darker tone of the same hue, its offset shifting as the character turns; a soft contact shadow that shrinks as it rises; words that scale up as they come closer. `block` and `glow` in the starter film do this.

**Characters from logos:** `scripts/icon.py` turns SVG logos into shapes that squash, turn and extrude. Keep the silhouette and colours; put the face where the logo already suggests one (a hole, a screen, a prompt). Give each a stable place on screen and its name on first appearance. Expressions are eyes, brows and mouth: calm, talking, lost, surprised, happy, smug, shouting, flat.

## Motion

- **Contact makes it real.** Anticipate, travel fast, squash on impact (`ring`), settle. The thing that was hit reacts, and so does its neighbour's gaze.
- Entrances 300–600 ms with a long tail, exits 200–300 ms, siblings 40–80 ms apart. Vary entrances by role: thrown, dropped, typed, opened, grown.
- **Eyes lead.** Characters look at the action a moment before it happens. Idle ones breathe and blink; they do not hop.
- **The camera moves on events and rests while people read.** Each scene has at least one move with a purpose: push in on the one who acts, follow the message, pull back to reveal a place. A rest over 3 s is a decision written in the plan.
- **Scenes turn into each other:** the camera travels, a character shrinks into its row, a pane opens. Full-screen wipes reset the viewer's place.
- Text that is being read moves less than 7 px a frame. Text and its panel move as one piece. Technical text arrives clean, without scramble effects.
