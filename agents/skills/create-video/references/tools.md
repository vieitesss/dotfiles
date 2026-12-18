# Tool routing

Generate the visual; typeset the words in code. Exact text, UI and logos are always rendered by the composition, because image and video models warp letters. Opus-class models cannot generate raster images, but they are strong at layout, typography and code-rendered graphics: let them own the type and the motion, and let an image model own the pixels.

## Route by material

| Material | Tool | Notes |
|---|---|---|
| UI, diagrams, exact text, data | the renderer (Hyperframes or fframes) | code-rendered, deterministic |
| Backgrounds, illustration, stills | an image model (for example Nano Banana Pro in Google Flow) | empty panels, words overlaid in code ([`stills.md`](stills.md)) |
| Atmosphere, b-roll, no text | image-to-video (for example Veo in Flow) | never for UI, text or logos |
| Key frames, design exploration | an agent design canvas (for example Elyx `.elyx` files) or HTML stills | before animating; checked into the project |
| Real screen recordings | reference only | the composition rebuilds what they show |

- LLM-drawn SVG illustration is a trap: the result looks clip-art. Diagrams of boxes, arrows and connectors are fine in code; illustration comes from an image model or the source's own assets.
- Generated assets live under `work/generated/` with the prompt that made each one next to it (`<name>.prompt.txt`), then are copied into the composition's assets.
- Paid or account-bound generation (Flow credits, API calls) is an approval item; without access, ask the user to generate from the saved prompts, or fall back to code-rendered backgrounds.

## Choose the renderer

| Content | Renderer |
|---|---|
| real HTML/CSS, web UI, site or app flows, captured pages, terminals | Hyperframes |
| SVG geometry, typography, shaders, charts, many deterministic variants | fframes |

- An existing composition fixes the renderer; the brief records that as the reason.
- **One renderer per composition.** Mixed content goes to Hyperframes; fframes embeds footage or screenshots only, and those are footage, not native UI.
- An explicit `--renderer` is respected. Forcing fframes onto a web UI means the brief states the limits: screenshots or rebuilt SVG, no live DOM or CSS.
- No renderer is assumed faster; benchmark the target scene if speed decides.
- An unavailable engine gets an actionable setup request (exact commands, approval asked); the run waits for it, and any engine switch is announced and approved first.
