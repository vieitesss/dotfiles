# Storyboard (plan mode)

`video-plan.md` is the creative contract: what the video must say, show and feel, scene by scene. It names **intent and technique**; the builder turns them into mechanics.

## Handoff posture

The plan writes what a director tells an editor.

- Good: "Mask reveal of the headline, left to right; slow push-in toward the deploy button."
- Good: "The pricing card becomes the next scene's checkout card (shared-element morph)."
- Good: "Use the source's amber-on-charcoal palette and its serif headline."
- Builder's call, absent from the plan: easing names, selectors, HTML structure, runtime libraries, frame-exact durations.

## Template

```markdown
# Video plan: <name>

Goal: <what the viewer knows or does after one viewing>
Audience: <who>
Format: <landscape|vertical|square> <WxH> @ 30 fps   Duration: <s>
Tone: <preset> + <freeform direction> — <one sentence on how it shapes pacing and restraint>
Creative angle: <one sentence: why this video and no other>
Hook (0–2 s): <the opening image, word or motion that earns the rest>
Flow worth showing: <entry → key action → result, or "none: brief-only">
Visual identity: bg <hex>, text <hex>, accent <hex>, display font, body font, strongest source visual
Visual language: <line weight, fills, symbol type, e.g. thin outlines + monospace glyphs>; exceptions: <element — reason, or none>
Semantic color: <color = meaning, e.g. teal = system path, orange = human decision>
Poster beat: <scene and moment>
Share copy (draft): <one sentence>

## Source facts
<quotable copy and claims with origin; assets; screens and flows>

## Audio plan
Music: <mood, tempo, file, source, license, or "none: reason">
SFX: <posture and the moments that earn one>
Voice: <none | script below>
Cue guidance: <measured beats to lock, or "timed to the storyboard">

## Scenes

### S1 · <name> · <start>–<end> s
Hero: <the one element this scene is about>
On screen: "<verbatim copy>" (source | authored)
Camera: <push-in toward X | pull-back to reveal Y | pan from A to B | focus shift from A to B> (at least one move, gentle unless the reason is written; every named element stays fully in frame and clear of other panels throughout; a static hold over 3 s states its reason)
Entrances: <element> — <technique>; <element> — <technique>
Interaction: <cursor, typing, state change, or none>
Transition out: <technique> → S2
Sound: <music role; SFX synced to which visible event>
Hold: longest line <n> words needs <s> s settled; scene gives <s> s
```

## Shape

Default arc: **Hook (2–3 s) → Reveal (2–4 s) → 2–3 highlights → Payoff (2–4 s)**. The payoff is a CTA, result, logo or punchline. A starting shape, not a template; explainers and demos may run longer arcs, but the hook still lands in 2 s.

- Plan the hook first: the first 2 s decide whether anyone keeps watching.
- Clear to a stranger: after one viewing, someone new knows what it is, who it is for, and how to get it. Lead with that, not with how it is built.
- Specific: the project's own copy and claims; generic SaaS phrasing ("streamline your workflow") is banned.
- Funny earns its place: humor comes from the project's own absurdity.
- Long technical content (a diagram, a terminal, a table) is split across beats with the camera walking the viewer through it; never the whole thing at once.
- **Start at rest.** Beat 1 shows the system in its clean initial state (for example short teal load bars, no warnings, no queues). Conflict enters after, as its own named event; it is never present from frame zero.
- **Nothing leaves without a story reason.** An element exits frame only when the story says it leaves. Elements that wait accumulate inside the scene: a stack, a pile, or a queue that is contained in frame. Waiting agents that slide off an edge read as gone, not waiting.
- **Things read as what they are.** A queue reads as accumulation inside the scene: a stack or pyramid that grows and wobbles as work piles up, not decoration; a status is a label or tick, not a vague glow.
- **Every element inherits the visual language.** Annotations, bubbles, icons and callouts use the scene's line weight, fills and type; a different style needs its reason under `Visual language: exceptions`.

## What to show

In preferred order:

1. **A working-app moment** from real routes and components: the product doing its job.
2. **A UI element rebuilt in code**: a hero card, progress meter, stat block.
3. **The core concept animated**, grounded in the idea, not generic motion graphics.
4. **Text-forward**: when the copy is the product, giant display type is the visual.

Stat cards and landing-page heroes get at most one scene, as a frame around the flow. Make the product alive: sequential reveals and simulated interaction (cursor clicks, swipes, typing) are named per scene, never left for the builder to invent.

## Reading floor

Pace comes from motion and cuts, never from pulling text away early.

- A label of 1–3 words stays **settled** (fully on screen, motion done) about 0.8 s.
- A sentence stays settled about 0.3 s per word, at least 1.2 s; the hook line gets the most.
- Fast in, then hold: entrances run snappy; the hold is what makes it read.
- Too much text for the scene length: cut copy or split the scene. A 4 s scene carries 2–3 short reads.
- Sequential text on a fast beat grid (under ~0.6 s apart): snap readable lines to every other beat, or reveal fast and hold the whole set. Accents (dots, glows, ticks) may hit every beat.

## Tones

Presets are defaults; freeform direction ("fake Series A launch from 2016") maps to the nearest preset and is preserved verbatim in the plan.

| Tone | Feel | Scenes | Camera and transitions |
|---|---|---|---|
| `default` | punchy, playful, clean | 4–5 | push-ins, shared-element morphs, brand-color mask wipes |
| `polished` | serious, restrained, premium | 3–4, long holds | slow push-ins, rack focus, crossfade through the background |
| `deadpan` | calm, dry, big empty space | 3–4, 4–7 s each | slow, small moves (a creeping push-in still counts), slow cuts; the pace is the joke |
| `cinematic` | trailer-scale, big type | 4–5 | parallax depth, perspective tilt settling flat, whip pans |
| `chaotic` | fast, loud, ALL CAPS | 6–8, some under 2 s | hard cuts, zoom punches, kinetic type |
| `app-store` | feature cards, clean | 4–6 | pans across cards, clip-path wipes, staggered reveals |
| `yc-parody` | deadpan startup launch played straight (launch videos only) | 4–5, one claim each | hard cuts, one small move per beat |

## Beat planning

Beat-sync claims need measured beats ([`audio.md`](audio.md)). Without them the plan says "timed to the storyboard". With them, the plan names 1–3 major moments to lock (hook hit, reveal, payoff) and the beat windows for sequential reveals; readability wins every conflict with a beat.

## Voice

With `--voice`, the plan holds the narration script under `## Voiceover script`. Narration complements the visuals instead of reading the on-screen text, follows scene pacing and sounds conversational. Scenes are timed to the generated narration afterwards ([`audio.md`](audio.md)).
