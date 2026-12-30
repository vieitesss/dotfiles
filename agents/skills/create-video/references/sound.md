# Sound

Sound is half of the film's character: real voices, real objects, music that gives way. Synthesised beeps, clicks and robot voices were rejected every time.

```sh
<skill-dir>/scripts/voices.py DIR [NAME…]                          # ElevenLabs: voices, effects, music loop
uv run --with numpy python <skill-dir>/scripts/mix.py DIR          # cues.json → audio/mix.wav + mouth tables
```

The input files, `audio/voices.json` and `audio/cues.json`, are described at the top of each script. `film.sh render` adds the mix to the picture. After `mix.py`, build the film again so the mouths follow.

## Voices

Real voices by default; `--no-voice` drops them. They need the user's ElevenLabs key in `~/.config/elevenlabs/key`. Without it, ask for one with permission for Text to Speech, Sound Effects and Voices (read), all three at once, saved from another terminal:

```sh
mkdir -p ~/.config/elevenlabs; (umask 077; cat > ~/.config/elevenlabs/key)
```

While waiting, build the picture with captions only.

- **Perform whole scenes.** One request per conversation, so speakers react to each other. Lines generated alone sound robotic, as does an automatic leveller.
- Give each line a direction in brackets: `[holding back anger, quiet] You broke… [shouting] MY TESTS!`
- Cast for contrast, theatrical against dry. Offer two or three casts performing the same scene; the user chooses by ear.
- **Listen by transcript.** `hex transcribe --language en FILE` runs locally. Check every scene and the final film: it catches directions read aloud, clipped words and mumbling. Transcribe a doubtful stretch alone.
- Cut each line from the scene by its `lines.json` times, tightened with `silencedetect`.

## Effects and typing

- Every effect answers something visible, and its loudest moment lands on the contact frame. Describe a physical event in the prompt: material, size, distance, "dry, no music".
- Typing uses the recorded mechanical keys in `assets/keys` (kbsim, Holy Panda, MIT; keep its LICENSE with the film). `mix.py` plays a press and a release per letter. The picture types at the same speed, at most about 15 letters a second.

## Music

One quiet loop under everything, ducked by voices, stopping for the best line and resolving on the end card. It can tell the story: muffled before the product arrives, open afterwards. Use the user's track, or a generated loop (the sound-effects permission is enough).

## Pace

`mix.py` prints every stretch where nobody speaks and nothing lands. Shorten those until only the chosen silence is left, by moving the `T_` constants. **Voices always play at their own speed.** For a finished film, a time map that runs only the quiet stretches 1.3–2x faster does the same; keep voices and hits on the mapped clock.

## Licences

Note each file's source and licence in `README.txt`. ElevenLabs needs a plan with a commercial licence for a public video. A sound with an unknown licence stays out.
