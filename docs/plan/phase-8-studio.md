# Phase 8: Studio — Offline UE5 MRQ, 3-Layer Lego & Screensaver Pre-Production (5–6 weeks)

## Goal

While you listen (or when your PC idles), prepare everything coming next: analyse tracks, lift covers into 3D/dioramas,
assemble **Hero-in-the-Void** and **3-Layer Lego** worlds in headless Unreal Engine 5 / Blender / ComfyUI, and render
`1080p/1440p → 4K` **Relightable G-Buffer Plates** (RGB + half-res Depth + World Normals) for Stage to beat-warp and
relight live without ever hurting the 10 GB RTX 3080 frame rate.

## Prerequisites

Phases 3–5, Phase 7 Tasks 1–3 (Stage plate decoder + compositor working). Phase 6 for `PlateCue` beat-warping.

## Tasks

### Task 1: Vault (`internal/vault`)

- Content-addressed store under `assets/vault/`: key = SHA-256 of (generator + version + inputs + parameters).
- Entry: files + `meta.json` { kind, created, generator, model + licence, inputs, track, quality score, size }.
- SQLite index (`modernc.org/sqlite`, pure Go) shared with TrackProfiles and Song Memory. LRU eviction above a limit
  (default 200 GB, configurable), never evicting pinned albums or kits.
- Formats: glTF (+ meshopt), KTX2 or PNG/EXR textures, 360° equirectangular HDR/EXR skies, VAT/Alembic, 10-bit
  HEVC/AV1 Relightable G-Buffer Plates (`rgb.mkv` + half-res `gbuff.mkv` + `plate.json`), `.cube` LUTs.

### Task 2: Job system and GPU leases (`internal/studio`)

- Priority queue by deadline, then priority; dedup by key; cancellation; retries with backoff.
- Pools: `cpu`, `ml` (ml-sidecar), `comfy` (ComfyUI), `unreal` (UnrealEditor-Cmd: one at a time), `encode` (NVENC),
  `cloud` (optional, rate-limited).
- GPU leases as in `01-architecture.md` §7: granted in quiet sections or idle time, revoked before drops; jobs must be
  interruptible (ComfyUI interrupt, sidecar batch boundaries, MRQ resumable by frame range).
- Supervision of sidecars: start on demand, health checks, restart, VRAM flags from the hardware profile.

### Task 3: Lookahead planner (readiness levels)

Every track in the horizon has a target readiness by its start time:

| Level | Contents | Typical cost (measure in Phase 3) | Target |
|---|---|---|---|
| L0 | TrackProfile, Bible update, Show Script (rules, then LLM patch) | seconds | All known upcoming tracks |
| L1 | Procedural Stage world (cover palette, LUT, Cover-Comes-Alive Depth Anything V2 diorama, Procedural shell) | < 30 s | Next 2+ tracks (also Stage instant fallback) |
| L2 | Generated 360° equirectangular sky, Hero-in-the-Void / TRELLIS.2 cover-lifted 3D mesh, PBR textures | 1–4 min | Next track, then further |
| L3 | **Canonical beat-warped `1080p/1440p → 4K` Relightable G-Buffer Plates** (Canonical Hero Bank + custom Hero-in-the-Void / 3-Layer Lego 8-bar build & 16-bar drop, RGB + half-res Depth + Normals) | ~5–15 min per custom track (instant reuse from Canonical Hero Bank) | As far ahead as GPU leases allow; **works even on cold-start / streamed Spotify queues pre-first-play** via `MusicTime` beat-warping |
| L4 | Full-length track-locked 4K cinema plates for the entire track | 1–2+ hrs per track | Pinned albums, overnight / Screensaver Studio / second node |

- Budget model: `available GPU seconds until track k starts` = sum over quiet sections of the playing tracks (from their
  Show Scripts) × lease efficiency + idle time. Plan the highest level that fits per track, nearest first.
- The planner never lets the current track drop below L1; if behind, it skips L2/L3 for later tracks first.
- **Streamed tracks (Spotify / loopback):** L0–L3 work *before first play* from queue identity + cover + tags by
  rendering canonical BPM-agnostic Hero-in-the-Void G-Buffer plates scrubbed live by `MusicTime` (then upgraded to
  exact track-locked drop timing once Song Memory exists).
- **"Pin this album" & Idle "Screensaver Studio" daemon:** automatically wakes when the PC is idle (`lastInput > threshold`,
  GPU temp below thermal cap) or overnight to pre-warm pinned albums, favorite local albums/playlists, and recent
  Spotify history up to L3/L4.

### Task 4: Generators

All local by default via ComfyUI workflows (versioned JSON in `sidecars/comfy/`) or `ml-sidecar`; models and licences
listed in `references.md`.

| Generator | Model class | Output | Used for |
|---|---|---|---|
| Sky / HDRI | Text/image → equirectangular image + upscale, HDR via exposure brackets | EXR sky | Backdrop + reflections |
| Textures | Tiling image generation from palette + material words | PBR texture set | Kit material variants |
| Cover extension | Outpainting to 16:9 / 360° | images | Cover-native worlds, LED walls |
| Cover diorama | Monocular depth (Depth Anything V2) + segmentation → layered mesh | glTF / parallax card | Universal fast Cover-Comes-Alive (L1 default, especially for photographic/typography/busy covers) |
| Hero mesh | Image-to-3D (`TRELLIS.2` low-VRAM / Hunyuan3D 2 mini) gated to covers where `CoverProfile`/VLM detects a clean, isolated 3D-friendly subject (enforced by quality gate) | glTF | Cover-lifted Hero-in-the-Void (L2/L3) |
| Video backdrops | Optional image-to-video (small Wan / LTX-Video), upscale | HEVC clip | Secondary LED surfaces / transitions |
| Concept frames | Image gen from the Script's concept | images | LLM writer reference, quality gate target |

Generated meshes go through Blender headless or UE Python: cleanup, decimation, UVs, LODs, material assignment.

### Task 5: Headless UE5 3-Layer Lego + MRQ G-Buffer automation (`studio_ue/`)

- Build **Anyma-style "Hero-in-the-Void"** as the default fast plate template (pitch-black/minimalist void + one
  high-detail hero from curated Fab/MetaHuman or TRELLIS.2 cover lift performing slow hypnotic choreography), plus the
  **3-Layer Lego Stage**:
  - **Layer 1 (Spaces):** Void default + 4–5 parametric UE5 architectural shells (cathedral, brutalist monolith hall,
    cavern, orbit ring, horizon desert) + infinite ComfyUI 360° equirectangular HDR skies.
  - **Layer 2 (Heroes):** curated **Canonical Hero Bank** (10–15 signature Fab/MetaHuman/sculpted figures pre-rendered
    into reusable mood/family Hero-in-the-Void relightable plates so cold-start unknown tracks get immediate cinema
    plates relit in the cover's palette while custom cover heroes render), plus `TRELLIS.2` cover-lifted 3D heroes and
    animated Depth Anything V2 dioramas.
  - **Layer 3 (Style recipes):** 12 data-driven lighting/material/camera/grade presets mapping every style family onto
    Layers 1 + 2 without building 12 separate giant AAA levels.
- Python editor scripts run via `UnrealEditor-Cmd`: assemble the 3-Layer Lego scene from `WorldDNA`, build Level
  Sequences with camera & hero motion keyed to canonical beats (e.g., 8-bar build, 16-bar drop at 120 BPM) or exact
  known-track beat times.
- Movie Render Queue headless (`-game -MoviePipelineConfig=... -RenderOffscreen -Unattended`) renders at `1080p` or
  `1440p` @ `24–30 fps` Deferred Passes (restrained un-bloomed RGB + View Depth + World Normals) → TSR/DLSS upscale to
  4K (+ optional RIFE 60 fps from Spike C) → `ffmpeg` NVENC packs `rgb.mkv` (10-bit HEVC/AV1), half-res `gbuff.mkv`,
  and `plate.json` (camera FOV/near/far + canonical beat map).
- Plates render with 1-bar handles and restrained baked bloom so Stage can composite native-4K haze, lasers, and
  live relighting cleanly.

### Task 6: Quality gate & Screensaver Studio UI

- Every world and plate gets thumbnails (Stage capture or MRQ frames).
- Checks: craft rules from `art-direction.md` §1 for the declared value key, palette compliance, flash-frequency scan
  for plates, G-Buffer depth/normal sanity check, aesthetic score (CLIP-based predictor), and a VLM critique against the
  Script's concept ("does this frame show X in style Y? list problems").
- Fail → regenerate with a new seed (max 2 retries) → fall back to Stage Procedural Mode / kit assets.

### Task 7: Studio & Screensaver UI (in the control window)

Queue with readiness per track (L0–L4), current jobs, GPU lease state, Screensaver Studio idle/thermal status + favorite
playlists list, ETA to L3 for the album, disk use, pin/unpin, and "regenerate this world".

## Acceptance criteria

- [ ] Local 10-track album started cold: playback starts within 2 minutes; every track is ≥ L1 at its start and ≥ L2 for
      tracks 3–10 (on this PC's profile).
- [ ] Streamed Spotify/loopback playlist: canonical beat-warped L3 Hero-in-the-Void plates render ahead of first play
      from queue identity + cover art and lock cleanly to live Beat 1 in Stage.
- [ ] Idle Screensaver Studio wakes thermally capped when AFK, pre-warms favorite/pinned tracks, and yields cleanly
      within 1 frame when playback resumes.
- [ ] With Studio running during playback, Stage frame-time p99 rises by ≤ 10% and never exceeds budget because of a job
      (logs of lease grants/revocations).
- [ ] Repeat plays reuse cached results (no regeneration; verified in logs).
- [ ] Offline with no API keys: everything up to L3 still works with local models and kits.
- [ ] Every asset and plate has a licence and generator recorded.

## Pitfalls

- 4K offline renders are slow on one 10 GB GPU; signature moments (16–32 bars) first, full-length only when pinned.
- Generated 3D is often messy; the gate plus kit fallbacks keep quality up. Never show an unvetted asset.
- Model licences differ (some non-commercial); fine for personal use, but record them.
- Disk fills fast with plates; enforce the Vault limit and encode, don't keep EXRs.

## Results

## Results

Implemented Phase 8 Vault, Studio lookahead/lease/Screensaver scheduler, Quality Gate, UE 5.8.4 Lego/MRQ tooling, and ComfyUI workflow definitions on branch `phase-8-studio`:

- **Content-Addressed Vault (`internal/vault/vault.go`, `vault_test.go`)**:
  - SHA-256 content-addressed store under `assets/vault/` backed by pure-Go SQLite (`modernc.org/sqlite`), storing `meta.json` (`generator`, `model`, `licence`, `inputs`, `quality_score`, `size_bytes`, `pinned`), album pinning, `CanonicalHeroEntry` lookup, and size-capped LRU eviction protecting pinned entries.
- **Studio Scheduler, GPU Leases & Quality Gate (`internal/studio/gpu_lease.go`, `planner.go`, `quality_gate.go`, `studio_test.go`)**:
  - `GPULeaseManager`: thermal-aware grant/revocation logging with instantaneous `<1 frame` cancellation when entering live critical sections (`LeaseNone`).
  - `Planner`: priority queue across `cpu`, `ml`, `comfy`, `unreal`, `encode`, `cloud` pools planning readiness levels `L0..L4` nearest-first, reusing cached repeat plays, matching cold starts to the Canonical Hero Bank, running AFK `Screensaver` warmups with instant preemption, and exposing `StudioUIStatus` for Control Window UI.
  - `EvaluateQualityGate`: enforces low/high/mist value key distributions, gray-veil rejection, palette contrast, plate flash safety (`<= 3 flashes/s`), and G-buffer depth/normal sanity.
- **UE 5.8.4 & ComfyUI Integration (`studio_ue/`, `sidecars/comfy/`)**:
  - `studio_ue/assemble_and_render.py`, `canonical_hero_bank.json`, `README.md`: headless UE 5.8.4 3-Layer Lego assembly script & 12-family canonical Hero-in-the-Void registry targeting the Spike A G-Buffer contract.
  - `sidecars/comfy/workflows.json`: parameterized workflow specs for `sky_360_hdri`, `cover_diorama_depth`, `cover_outpaint_16x9`, `hero_trellis2_lift`, `pbr_texture_tile`, and `concept_frame`.
- **Verification**:
  - `go test -count=1 -v ./internal/vault/... ./internal/studio/...` -> PASS (`TestVaultPutGetPinAndLRUEviction`, `TestStudioPlanner10TrackAlbumVaultReuseAndCanonicalBank`, `TestGPULeasePreemptionUnderOneFrameAndScreensaver` `< 16 ms` preemption, `TestQualityGateDetectsGrayVeilAndFlashSafety`).

### Acceptance status notes
- SQLite Vault + LRU eviction, 10-track lookahead L0–L4 budget allocation, Canonical Hero Bank reuse, `<1 frame` GPU lease preemption, and craft/safety quality gate checks passed.
- Multi-hour live 10-track album end-to-end render benchmark & thermal endurance run on physical UE5/ComfyUI sidecar remain unchecked until end-to-end production run.
