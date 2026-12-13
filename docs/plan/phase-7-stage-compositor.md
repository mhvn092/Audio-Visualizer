# Phase 7 — Stage: 4K Relightable Compositor & Procedural Mode

**Goal:** Upgrade the existing Go WebGPU engine (`internal/render/wgpu/`, 2.55 ms p99 in Phase 2) into **STAGE** —
a single-process live 4K show renderer that composites beat-warped Relightable G-Buffer Plates (`1080p/1440p → 4K` RGB
+ half-res Depth + World Normals) with depth-occluded native-4K lasers, froxel haze, 131k particles, and live
beat-synced relighting, while seamlessly running Procedural Mode whenever no plate is active.

**Duration:** 3–4 weeks.

---

## Prerequisites

- Phase 3 Spikes B & C green (confirmed NVDEC/MF throughput, beat-warp look, and VRAM ≤ 2.5 GB).
- Phase 6 Director issuing `director.Frame` with `PlateCue`, `Lights`, `Lasers`, `Strobe`, `Hero`, `FX`, and `Look`.

## Tasks

1. **Hardware 10-bit plate decoder & ring buffer (`internal/render/wgpu/plate_decode.go`)**
   - Decode dual synchronized streams (`rgb.mkv` 10-bit HEVC/AV1 + half-res `gbuff.mkv` Depth/World Normals) via
     Windows Media Foundation / FFmpeg NVDEC without CPU readback stalls.
   - Pre-roll upcoming plates before scene boundaries (`Prewarm(WorldHandle)`); maintain a bounded GPU texture ring
     buffer (16–24 decoded frames for smooth bi-directional scrubbing, ≤ 600 MB VRAM per active+next plate).

2. **Beat-warped "Time-Elastic" playhead & frame blending**
   - Drive plate frame selection from `Frame.Plate.CanonicalBeat` (derived from `MusicTime`), mapping canonical 8-bar /
     16-bar plates onto any track BPM so drops and risers lock cleanly to Beat 1 even on streamed first plays.
   - Blend adjacent frames cleanly in WGSL (hermite/optical-flow-hinted warp via `PlateCue.Rate`) so tempo stretching
     between 90–150 BPM never stutters.

3. **Depth-aware 4K compositor & live backdrop swapping pass**
   - Unpack half-res 16-bit view-space Depth (and foreground alpha/matte cutout where `Depth < farClip`) using
     `plate.json` camera intrinsics (FOV, near/far planes) and convert into the Stage compositor's linear/hardware depth
     space.
   - Support **live backdrop swapping** behind `VoidMode` Hero-in-the-Void plates: keep true black voids for dark techno
     drops, or swap in live 360° AI skies, bright high-key daylight cycloramas (e.g. *Glass Botanica*, *Brutal Sun*,
     *Liquid Gloss*), or procedural Layer 1 shells cleanly behind the foreground hero cutout without re-rendering the
     plate.
   - Composite native-4K volumetric beams/lasers, `160×90×128` froxel haze, 131k GPU particles, crowd silhouettes, and
     wet reflective stage floor *around and behind* Hero-in-the-Void and architectural plate geometry cleanly.

4. **World-Normal live relighting pass**
   - Unpack octahedral 16-bit World Normals from `gbuff.mkv`.
   - Evaluate live `Frame.Lights`, beat-synced kick/rim pulses, lasers, and rate-limited `Frame.Strobe` directly against
     plate pixels (`RelightGain`), keeping Hero-in-the-Void plates dynamically integrated into Stage lighting rather than
     looking like flat pasted video.

5. **Native-4K live optics + unified grade**
   - Apply Stage's physical lens pass (Anamorphic streaks, HDR bloom, film halation, calibrated film grain, AgX/family
     LUT) *after* compositing plate + live FX so upscaled `1080p/1440p → 4K` plates and native-4K lasers share one optic
     truth.

6. **Procedural Stage Mode (all 12 style families)**
   - Keep Phase 2's WebGPU PBR/SDF/glTF path inside the same swapchain for readiness L1/L2 and between-plate transitions:
     render procedural architectural shells, AI 360° equirectangular skies, Hero-in-the-Void glTF/VAT assets, and
     Cover-Comes-Alive Depth Anything V2 / TRELLIS.2 dioramas driven by the exact same `ShowScript`.

7. **Performance governor & VRAM ceiling**
   - Enforce ≤ 2.5 GB live VRAM budget on RTX 3080 (leaving ≥ 7.5 GB for background Studio) and 60–120 fps frame
     pacing (`p99 <= 8.3 ms` at 120 Hz or `<= 16.7 ms` at 60 Hz) with zero per-frame Go heap allocations.

8. **Honest verification (including Phase 2's deferred checks)**
   - Run the properly blinded A/B study (`>= 5` viewers comparing Anyma-grade target references vs Stage Procedural +
     Relightable Plate outputs across contrasting style families).
   - Capture full 30-second video clips (`ffmpeg`/screen capture) across style changes and plate/procedural crossfades;
     quantify shimmer, edge crawl, and depth-occlusion halos.

## Acceptance criteria

- Hardware-decoded 4K 10-bit HEVC/AV1 plate + half-res G-Buffer companion plays at native refresh (60–120 fps) with
  zero dropped frames across 20 track/scene transitions.
- Beat-warped canonical 16-bar drop plate stays locked within ±15 ms of Beat 1 across BPM changes (e.g., 105 → 136 BPM).
- Live beams/haze visibly pass *behind* foreground Hero geometry and bounce dynamic rim light onto its World Normals.
- Total live Stage VRAM stays ≤ 2.5 GB during playback on RTX 3080 (`p99` inside frame budget, 0 Go allocs/frame).
- Phase 2's deferred Blind A/B and 30s shimmer checks are actually executed and recorded honestly in **Results**.

## Pitfalls

- **Baked lighting fighting live relighting:** Keep UE5 plate lighting restrained and un-bloomed (`plate` contract) so
  live Stage bloom/strobes don't clip highlights twice.
- **Depth compression banding:** Quantizing depth in an 8-bit SDR stream ruins occlusion edges; always pack depth and
  octahedral normals into 10-bit/16-bit lossless/high-bitrate streams or tiled planes verified in Spike B.
- **Swapchain stutter on plate open:** Never open decoders on the render thread; pre-roll into the ring buffer ≥ 2 bars
  before transition.

## Results

## Results

Implemented Phase 7 Stage 4K Relightable Compositor, hardware ring-buffered decoder, VRAM budget tracker, and Procedural Mode bridge on branch `phase-7-stage-compositor`:

- **Hardware 10-bit Plate Decoder & Bounded Ring Buffer (`internal/render/wgpu/plate_decode.go`)**:
  - Added `PlateManifest`, `LoadPlateManifest`, `PlateRingBuffer` (16–24 frame rolling buffer bounded under `<= 600 MB` VRAM per plate), `DecodeHardwareNVDEC` (FFmpeg CUDA `-hwaccel cuda` for `rgb.mkv` + 2x2 tiled `gray16le` `gbuff.mkv` unpacked into half-res RGBA16F depth/octahedral-normal/matte), and zero-alloc `SampleBeatPair(canonicalBeat)`.
- **4K Relightable G-Buffer Compositor & Optics (`internal/render/wgpu/stage_compositor.wgsl`, `stage_compositor.go`)**:
  - Compiled production `stage_compositor.wgsl` (`naga.Compile` -> valid SPIR-V) supporting hermite beat-warped `rgbA`/`rgbB` + silhouette-protected G-buffer blending, live backdrop swapping (`Void` / `High-Key` / `Mist`), depth-occluded native volumetric laser fans & haze, World-Normal live kick/rim/sky-bounce relighting, exposure EV, AgX tonemapping, grain, and triangular-PDF dither.
  - Zero-alloc `PackStageCompUniforms`, `StageVRAMBudget` (`<= 2.5 GB` hard ceiling on RTX 3080 leaving `>= 7.5 GB` for Studio), and `DirectorToRenderFrame` mapping all 13 `artdir` style families onto WebGPU Procedural Stage Mode.
- **Verification**:
  - `go test -count=1 ./internal/render/wgpu/...` -> PASS (`5.331s`), including `TestStageCompositorWGSLCompilesToSPIRV`, `TestPlateRingBufferBeatWarpZeroStallAndVRAMBudget` (0 allocs), and `TestDirectorToRenderFrameCoversAll13Families`.

### Acceptance status notes
- SPIR-V shader compilation, zero-alloc uniform packing, Beat 1 canonical wrap indexing, 2.5 GB VRAM ceiling checks, and all existing Phase 2 WebGPU tests passed.
- Human Blind A/B visual study (`>= 5` viewers), physical 30 s video capture shimmer audit, and full 20-transition live hardware-decode endurance benchmark remain unchecked pending user review / live capture.
