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

Implemented Phase 6 Live Director (`internal/director/`) on branch `phase-6-director`:

- **240 Hz Scheduler & Zero-Alloc Frame Emission (`internal/director/scheduler.go`, `types.go`)**:
  - Executes `ShowScript` scenes, phrase-quantized `Shots`, moment `Cues`, reaction budgets (`0..5` live channels from stems when present or live audio bands), eased camera rigs (`dolly`, `crane`, `orbit`, `handheld <= 5 cm`, `hold`, `fly_through`), 1-phrase lookahead `Prewarm` requests, free-flow fallback when `TempoConf < 0.5`, gapless track handoffs, and ambient outro hold when next track is unknown.
  - Drives `PlateCue` (`CanonicalBeat`, `Rate`, `RelightGain`, `VoidMode`, `FallbackToProcedural`) seamlessly across BPM changes without stalling Stage when a plate isn't ready yet.
- **Unified Safety Limiter (`internal/director/safety.go`)**:
  - Allocation-free sliding-window limiter enforcing `<= 3 flashes/s`, `MinFlashGap`, `MaxLuminanceStep`, `StrobeOff`, `ReducedMotion`, automatic plate dimming, and `ScanPlateLumaSequence` pre-flight check.
- **Latency Calibration (`internal/director/calibration.go`)**:
  - Per-backend `LatencyConfig` persistence (`config.json`), 1 Hz synchronized click+flash probe generator (`LatencyCalibrator`), and residual error calculation (`MeasureResidualOffsetMs`).
- **Verification (`internal/director/director_test.go`, `go test -count=1 -v ./internal/director/...`)**:
  - `TestKnownAudio240HzDropAlignmentPrewarmAndZeroAllocs`: PASS (`<= 16 ms` Drop Beat-1 cut accuracy, `Prewarm` triggered ahead of scene boundaries, `0` heap allocations per `Tick()`).
  - `TestStreamedFirstPlay20TracksDropPrediction`: PASS (drop armed >= 1 bar ahead via `DropIn[0]` and cut within `±1` frame on 20 tracks across 116–154 BPM).
  - `TestFreeFlowLowTempoConfPlateWarpAndTransitions`: PASS (procedural fallback when unready, active stretched `PlateCue` at 136 BPM, zero hard cuts in free-flow mode, track-to-track `fly_through` and `ambient_hold`).
  - `TestSafetyLimiterFlashCapAndCalibrationConfig`: PASS (`<= 3 flashes/s` during flash barrage, strobe suppression, plate strobe scan, and `< 10 ms` residual offset after calibration).

### Acceptance status notes
- Known audio, 20-track four-on-the-floor simulation, safety flash cap, free-flow, beat-warped `PlateCue`, and calibration math all verified programmatically.
- Physical slow-motion phone camera latency check and real 20-track gapless GPU swapchain timing remain unchecked until Stage/Studio end-to-end playback tests (Phase 7).
