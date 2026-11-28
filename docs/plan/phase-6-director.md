# Phase 6: Live director (2–3 weeks)

## Goal

Run Show Scripts on musical time like a lighting designer's cue list: scheduled cues, phrase-quantized cuts, reaction
budget, latency compensation, safety, and seamless transitions between tracks. Runs on Stage's Procedural Mode right
away and seamlessly drives beat-warped Relightable Plates as Phase 7–8 land.

## Prerequisites

Phase 4 (TrackProfiles, live section classifier, Song Memory), Phase 5 (Show Scripts).

## Tasks

### Task 1: Scheduler (`internal/director/scheduler.go`)

- 240 Hz tick. Cue queue keyed by music time (bar, beat). Known audio / Song Memory: cues fire on exact beats.
  Streamed first play: the modular script binds scenes to sections as the classifier confirms them; drop forecast
  (`DropIn`) arms the drop scene and the pre-drop blackout.
- Cuts only on phrase boundaries, except drop cuts on beat 1 and forced cuts when confidence collapses.
- Look-ahead one phrase: `Prewarm` the next scene's world on the backend; tell Studio what is needed next.
- Low tempo confidence (< 0.5): free-flow mode (no hard cuts, smooth envelopes).

### Task 2: Shots and camera rigs

Dolly, crane, orbit, handheld (≤ 5 cm noise), hold, fly-through (spline), and lens moves (focus pulls, zooms). Moves are
eased, start on a downbeat and end on a phrase boundary. Shot specs come from the World DNA camera language; the backend
interpolates between ticks.

### Task 3: Reaction budget and intensity

Per scene: intensity 0–5 decides which channels are live; the World DNA maps elements to channels. Inputs are stem
envelopes when available (known audio/Song Memory), live band onsets otherwise.

### Task 4: Beat-warped plates on cue & relight control

`PlateCue` pre-rolls upcoming plates (`rgb.mkv` + `gbuff.mkv`), drives `CanonicalBeat` continuously from `MusicTime` so
canonical 8/16-bar Hero-in-the-Void plates stretch cleanly to any BPM and lock drops to Beat 1, sets `RelightGain` for
live kick/rim/laser interaction against plate World Normals, and hides handoffs with a Beat 1 cut, matched camera FOV,
or flash. If a plate is not ready (L1/L2), Stage stays in Procedural Mode with zero stall.

### Task 5: Track transitions

- Gapless/known next track: the outro scene hands off into the next track's intro world (fly-through, morph, flash cut on
  the new downbeat, or dissolve) chosen by both Bibles.
- Unknown next track (streamed, no queue): hold the outro world in a low-intensity ambient state until the new track's
  clock locks, then cut on its first confident downbeat.
- DJ mixes (overlapping tracks): crossfade worlds over the mix length when two clocks are detected (later; log only first).

### Task 6: Latency calibration (per backend)

Calibration screen: a click and a flash scheduled at the same time; the user aligns them with a slider (later: auto by
microphone). Store `audio_output_latency_ms` and `display_latency_ms` for Stage (and any external output path) in
`config.json`.

### Task 7: Safety limiter

One output stage for every backend and for room lights: ≤ 3 flashes per second (target 2), max luminance swing, strobe-off
switch, OS reduced-motion default. Plates pass through it too (director dims a plate if needed).

## Acceptance criteria

- [ ] Known audio and Song Memory replays: 100% of drop cuts within ±1 frame of beat 1 (automated check over logs).
- [ ] Streamed first play on 20 four-on-the-floor tracks: ≥ 80% of drop cuts within ±1 frame; drops flagged ≥ 1 bar ahead
      in ≥ 80% of cases.
- [ ] No cut mid-phrase except drop cuts.
- [ ] Measured visual-to-audio offset after calibration |offset| < 10 ms for each backend (phone slow-motion video).
- [ ] Never > 3 flashes in any 1 s window (automated check over replays, including plates).
- [ ] Track-to-track transitions on a gapless album show no black frames or hitches > 33 ms.

## Results

(Fill in.)
