# Phase 9: Beyond the screen (2 weeks)

## Goal

Make the show fill the room and add performer tooling.

## Prerequisites

Phase 6 (director `Frame`, latency model, safety limiter). Phase 7 for Stage outputs.

## Tasks

### Task 1: Room lights (`internal/room`)

All outputs read the same director `Frame` as the renderer, stamped for display time, sent at 40–60 Hz, through the
same safety limiter.

- **WLED over DDP** (UDP 4048): accent washes from the World DNA palette, kick pulses, strobes (limited).
- **Philips Hue Entertainment API** (DTLS-PSK stream, ~25 Hz at the lights): color washes only, no strobes.
- **DMX via Art-Net / sACN (E1.31)**: fixture profiles in `shows/fixtures/*.yaml`; moving heads follow the virtual beam
  rig of the current world.
- Per-output latency offsets in config.

### Task 2: Box mode (fourth-wall illusion)

Off-axis projection in Stage (both Plate Compositor and Procedural Mode); optional webcam head tracking (face landmark
model on CPU/NPU) with smoothing; a fixed sweet spot without a webcam.

### Task 3: Dual screen and outputs

- Control window (Go, laptop screen): transport, queue + Studio readiness, world/scene overrides, intensity fader,
  strobe kill, feedback buttons, HUD.
- Stage fullscreen on the second display; Spout/NDI out for OBS and VJ software.
- MIDI/OSC input for manual cues (next scene, blackout, flash, hold, force family).

## Acceptance criteria

- [ ] Room lights match the screen within one frame after calibration (phone video).
- [ ] Box mode holds the profile frame rate with head tracking; tracking loss falls back smoothly.
- [ ] Control and output windows on separate displays; Spout/NDI visible in OBS.

## Results

(Fill in.)
