# Stills mode

Posters, thumbnails, social graphics, carousel pages and key frames. The words are always a real text layer; the picture under them comes from code or an image model.

## Steps

1. **Brief:** subject, platform and size, the words that must appear (verbatim), the one hero. Work in the skill's output folder: finals in `stills/`, prompts and candidates in `work/generated/`.
   **Gate:** size, hero and the exact copy are written down.
2. **Style:** pick a saved style prompt from [`style-prompts.md`](style-prompts.md) (or one the user saved). One style per series.
   **Gate:** the style prompt and its palette roles are named.
3. **Prompt:** the style prompt verbatim + one subject sentence + the text budget below. Save each prompt as `work/generated/<name>.prompt.txt`.
4. **Generate** the picture: in code for anything made of shapes, type or an existing film's characters (a Bloodshot still with `HD=1 film.sh look`, or HTML); illustration and texture come from an image model, because drawn-by-code illustration looks like clip art. Generate with the user's image tool (or hand them the saved prompts when the agent cannot reach it). Keep 2–4 candidates.
5. **Overlay** the real text in code: an HTML page or design canvas file at the target size, with the generated image as background and the words set in the brand fonts, then screenshot it at 1x and 2x.
   **Gate:** every word on the final image came from the overlay or the model's text budget, and reads correctly letter by letter.
6. **Check** the final at phone size (downscale to about one third): one hero, every line legible, palette roles honored.

## Text budget

- The model renders at most **1 headline of up to 5 words** and **up to 4 short labels**. Quote each exactly in the prompt.
- Everything else is overlay: generate **empty named panels** ("an empty rounded card labelled area at the top right") and set the words afterwards, or ask for a second edit with the quoted text.
- Every prompt carries the negative constraints: no small text, no fake UI microcopy, no garbled or invented letters, no watermark.

## Style-prompt pattern

A saved style is style-only, reusable across subjects:

```
<medium and rendering>. Palette: <hex = semantic role, ...>. Lighting: <...>.
Background: <...>. Typography treatment: <...>. Panels: <opaque empty panels ...>.
Avoid: <negative constraints>.
```

Each image adds **one subject sentence**. Color always means something: teal `#14B8A6` = system or input path, orange `#F97316` = human decision or action path, applied the same way in every image of a series.

## Series consistency (Google Flow)

- Save the style as a custom style or style pack; add ingredients (logo, mascot, product shot) and one or two golden reference images.
- Repeat the invariants (palette, panel treatment, line weight) in every prompt; the model forgets between generations.

## Diagrams

A flow diagram reads as a cycle at a glance:

- Connectors are heroes: thick lines, clear arrowheads, tokens travelling along them (in video, a draw-on plus a moving token).
- The return path runs along the outer edges, visible, never hidden behind panels.
- A pretty interface is not a diagram: if the eye cannot trace start → end → back, redraw.

## Sizes

| Use | Size |
|---|---|
| LinkedIn feed, max height | 4:5, 1080x1350 |
| Square post | 1:1, 1080x1080 |
| LinkedIn landscape / link card | 1.91:1, 1200x627 |
| Carousel (PDF) | 1080x1350 per page |
| Video poster or thumbnail | the video's canvas |
