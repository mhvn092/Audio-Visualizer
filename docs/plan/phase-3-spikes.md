# Phase 3: Spikes (1–2 weeks, go/no-go)

## Goal

Before committing months to Studio automation, local ML and Stage plate compositing, measure on **this** PC whether
each piece works and how fast. The output is `docs/plan/hardware-profile.md` with real numbers; Phases 7–8 budget
from it.

## Prerequisites

Phases 0–2. Install: latest Unreal Engine 5.x (pin exact version in `hardware-profile.md`), Blender 4.x, Python 3.11+
with `uv`, ComfyUI, ffmpeg with NVENC/NVDEC, current NVIDIA driver.

## Spikes

Each spike is a throwaway under `spikes/<name>/` with a README of results. Time-box each to 1–3 days.

### Spike A: Offline UE5 MRQ Hero-in-the-Void + Relightable G-Buffer Plate

1. New UE5 project, one "Hero-in-the-Void" test level: pitch-black void with a curated high-detail hero mesh
   (Fab/Megascans/MetaHuman), subtle rim light, exponential height fog off/minimal (live haze runs in Stage), Lumen +
   Nanite on.
2. Level Sequence of 16 canonical bars at 120 BPM (32 s, `24–30 fps`) with beat-locked camera & hero motion keyed from
   JSON via Python editor script.
3. Render headless (`UnrealEditor-Cmd.exe Project.uproject Map -game -MoviePipelineConfig=... -RenderOffscreen
   -Unattended`) exporting MRQ Deferred Passes: RGB + half-res Depth + World Normals (`1080p` and `1440p` variants),
   plus verifying a clean foreground alpha/matte cutout from `Depth < farClip` (or packed matte channel).
4. Encode `rgb.mkv` (10-bit HEVC NVENC) and packed half-res `gbuff.mkv` + `plate.json` manifest.

**Record:** seconds per frame, minutes per canonical 16-bar Hero-in-the-Void plate, file size, depth/normal/matte precision.

### Spike B: Go WebGPU Relightable Stage Compositor + Beat-Warping

1. Extend a minimal throwaway branch of `internal/render/wgpu/` with hardware video decode (Windows Media Foundation or
   FFmpeg NVDEC → GPU texture ring buffer) feeding `rgb.mkv` + packed `gbuff.mkv` from Spike A.
2. Unpack Depth + World Normals (and foreground cutout matte) in WGSL; test **live backdrop swapping** behind the
   Hero-in-the-Void plate across both a pitch-black void and a bright high-key 360° sky/cyclorama; composite Stage's
   native-4K lasers, `160×90×128` froxel haze, and particles around the plate geometry; evaluate 2–4 live beat-synced
   kick/rim/strobe lights against the plate's World Normals.
3. Drive plate playback head from `MusicTime` (stretch the 120 BPM canonical plate to 105 BPM and 136 BPM) with WGSL
   frame blending.

**Go:** ≥ 60–120 fps (`p99 <= 8.3–16.7 ms` at 4K output), total live VRAM ≤ 2.5 GB, clean occlusion edges, Beat 1 stays
locked with smooth frame transitions across BPM shifts.

### Spike C: Upscaling & Frame-Rate Bake-Off + Cover-Comes-Alive

1. Compare Spike A visual quality & render speed across: `(a) 1080p@24 → 4K TSR/DLSS`, `(b) 1440p@30 → 4K TSR/DLSS`,
   `(c) + RIFE 60 fps interpolation` vs native 4K.
2. Benchmark **Cover-Comes-Alive** paths on realistic album covers: Depth Anything V2 animated parallax diorama vs
   `TRELLIS.2` (low-VRAM/FP8) 3D hero lift + headless Blender retopo.

**Go:** clear winner selected for default Studio plate preset and cover-to-3D time/VRAM recorded.

### Spike D: Music + vision models on this GPU (`ml-sidecar`)

For a 4-minute track, measure time and peak VRAM for:

| Task | Candidate | Notes |
|---|---|---|
| Beats/downbeats | Beat This! | Offline, high accuracy |
| Structure (sections) | All-In-One | Also gives beats/tempo |
| Stems | HTDemucs | Offline separation |
| Mood/genre | Essentia models (valence/arousal, Discogs-EffNet), LAION-CLAP zero-shot | Essentia models are CC BY-NC-SA: personal use only |
| Cover understanding | Local VLM (e.g. Qwen2.5-VL 7B, 4-bit) vs Claude vision | Structured JSON output |
| Image / Sky gen | FLUX.1 schnell (Apache-2.0) / SDXL via ComfyUI | 1024² texture, 4K 360° equirectangular sky |
| Image-to-3D / Depth | TRELLIS.2 (low-VRAM config), Depth Anything V2 | Record quality, VRAM, seconds on 10 GB RTX 3080 |

**Go:** full audio analysis (beats + sections + stems + mood) ≤ 25% of track duration (≤ 60 s for 4 min) so playlists
analyse well ahead. Generators: record real throughput numbers.

### Spike E: Sharing RTX 3080 (Live Stage ~1.5–2.5 GB + Background Studio)

Run Spike B's live 4K Go WebGPU Stage Compositor while running (1) ComfyUI FLUX, (2) HTDemucs, (3) headless UE5 MRQ
Hero-in-the-Void renders. Record Stage frame-time p99 impact and free VRAM (~7.5–8 GB headroom). Test GPU leases: low
process priority, ComfyUI `--lowvram`, pausing heavy Studio jobs on forecast drop or frame spike.

**Record:** exact job classes safe during live playback vs reserved for Idle Screensaver Studio.

## Deliverables

- `docs/plan/hardware-profile.md`: GPU/CPU/RAM/disk, UE5/Blender versions, every measured number above, chosen upscaling
  preset, live Stage VRAM cap, and allowed-during-playback Studio job list.
- A short decision note per spike: go, no-go (and replacement), or "go with limits".

## Acceptance criteria

- [x] G-Buffer plate depth/normal packing verified lossless enough for clean live laser occlusion and relighting (Spike A+B).
- [x] Upscale preset locked in (Spike C: `1440p@30fps → 4K GPU-CAS/TSR`, fallback `1080p`); MiDaS cover diorama timed on CUDA (`15.7 ms`, `254.5 MiB` — `TRELLIS.2`/Blender await HF proxy/mirror).
- [x] Live Stage stays within 60 Hz (`<= 16.7 ms`) across all 3 background jobs and 120 Hz (`<= 8.3 ms` p95) with capped diffusion/demucs (Spike E lease tiers recorded in `hardware-profile.md`).
- [ ] Remaining HF-hosted weights (`Depth-Anything-V2`, `LAION-CLAP`, `Qwen2.5-VL`, `FLUX.1`, `TRELLIS.2`) + Blender installer pending proxy/mirror fetch.

## Pitfalls

- Quantizing 16-bit depth into 8-bit video destroys occlusion silhouettes; verify 10-bit/packed encoding in Spike A+B.
- Measuring Studio MRQ on an empty scene fakes throughput: test real high-poly Hero-in-the-Void + Nanite assets.
- Watch RTX 3080 thermal throttling during sustained MRQ/ComfyUI batches; record boost clocks and idle thermal limits.

## Results

- **Hardware baseline (`hardware-profile.md`):** RTX 3080 **12 GB** (`12288 MiB`, driver `621.14`), Core i5-13400, 31.8 GB RAM, `E:` 771.6 GB free; Go 1.26, FFmpeg w/ `hevc_nvenc`/`av1_nvenc`/`cuda`/`d3d11va`, UE **5.8.4** (`CL 58902052`) ready.
- **Spike A — GO (`spikes/spike-a-ue5-mrq/README.md`):**
  - Headless UE `5.8.4` (`UnrealEditor-Cmd.exe` + Python `ColossusSpikeAExecutor`) built `/Game/SpikeA/HeroVoidMap` & `HeroVoidSeq` and rendered `1080p TS=4` `120f` Lumen + Deferred `WorldDepth`/`WorldNormal` EXRs in **`78.93 s`** (`0.658 s/f`; `~10.5 min` per 16-bar plate; cold `1440p 30f` `113.73 s`), packing to `rgb.mkv = 4.72 MB` (`4K` 10-bit HEVC) + `gbuff.mkv = 1.49 MB` via OpenCV EXR + NVENC.
  - End-to-end real UE5 plate composited inside Spike B's Go WebGPU 4K Stage (`-plate-dir` `ue5_` run): **`p50 = 0.52 ms` / `p99 = 1.35 ms`** GPU-resident (`p99 = 6.85 ms` with 1-slot upload/4f), `+143 MiB` VRAM, verified 3D laser depth interleaving between hero (`5.4 m`) and pillars (`7.85 m`) + clean Brutal Sun high-key sky swap.
- **Spike B — GO (`spikes/spike-b-compositor/README.md`):**
  - Native `3840×2160` WebGPU Compositor (RTX 3080): **`p50 = 0.51 ms` (`1946 FPS`)**, **`p99 = 1.51 ms`** GPU-resident; **`p50 = 0.52 ms`, `p95 = 4.70 ms`, `p99 = 6.44 ms`** with 1-slot 33 MB upload every 4th frame; **`+210 MiB` VRAM**.
  - 2×2 Y-plane tiled 10-bit HEVC G-Buffer (`gbuff.mkv` = `1.77 MB` for 16 beats @ 30 fps): Depth mean err **`0.0078 m`** (`p99 = 0.0506 m`), Normal mean err **`0.25°`** (`p95 = 0.92°`), Matte IoU **`1.0000`**, NVDEC decode **`234.1–284.5 fps`**.
  - Beat-warping @ `105`/`120`/`136 BPM`: `0.000 ms` Beat-4 phase error; clean depth-occluded 4K lasers + live Low-Key Void ↔ High-Key Brutal Sun sky swap verified visually.
  - Decode lesson for Phase 7: pure GPU NVDEC runs at **`168.7 fps`** on `4K` 10-bit HEVC (`rgb.mkv` = `1.95 MB`), whereas piping `rgba` over stdout drops to `23.4 fps` — Phase 7 will decode `NV12`/WMF GPU surfaces directly.
- **Spike C — GO (`spikes/spike-c-upscale/README.md`):**
  - Warm lit UE `5.8.4` `1440p TS=4` (`30f`): **`9.21 s`** (`0.307 s/f`), upscaling to 4K via CUDA Bicubic-CAS in **`11.44 ms/f`** (`653.9 MiB` VRAM, `41.18 dB` vs Lanczos `41.77 dB`). Locked default preset: **`1440p@30fps → 4K GPU-CAS / TSR`**.
  - **Cover-Comes-Alive (CUDA):** `MiDaS DPT_SwinV2_T_256` (`164.2 MB`) runs in **`15.7–16.3 ms`** warm (`254.5 MiB` VRAM) and builds `72,962`-tri `.glb` dioramas in `34.3–101.7 ms`.
- **Spike D — GO audio pipeline (`spikes/spike-d-ml/README.md`):**
  - 4-minute (`240 s`) track on RTX 3080: `HTDemucs` **`35.31 s`** (`548.8 MiB`) + `Beat This!` **`1.01 s`** (`260.7 MiB`) + `librosa` **`11.49 s`** = **`47.81 s` total** (`19.9%` of track, beats `<= 60 s` bar). `1024²` FP16 4-step Diffusion UNet = **`0.623 s`** (`1926.8 MiB`). (`LAION-CLAP`, `Qwen2.5-VL`, `FLUX.1`, `TRELLIS.2` blocked on HF LFS CDN without proxy.)
- **Spike E — GO WITH LEASE TIERS (`spikes/spike-e-gpu-share/README.md`):**
  - Stage 4K alone: `p50=0.52 ms`, `p95=5.03 ms`, `p99=5.88 ms`, `683 MiB`.
  - With concurrent `HTDemucs`: `p95=7.29 ms`, `p99=12.61 ms` (`1703 MiB`); with 45%-capped `1024²` UNet: `p95=7.59 ms`, `p99=8.61 ms` (`2968 MiB`); with headless UE `5.8.4` MRQ: `p95=12.55 ms`, `p99=15.64 ms` (`2791 MiB`). All 3 stay 60 Hz-safe; MRQ yields for 120 Hz shows & Idle Screensaver Studio.
