# Spike A — Headless UE 5.8.4 Hero-in-the-Void MRQ + Relightable G-Buffer Plate

**Verdict: GO** — Headless `UnrealEditor-Cmd.exe` (`5.8.4`) renders Lumen Hero-in-the-Void + Deferred `WorldDepth` + `WorldNormal` EXRs reliably and packs cleanly into our Stage Relightable Plate contract with pixel-accurate 3D depth interleaving and World-Normal relighting inside Go WebGPU.

## Engine & Scene Verified

- **UE Version:** `5.8.4-58902052+++UE5+Release-5.8` at `D:\Unreal.Engine-v5.8.4-Compiled_www.P30Day.ir\UE_5.8`
- **Project:** [`SpikeA.uproject`](SpikeA.uproject) (`PythonScriptPlugin`, `MovieRenderPipeline`, `SequencerScripting`, DX12 SM6, Lumen GI + Reflections, Nanite, Virtual Shadow Maps, `r.PostProcessing.PropagateAlpha=1`)
- **Generated assets:** `/Game/SpikeA/HeroVoidMap` (`EditorShaderBall` hero at `~5.4 m` depth, twin `HaloPillar` columns behind at `~7.85 m`, 3 calibrated Lumen `RectLight` cards, unbound manual-exposure `PostProcessVolume` with bloom off) + `/Game/SpikeA/HeroVoidSeq` (`30 fps`, `120` frames = `8` canonical beats @ `120 BPM`).
- **Built-in G-Buffer passes used:** `/MovieRenderPipeline/Materials/MovieRenderQueue_WorldDepth` (`G` channel = linear SceneDepth in cm, void = `65504 cm`) and `/MovieRenderPipeline/Materials/MovieRenderQueue_WorldNormal` (`0.5 + 0.5 * N_ue`, void = `0`).

## Measured Throughput (RTX 3080 12 GB, Driver 621.14)

| Benchmark Run | Resolution & Samples | Frames | MRQ Render Elapsed | Per-Frame Cost | Wall Total (incl. UE boot) | Notes |
|---|---|---|---|---|---|---|
| **Variant A (Lit Lumen Hero-in-the-Void)** | `1920×1080`, `SS=1, TS=4` | `120` (4 s / 8 beats) | **`78.93 s`** | **`0.658 s/f`** | `128.92 s` | `FinalImage` + `WorldDepth` + `WorldNormal` PIZ EXRs; scales to **~10.5 min** for a 16-bar (`960f`) plate |
| Variant A (initial dark pass warm benchmark) | `1920×1080`, `SS=1, TS=4` | `120` | `19.04 s` | `0.159 s/f` | `63.46 s` | Observed lower bound before lights were dialed to full Lumen intensity |
| Variant B (Cold first `1440p` shader pass) | `2560×1440`, `SS=1, TS=4` | `30` (1 s) | `113.73 s` | `3.791 s/f` | `163.22 s` | Includes first-time `1440p` pipeline/shader compilation overhead (`exr_1440p`) |

**Key EXR discovery:** `ffmpeg`'s EXR reader clamps float values `> 1.0` to `1.0`, which destroys raw `WorldDepth` in cm (`~441..59424 cm`). Reading EXRs via OpenCV (`OPENCV_IO_ENABLE_OPENEXR=1`) preserves full float32 range cleanly. `pack_ue_plate.py` packed all `120` frames into 4K 10-bit HEVC + 2×2 Y-plane tiled G-Buffer (`48.63 s` OpenCV+NVENC pack):
- `out/plate/rgb.mkv`: **`4.72 MB`** (`3840×2160` Lanczos→4K `hevc_nvenc` `main10` `p010le`)
- `out/plate/gbuff.mkv`: **`1.49 MB`** (`1920×1080` 2×2 Y-plane tiled `p010le`, UE Z-up → Stage Y-up octahedral normals)

## End-to-End Real UE5 → Go WebGPU 4K Stage Compositor Proof

Command: `go run ./spikes/spike-b-compositor -plate-dir "spikes/spike-a-ue5-mrq/out/plate" -out-prefix "ue5_"`

- **4K Compositor (GPU-resident ring):** **`p50 = 0.52 ms` (`1942 FPS`)**, **`p99 = 1.35 ms`**
- **4K Compositor (with 33 MB 1-slot sync upload every 4th frame):** **`p50 = 0.53 ms`**, **`p95 = 5.87 ms`**, **`p99 = 6.85 ms`**
- **Stage VRAM delta (`nvidia-smi`):** **`+143 MiB`** (`783 -> 926 MiB`)
- **Visual proof:**
  - [`../spike-b-compositor/out/ue5_void_relight_lasers.png`](../spike-b-compositor/out/ue5_void_relight_lasers.png) — 4K lasers (`Z=6.25 m`) pass cleanly *behind* the UE5 ShaderBall (`~5.4 m`) and *in front of* the twin background pillars (`~7.85 m`) with beat-synced normal rim lighting.
  - [`../spike-b-compositor/out/ue5_highkey_sky_swap.png`](../spike-b-compositor/out/ue5_highkey_sky_swap.png) — Crisp cutout swap onto a bright high-key *Brutal Sun* sky with warm bounce light and zero black edge fringe.
  - [`../spike-b-compositor/out/ue5_gbuff_debug.png`](../spike-b-compositor/out/ue5_gbuff_debug.png) — Unpacked 10-bit HEVC UE5 Depth + Matte + World Normals.
