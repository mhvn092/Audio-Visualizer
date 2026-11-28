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
| Blender 4.x | **Not installed yet** | Needed for Spike C retopology / VAT bakes (`winget install BlenderFoundation.Blender`) |
| `uv` | **Not installed yet** | Needed for `sidecars/ml` (`winget install astral-sh.uv`) |
| ComfyUI | **Not installed yet** | Needed for Spike C/D generators (recommend `E:\ComfyUI`) |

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
- *Pending.*

### Spike D: Music + Vision Models (`ml-sidecar`)
- *Pending.*

### Spike E: Sharing RTX 3080 (Live Stage + Background Studio)
- *Pending.*
