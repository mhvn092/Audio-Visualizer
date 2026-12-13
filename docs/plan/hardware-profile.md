# Hardware Profile & Toolchain (Phase 3)

Measured on the dev machine before Phase 3 execution. Budgets in Phases 7–8 read from this file.

## 1. Machine Specs

| Component | Measured Value |
|---|---|
| **GPU** | NVIDIA GeForce RTX 3080 (`12288 MiB` / 12 GB VRAM, driver `621.14`) |
| **CPU** | 13th Gen Intel Core i5-13400 |
| **RAM** | 31.8 GB |
| **Storage free** | `C:` 52.1 GB, `D:` 108.0 GB, `E:` 771.6 GB |
| **OS** | Windows 10/11 |
| **Chosen profile** | `README.md` §11 Single GPU, 10–12 GB (RTX 3080 12 GB; ~1.5–2.5 GB live Stage, ~9–10 GB Studio headroom) |

## 2. Toolchain Status

| Tool | Status / Path | Notes |
|---|---|---|
| Go | `go1.26.0 windows/amd64` (`C:\Program Files\Go\bin\go.exe`) | Ready |
| FFmpeg | `C:\ffmpeg\bin\ffmpeg.exe` (`hevc_nvenc`, `av1_nvenc`, `cuda`, `d3d11va`, `d3d12va`, `vulkan`) | Ready |
| Python | `3.12.10` (`WindowsApps\python.exe`) | Ready |
| Git | `C:\Program Files\Git\cmd\git.exe` | Ready |
| UE5 (`UnrealEditor-Cmd.exe`) | **Ready** (`5.8.4-58902052`, `D:\Unreal.Engine-v5.8.4-Compiled_www.P30Day.ir\UE_5.8`) | Verified `MovieRenderPipeline`, `PythonScriptPlugin`, `SequencerScripting` |
| `uv` | **Ready** (`0.13.10`, `WinGet\Links\uv.exe`) | Manages `E:\colossus-ml-venv` (`Python 3.12.10` + `torch 2.6.0+cu124` + `torchaudio 2.6.0+cu124`) |
| ComfyUI | **Cloned** (`E:\ComfyUI`) | Weights awaiting HF Hub proxy/download |
| Blender | *Deferred (download stalled ~10 KB/s)* | Portable zip / mirror pending if needed for mesh decimation (`trimesh` covers L1/L2 dioramas now) |

## 3. Spike Results

### Spike A: Offline UE5 MRQ Hero-in-the-Void + Relightable G-Buffer Plate
- **Verdict: GO** (`spikes/spike-a-ue5-mrq/`, UE `5.8.4` pinned at `D:\Unreal.Engine-v5.8.4-Compiled_www.P30Day.ir\UE_5.8`).
- **Lit `1080p` (`TS=4`, Lumen + Nanite + 3 EXR passes — `FinalImage`, `WorldDepth`, `WorldNormal`):** `120` frames in **`78.93 s`** (`0.658 s/frame`, `128.92 s` wall incl. UE launch) — extrapolates to **~10.5 min** per 16-bar (`960f`) drop plate.
- **Cold `1440p` (`TS=4`, 30f first compile):** `113.73 s` (`163.22 s` wall; unlit `1080p` floor was `19.04 s` / `0.159 s/frame`).
- **Plate pack (`pack_ue_plate.py`, OpenCV EXR + `hevc_nvenc` `main10`):** `48.63 s` for `120` frames; `rgb.mkv = 4.72 MB` (`4K`), `gbuff.mkv = 1.49 MB`. Note: `ffmpeg` clips EXR floats `> 1.0`, so Studio EXR packing uses OpenCV `IMREAD_UNCHANGED`.
- **End-to-end UE5 plate inside Spike B 4K Stage Compositor (`ue5_` run):** `p50 = 0.52 ms` / `p99 = 1.35 ms` GPU-resident (`p99 = 6.85 ms` w/ 1-slot 33 MB upload/4f), `+143 MiB` VRAM, verified 3D laser depth interleaving between ShaderBall (`5.4 m`) and pillars (`7.85 m`) + clean Brutal Sun sky swap.

### Spike B: Go WebGPU Relightable Stage Compositor + Beat-Warping
- **Verdict: GO** (`spikes/spike-b-compositor/`, see `spikes/spike-b-compositor/README.md`).
- **Native 4K (`3840×2160`) Compositor (RTX 3080 12 GB, `device.WaitIdle()` sync):**
  - GPU-resident ring: **`p50 = 0.51 ms` (`1946 FPS`)**, **`p99 = 1.51 ms`**.
  - With 33 MB 1-slot sync upload every 4th frame: **`p50 = 0.52 ms`**, **`p95 = 4.70 ms`**, **`p99 = 6.44 ms`** (fits 120 Hz `8.3 ms` budget).
- **Stage VRAM footprint (`nvidia-smi`):** `+210 MiB` (`693 -> 903 MiB`), leaving ~11 GB headroom for Phase 2 Stage FX + Studio.
- **2×2 Y-plane tiled 10-bit HEVC G-Buffer (`gbuff.mkv`):** Depth mean err `0.0078 m` (`p99 = 0.0506 m`), World Normal mean err `0.25°` (`p95 = 0.92°`), Matte IoU `1.0000`, decode `234.1–284.5 fps`.
- **NVDEC takeaway for Phase 7:** Raw GPU `-hwaccel cuda` decodes 4K 10-bit HEVC at **`168.7 fps`**, whereas piping uncompressed 33 MB/frame `rgba` over `ffmpeg` stdout drops to `23.4 fps`. Phase 7 Stage must decode via **`NV12`/YUV420p + WGSL YUV→RGB** or **Windows Media Foundation / GPU interop**.
- **Plate compression (`16` beats / `8 s` @ 4K 10-bit):** `rgb.mkv = 1.95 MB`, `gbuff.mkv = 1.77 MB` (`4.17 s` total gen+NVENC). Beat-warp Beat 4 error @ `105`/`120`/`136 BPM`: `0.000 ms`.

### Spike C: Upscaling & Frame-Rate Bake-Off + Cover-Comes-Alive
- **Verdict: GO** (`spikes/spike-c-upscale/README.md`).
- **Warm lit UE `5.8.4` `1440p` (`TS=4`, `30f`):** **`9.21 s`** (`0.307 s/frame`, `88.86 s` wall incl. UE boot) vs `1080p` `78.93 s` (`0.658 s/f`, initial lit compile).
- **Upscaling to `4K` (`3840×2160`):**
  - CUDA GPU Bicubic-CAS (`RTX 3080`): **`11.44 ms/f` (`1440p→4K`)**, `12.73 ms/f` (`1080p→4K`), `653.9 MiB` VRAM, `PSNR = 41.18 dB` (`41.77 dB` Lanczos).
  - CPU Lanczos: `19.43 ms/f` (`1080p→4K`), `21.68 ms/f` (`1440p→4K`).
  - **Locked default preset:** **`1440p@30fps → 4K GPU-CAS / TSR`** (visibly crisper bevels/text in `upscale_crop_compare.png`), falling back to `1080p@30fps → 4K` under queue deadline pressure.
- **`30 → 60 fps` optical flow & NVENC:** OpenCV DIS flow = `96.1 ms/f`; 1s 4K 10-bit HEVC = `1.11 s` / `1.24 MB` (`30 fps`) vs `1.61 s` / `1.83 MB` (`60 fps`). Live WGSL frame-blending makes offline `60 fps` RIFE optional.
- **Cover-Comes-Alive (CUDA):** **`MiDaS DPT_SwinV2_T_256`** (`dpt_swin2_tiny_256.pt`, `164.2 MB`) loads in `2.84 s`, runs in **`15.7–16.3 ms`** warm (`254.5 MiB` VRAM), and exports `72,962`-tri `.glb` displacement dioramas (`1.43 MB`) in `34.3–101.7 ms`. (`Depth-Anything-V2-Small-hf`, `TRELLIS.2`, and Blender installer blocked/throttled without proxy.)

### Spike D: Music + Vision Models (`ml-sidecar`)
- **Verdict: GO (Audio pipeline)** (`spikes/spike-d-ml/README.md`).
- **4-minute (`240 s`) 128 BPM track on RTX 3080 (`E:\colossus-ml-venv`, `torch 2.6.0+cu124`):**
  - `HTDemucs` (4 stems, CUDA): **`35.31 s`** (`0.147x` realtime), **`548.8 MiB`** peak VRAM.
  - `Beat This!` (`final0.ckpt`, CUDA): **`1.01 s`** (`0.29 s` load, `513` beats / `488` downbeats), **`260.7 MiB`** peak VRAM.
  - `librosa.beat.beat_track` (CPU): **`11.49 s`** (`129.2 BPM`).
  - **Total measured audio analysis:** **`47.81 s`** (`19.9%` of 240 s track) — strictly inside `<= 60 s` (`25%`) Go bar.
- **Vision / Diffusion budget:** `MiDaS DPT_SwinV2_T_256` **`86.9 ms`** (`249.6 MiB` VRAM); `1024×1024` FP16 4-step Diffusion UNet **`0.623 s`** (`1926.8 MiB` VRAM).
- **Network caveat:** HF Hub Xet/LFS CDN timed out from this network without VPN/proxy (`LAION-CLAP`, `Qwen2.5-VL`, `FLUX.1`, `TRELLIS.2` deferred until proxy/manual model drop; `D:\Ollama` already caches `gemma-4-12B-it-GGUF`).

### Spike E: Sharing RTX 3080 (Live Stage + Background Studio)
- **Verdict: GO WITH LEASE TIERS** (`spikes/spike-e-gpu-share/README.md`).
- **Live 4K Go WebGPU Stage (`120 Hz` loop w/ 1-slot `33 MB` upload / 4f, `BELOW_NORMAL_PRIORITY_CLASS` Studio jobs):**
  - Stage Baseline alone: `p50 = 0.52 ms`, `p95 = 5.03 ms`, `p99 = 5.88 ms`, `683 MiB` peak VRAM.
  - Stage + `HTDemucs` (`15.36 s`): `p50 = 0.52 ms`, `p95 = 7.29 ms`, `p99 = 12.61 ms`, `1703 MiB` peak VRAM (**60 Hz safe; pause during 120 Hz drops**).
  - Stage + `1024²` Diffusion UNet (`45%` VRAM cap, `24.45 s`): `p50 = 1.02 ms`, `p95 = 7.59 ms`, `p99 = 8.61 ms`, `2968 MiB` peak VRAM (**60 Hz safe & near-120 Hz safe in non-drop sections**).
  - Stage + Headless UE `5.8.4` MRQ (`1080p TS=4`, `51.47 s`): `p50 = 0.52 ms`, `p95 = 12.55 ms`, `p99 = 15.64 ms`, `2791 MiB` peak VRAM (**60 Hz safe; reserve for calm sections or Idle Screensaver Studio when running 120 Hz**).
- **Stage Live VRAM Ceiling:** `< 1.0 GB` compositor-only (~`1.5–2.5 GB` with Phase 2 particles/haze), leaving `~9+ GB` headroom on RTX 3080 12 GB.
