# 🔮 Audio-Visualizer (Colossus Engine v1 → v2)

A pure-**Go** real-time audio visualizer that evolved from an Ebitengine/Kage SDF prototype into a zero-CGO **WebGPU HDR rendering engine** (`gogpu/wgpu` + `naga` SPIR-V on Vulkan/DX12) with zero-latency Windows WASAPI loopback capture, multi-source live song attachment, an optional CUDA ML sidecar, and an Unreal Engine 5.8.4 G-buffer plate / live StageLink prototype.

> **Status:** Complete & concluded on `main` (`v2-archive-checkpoint`). Active development of the multi-engine v3 reboot continues in **[Audio-Visualizer-V2](https://github.com/mhvn092/Audio-Visualizer-V2)**.

---

## 🏗️ What We Built (Phases 0–10 + Final Calibration)

| Phase | Deliverables Implemented | Key Packages / Files |
|---|---|---|
| **Phase 0: Foundations** | Lock-free WASAPI loopback capture, 64-band log-mel STFT, kick/snare/hat/vocal onset envelopes, PLL beat/bar/phrase clock, deterministic `.wav` replay harness, WinRT GSMTC + WMP/player media attachment, zero-alloc frame loop. | `internal/ear/`, `internal/clock/`, `internal/replay/` |
| **Phase 1: WebGPU HDR Renderer** | Replaced default Ebiten+Kage build (`-tags legacy`) with pure-Go WebGPU (`gogpu/wgpu` + `naga`), named `FrameGraph`, 6-mip Jimenez Karis bloom, AgX tonemapping, `33³` 3D world LUTs, 64×64 blue-noise dithering, async WGSL hot-reload, and Frame Governor. | `internal/render/wgpu/`, `cmd/spike/` |
| **Phase 2: Chrome Colossus Stage** | Deferred/forward PBR + IBL + Heitz 2016 LTC rectangular light cards, 160×90×128 froxel volumetric haze, 131K compute-driven GPU particles with hero surface disintegration, VAT mesh animation, depth-prepass, VSM shadows, and `127.0.0.1:7777` look-dev web server. | `internal/render/wgpu/colossus*.go`, `colossus*.wgsl`, `shows/worlds/chrome_colossus.yaml` |
| **Phase 3: Hardware Spikes (A–E)** | Benchmarked headless UE 5.8.4 MRQ EXR G-buffer generation (`Spike A`), native 4K Go WebGPU beat-warped compositor (`Spike B`), 1440p→4K CUDA upscaling + MiDaS cover-comes-alive (`Spike C`), CUDA HTDemucs/BeatThis (`Spike D`), and RTX 3080 GPU lease sharing (`Spike E`). | `spikes/spike-a-ue5-mrq/` .. `spikes/spike-e-gpu-share/` |
| **Phase 4: Listening & Context** | Perceptual 6-color OKLab cover-art analyzer, local/online artwork resolver, and optional CUDA Python ML sidecar (`HTDemucs` 4-stem separation, `Beat This!` downbeats, `MiDaS DPT_SwinV2_T_256`). | `internal/listen/`, `internal/context/`, `sidecars/ml/` |
| **Phase 5: Art Director** | 13 YAML style families (`styles/families/`), `WorldDNA` generator, `ShowBible`/`ShowScript` composer, feedback store (`Love`/`Wrong Vibe`/`Skip`), and evaluation CLI tools. | `internal/artdir/`, `cmd/artdir/`, `cmd/styles/` |
| **Phase 6: 240 Hz Director** | Phrase-quantized section & shot transitions, photosensitivity safety limiter (`<= 3 flashes/s`), audio/display latency calibration, and beat-warped `PlateCue` scheduler. | `internal/director/` |
| **Phase 7: Stage 1440p/4K Compositor** | NVDEC/FFmpeg plate decoder, double-buffered VRAM-bounded GPU ring, world-normal relighting, depth-occluded laser fans, and AgX finish pass. | `internal/render/wgpu/stage_plate_pass.go`, `stage_compositor.wgsl` |
| **Phase 8: Vault & Studio** | Content-addressed SQLite Vault (`assets/vault/vault.db`), L0–L4 lookahead planner, GPU lease manager, and headless UE5 assembly scripts. | `internal/vault/`, `internal/studio/`, `studio_ue/` |
| **Phase 9: Beyond Screen** | WLED DDP room-lighting UDP output, Performer UDP OSC listener (`:9001`), and off-axis Fourth-Wall Box Mode projection (`M` key). | `internal/room/` |
| **Phase 10 & Final Calibration** | Live UE5 StageLink UDP sender (`:9750`), Per-Monitor DPI Awareness v2 + `F11` fullscreen, GPU-timestamp Governor fix (stopped 360p downscaling), native 1:1 TAA crispness fix, and a real `2560×1440` UE 5.8.4 Lumen Chrome Android plate + live StageLink receiver. | `internal/frontier/stagelink.go`, `studio_ue/build_anyma_colossus.py`, `studio_ue/live_stagelink.py` |

---

## 📊 Measured Results & Benchmarks

Tested on **NVIDIA GeForce RTX 3080 (12 GB VRAM)** · **Intel Core i5-13400** · **31.8 GB RAM** · **Windows 11**:

| Benchmark / Verification | Measured Result |
|---|---|
| **Phase 1 Spike (`cmd/spike`, 2560×1440, 1M particles + Bloom + AgX)** | **1.23 ms** mean (**815.8 FPS**), `p50 = 1.15 ms`, `p95 = 1.60 ms`, `p99 = 1.85 ms`; async WGSL hot-reload **0.00 ms** hitch |
| **0–5% Gray Ramp Blue-Noise Dither (`-testpattern=ramp`)** | Max adjacent step **0.0778 DN** (vs `1.0000 DN` undithered), **1280/1280** columns smoothly dithered |
| **Spike B Native 4K (`3840×2160`) Relightable Compositor** | GPU-resident `p50 = 0.51 ms` (`1946 FPS`), `p99 = 1.51 ms`; with 33 MB upload/4f `p99 = 6.44 ms` (`+210 MiB` VRAM) |
| **Spike D CUDA Audio + Vision Pipeline (4-min track)** | `HTDemucs` **35.31 s** + `Beat This!` **1.01 s** + `librosa` **11.49 s** = **47.81 s** total; `MiDaS DPT_SwinV2_T_256` **15.7–16.3 ms** warm |
| **UE 5.8.4 Anyma Chrome Android `2560×1440` MRQ Render (120 frames)** | Rendered in **24.86 s** (`0.207 s/f`) with Lumen + `WorldDepth` + `WorldNormal`; packed to **`7.45 MB`** RGB + **`2.37 MB`** G-buffer 10-bit HEVC |
| **Go Test Suites (`wgpu`, `show`, `director`)** | All unit & GPU tests passing (`wgpu` `10.81 s`, `show` `0.15 s`, `director` `0.72 s`), including zero-alloc steady-state draw & 120-frame 1440p UE5 plate GPU readback |

### Rendered Outputs

| Raw UE 5.8.4 1440p Lumen Chrome Android | Go WebGPU Composited + Depth-Occluded Lasers |
| :---: | :---: |
| ![UE5 Anyma Chrome Android](spikes/spike-a-ue5-mrq/out/inspect_anyma_ue5.png) | ![Composited UE5 Plate with Depth-Occluded Lasers](spikes/spike-b-compositor/out/anyma_ue5_void_relight_lasers.png) |

| Go WebGPU 1440p Procedural Colossus | 0–5% Blue-Noise Dither Ramp & Act I |
| :---: | :---: |
| ![Procedural 1440p Colossus](docs/plan/screenshots/colossus_1440p_benchmark.png) | ![Act I Monolith](docs/plan/screenshots/act1_monolith.png) |

---

## 🔍 Honest Retrospective

- **What Worked Great:** The Windows audio & media core (`internal/ear`, `internal/clock`, `internal/context`, `gfx/fetcher.go`, `scripts/get_media.ps1`, `sidecars/ml`) is rock-solid—zero-CGO WASAPI loopback capture, accurate beat/section estimation, reliable live song detection across Spotify/YouTube/WMP/VLC with video filtering, OKLab cover-palette extraction, and fast CUDA stem/depth analysis. The WebGPU HDR pipeline (`gogpu/wgpu` + `naga`) also achieves >800 FPS at 1440p with clean AgX tonemapping and blue-noise dithering.
- **Why We Are Rebooting in `Audio-Visualizer-V2`:** Despite 10 phases of offline planning infrastructure (`artdir`, `director`, `studio`, `vault`, `show`), the live visual output stayed tied to a single procedural monolith and short looping video plates—looking static and repetitive within seconds compared to real Anyma/Afterlife live shows. Rather than piling more abstractions onto v2, we archived this milestone cleanly and moved forward to **[Audio-Visualizer-V2](https://github.com/mhvn092/Audio-Visualizer-V2)**, which keeps the proven audio/song-attachment brain and pairs it directly with continuously kinetic live engines (real-time GPU particle/fractal/fluid synths, live UE 5.8.4 Niagara stages, drop-in `.glb`/`.fbx` heroes, and live AI cinema).

---

## 🛠️ Requirements

- **Go**: `1.26+` on Windows (`amd64`, zero CGO required for default WebGPU build).
- **GPU**: Vulkan 1.2+ / DirectX 12 capable GPU (tested on NVIDIA RTX 3080 12 GB).
- **Optional**:
  - **FFmpeg** (`ffmpeg` in `PATH` with `hevc_nvenc` / CUDA) for UE5 plate decoding.
  - **Unreal Engine 5.8.4** + **Python 3.12** (OpenCV w/ OpenEXR) for offline plate renders or live StageLink viewport.
  - **CUDA Python ML Venv** (`sidecars/ml/server.py`) for HTDemucs / Beat This! / MiDaS analysis.

---

## 🚀 Quick Start

```powershell
# 1. Clone and build
git clone https://github.com/mhvn092/Audio-Visualizer.git
cd Audio-Visualizer
go build -o visualizer.exe .

# 2. Run native 1080p/1440p WebGPU HDR visualizer (listens to active Windows audio + media players)
.\visualizer.exe -tier=Ultra -width=1920 -height=1080

# 3. Optional: replay a WAV file, enable live look-dev UI, or stream to live UE 5.8.4 viewport
.\visualizer.exe -replay path\to\track.wav -lookdev
.\scripts\launch_ue5_live.ps1 -LiveUE5Viewport
```

### Key CLI Flags
| Flag | Default | Description |
|---|---|---|
| `-renderer` | `wgpu` | `wgpu` (default WebGPU HDR) or `ebiten` (requires `-tags legacy`) |
| `-width` / `-height` | `1920` / `1080` | Window resolution in physical pixels |
| `-tier` | `Ultra` | Quality tier: `Auto`, `Low`, `Medium`, `High`, `Ultra` |
| `-world` | `auto` | `auto` (Show Engine), `colossus`, `monolith`, `organism`, or `constellation` |
| `-replay` | `""` | Deterministic `.wav` file input instead of live WASAPI loopback |
| `-lookdev` | `false` | Start live look-dev web panel at `http://127.0.0.1:7777` |
| `-stagelink` | `""` | Stream 240 Hz UDP `StageLinkPacket` to live UE5 (`127.0.0.1:9750`) |
| `-box-mode` | `false` | Start in Fourth-Wall off-axis projection mode |
| `-ddp` / `-osc` | `""` / `:9001` | WLED DDP target (`host:port`) and Performer OSC listen address |
| `-testpattern` | `""` | Set to `ramp` to render the 0–5% blue-noise dither ramp |

### Controls & Hotkeys
| Key | Action |
|---|---|
| **`F11`** | Toggle borderless native-resolution fullscreen |
| **`F3`** | Toggle performance / BPM / render-scale HUD |
| **`Space`** / **`Right`** | Next artwork & glitch-cut transition |
| **`Left`** | Previous artwork & crossfade transition |
| **`P`** | Pause / Resume simulation |
| **`L`** / **`W`** / **`K`** | Feedback: Love World / Wrong Vibe (re-plan) / Skip Scene |
| **`B`** / **`X`** | Toggle Blackout / Activate Safety Strobe Kill |
| **`A`** / **`M`** / **`C`** | Pin Album to Vault / Toggle Box Mode / Toggle Latency Calibration |

---

## 📜 License

Distributed under the MIT License.
