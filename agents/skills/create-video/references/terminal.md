# Terminal and agent-session demos

For videos that show a terminal: an agent using a tool, a CLI flow, a rehearsed session. Two loops, each with its own gate. Behaviour fixes happen in the **take loop**; wording, layout and timing in the **edit loop**. When the user asks for the video without a real session, skip the take loop and build from the plan.

## Take loop

1. **Expectations:** write `expected.md` (per prompt: the questions the agent asks, the actions it takes, the end state) and `answer-sheet.md` (environment, names, prompts verbatim, one answer for every question the agent may ask). Names are fresh, never existing resources; internal jargon stays out.
   **Gate:** the user approved both files.
2. **Take:** run the real session in a clean terminal window, light theme, not fullscreen; record the screen for reference with ffmpeg; save start and end times. Check tool versions against `answer-sheet.md` first. Answer only from the answer sheet; an uncovered question stops the take and goes to the user. Secrets never go into a prompt. Tear down what the take created unless the user keeps it.
   **Gate:** the take, its transcript path and times are saved; the environment is clean.
3. **Check:** walk the transcript prompt by prompt against `expected.md`. A behaviour difference is fixed in the tool or skill under demo, never hidden by the video; then a new take. Retries, failures and compaction notices inside a good take go to `edit-notes.md` for cutting.
   **Gate:** one take matches `expected.md` for every prompt.

## Edit loop

- **Rebuild in code, from the transcript.** The session's text and times come from the transcript (for Claude Code, `~/.claude/projects/<cwd with slashes as dashes>/<session>.jsonl`); the recording is reference only, because real footage carries too much text and every redaction would need an OCR pass on every frame. Counters (tokens, elapsed time) come from real data, never invented.
- **Simplify:** one step after another; no clock, model name, retries, compaction or failures. The status line shows only what the viewer needs.
- **Legible terminal:** terminal text at 28 px or larger. The camera pushes into the lines that matter (the prompt, the decision, the result) and dims or blurs the rest; long output scrolls as texture while one highlighted line holds the reading floor.
- **Callouts** beside the terminal name what the agent decided and what the tool ran; they enter with a named technique and connect to their line.
- **Scrollback continuity:** a terminal scene carries the visible history of the scenes before it.
- **Diagrams** frame the session (the goal at the start, the result at the end); the middle is the session.
- **Sound:** key clicks synced to typed characters, a soft tick per output block, music ducked under any voice ([`audio.md`](audio.md)).

## Redaction gate

List every real name the video replaces (usernames, org names, hostnames) in `redact.txt` at the output root, one extended regex per line. Then run:

```bash
<skill-dir>/scripts/check-redaction.sh composition redact.txt
```

It also catches cloud ARNs, 12-digit account IDs, CI run URLs and 40-character commit shas. **Gate:** it prints `clean`.

## Long videos

Over about a minute, build one sub-composition per step (`compositions/NN-<name>.html`, played in file-name order), each self-contained with its own duration, styles and script, and render scene by scene with `<skill-dir>/scripts/render-scenes.sh composition video.mp4` (details in [`hyperframes.md`](hyperframes.md)). Mix audio once over the joined video.
