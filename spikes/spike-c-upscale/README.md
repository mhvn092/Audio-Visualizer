# Spike C — Upscaling & Frame-Rate Bake-Off + Cover-Comes-Alive

**Verdict: GO** (default preset locked to **`1440p@30fps → 4K GPU-CAS / TSR`** when headroom allows, **`1080p@30fps → 4K`** under tight queue pressure; **Cover-Comes-Alive** uses CUDA **`MiDaS DPT_SwinV2_T_256` + `trimesh` displacement diorama** in `~50 ms` warm).

## 1. Upscaling & Frame-Rate Bake-Off (`bakeoff.py`, `out/bakeoff_report.json`)

Measured across 30 matched lit frames of real UE `5.8.4` (`HeroVoidSeq`, `FinalImage` Lumen EXRs) on **RTX 3080 12 GB**:

- **Warm Lit UE `5.8.4` Render Speed (`1440p`, `TS=4`, `30f`):** `9.21 s` (`0.307 s/frame`, `88.86 s` wall incl. UE boot) vs `1080p` `78.93 s` (`0.658 s/f`, first lit run).
- **Upscaling to 4K (`3840×2160`):**
  - CPU Lanczos: `19.43 ms/f` (`1080p→4K`), `21.68 ms/f` (`1440p→4K`), `PSNR = 41.77 dB` (`1080p` vs `1440p`).
  - **CUDA PyTorch Bicubic + CAS (`RTX 3080`):** **`11.44 ms/f` (`1440p→4K`)**, **`12.73 ms/f` (`1080p→4K`)**, peak VRAM **`653.9 MiB`**, `PSNR = 41.18 dB`.
- **Visual inspection ([`out/upscale_crop_compare.png`](out/upscale_crop_compare.png)):** `1440p→4K GPU-CAS` preserves crisper bevels and `UNREAL ENGINE` relief lettering than `1080p→4K`.
- **Frame-rate (`30 → 60 fps`) vs NVENC:** OpenCV `DIS` optical flow runs at `96.1 ms/f` (`10.4 fps`); 1s NVENC 10-bit HEVC `4K` encodes in `1.11 s` (`1.24 MB` @ 30 fps) vs `1.61 s` (`1.83 MB` @ 60 fps). Stage's live WGSL beat-warp blend handles `30 → 60/120 Hz` playback without mandatory offline optical-flow bloat.

## 2. Cover-Comes-Alive (`cover_alive.py`, `out/cover_alive/cover_alive_report.json`)

- **Network blocker note:** `Depth-Anything-V2-Small-hf` & `TRELLIS.2` LFS weights on `huggingface.co` / `hf-mirror` timed out without proxy, and `download.blender.org` throttled at `~10–212 KB/s`; **MiDaS `DPT_SwinV2_T_256`** (`dpt_swin2_tiny_256.pt`, `164.2 MB`, `timm==0.6.13`) downloaded cleanly from GitHub Releases at `4.12 MB/s`.
- **RTX 3080 CUDA timing across 3 real album covers (`assets/album_*.jpg`):**
  - Model load: `2.84 s`, peak VRAM: **`254.5 MiB`**.
  - Depth inference: `595.9 ms` (cold frame 0) → **`16.3 ms` / `15.7 ms`** (warm covers).
  - Displacement `.glb` diorama build (`36,864` verts, `72,962` tris, `1.43 MB`): **`34.3–101.7 ms`**.
- **Visual inspection:** [`out/cover_alive/cover_1_depth.png`](out/cover_alive/cover_1_depth.png) & [`out/cover_alive/cover_2_depth.png`](out/cover_alive/cover_2_depth.png) cleanly isolate silhouettes and monolith geometry.
