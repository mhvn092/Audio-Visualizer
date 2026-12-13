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

## Results

Implemented Phase 9 Room Lights, Fixture Profiles, Box Mode Off-Axis Projection, Dual Display Config, and OSC Performer Tooling (`internal/room/`, `shows/fixtures/`) on branch `phase-9-beyond-screen`:

- **Room Lighting Protocols (`internal/room/ddp.go`, `shows/fixtures/*.yaml`)**:
  - Added WLED DDP UDP packet builder (`BuildDDPPacket` + rate-limited 40–60 Hz `UDPRoomSender`), Philips Hue Entertainment frame builder (`BuildHueEntertainmentFrame`, washes only with zero strobe spikes), Art-Net (`BuildArtNetDMX`) and sACN E1.31 (`BuildSACNPacket`) encoders driven by fixture YAML definitions (`moving_head_rgbw.yaml`, `led_bar_pixel.yaml`).
- **Box Mode Fourth-Wall Projection (`internal/room/boxmode.go`)**:
  - `HeadTracker` (exponentially smoothed viewer coordinates with graceful settle to fixed `SweetSpotM` after 400 ms tracking loss) + `ComputeOffAxisProjection` (Kooima generalized asymmetric column-major projection matrix for WebGPU Stage).
- **Performer Control & Dual Outputs (`internal/room/performer.go`)**:
  - `DisplayRole` (Control + Stage dual display + Spout/NDI flags), thread-safe `PerformerState` (`IntensityFader`, `StrobeKill`, `ManualBlackout`, `ForceFamilyID`), and stdlib OSC packet parser (`ParseOSCMessage` / `ApplyOSC`).
- **Verification**:
  - `go test -count=1 -v ./internal/room/...` -> PASS (`TestRoomDDPArtNetSACNHueAndFixtures` including live UDP loopback receive, `TestBoxModeOffAxisAndFallbackSmoothing`, `TestPerformerOSCCuesAndStrobeKill`).

### Acceptance status notes
- UDP DDP loopback transmission, Art-Net/sACN/Hue protocol builders, Fixture YAML loading, asymmetric off-axis projection math + tracking-loss recovery, and OSC performer state passed.
- Physical room-fixture phone video calibration, webcam landmark runtime integration, and OBS Spout/NDI capture checks remain unchecked for hardware setup verification.
