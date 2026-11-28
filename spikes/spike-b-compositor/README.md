# Spike B — Go WebGPU Relightable Stage Compositor + Beat-Warping

**Verdict: GO** (with clear Phase 7 decode takeaway: use `NV12`/GPU zero-copy decode instead of raw 4K RGBA CPU piping).

## What was tested

1. **Offline 10-bit HEVC Relightable Plate Gen (`plate_gen.go` + `plate_gen.wgsl`):** Rendered 240 frames (`16` beats @ `120 BPM`, `30 fps`) of a Hero-in-the-Void chrome monolith + halo rings at `1920×1080` RGB (`hevc_nvenc` `main10` `p010le` → 4K `3840×2160` `rgb.mkv`) and `960×540` 2×2 Y-plane tiled `1920×1080` G-Buffer (`gbuff.mkv`: TL = Depth, TR = OctNormal.X, BL = OctNormal.Y, BR = Matte; zero YUV 4:2:0 chroma subsampling).
2. **Hardware NVDEC Decode & G-Buffer Round-Trip (`decoder.go`):** Measured pure GPU `-hwaccel cuda` decode (`-f null`), CPU-piped `rgba` / `gray16le`, beat-warping accuracy across `105`/`120`/`136 BPM`, and round-trip Depth / Normal / Matte error against uncompressed float16 GPU ground truth.
3. **Native 4K WebGPU Compositor (`compositor.wgsl` + `main.go`):** Evaluated beat-warped frame blending, depth-occluded 4K laser fans sitting behind hero torso & in front of outer halo, 3-light World-Normal live relighting, live backdrop swapping (**Low-Key Void** vs **High-Key Brutal Sun**), and AgX tonemap + dither on RTX 3080 12 GB.

## Measured Numbers (NVIDIA RTX 3080 12 GB, Driver 621.14)

| Metric | Measured Result | Target / Bar |
|---|---|---|
| Plate Gen (240f, GPU + 4K NVENC + G-Buffer NVENC) | `4.17 s` (`609.9 ms` GPU, `3564.8 ms` NVENC) | Fast offline turnaround |
| Plate Disk Size (16 beats / 8 s @ 4K 10-bit) | `rgb.mkv = 1.95 MB`, `gbuff.mkv = 1.77 MB` | Compact Vault footprint |
| NVDEC Decode (`4K 10-bit HEVC`, GPU `-f null`) | `168.7 fps` (`1.42 s` for 240f) | Real-time pre-roll |
| NVDEC Decode (`gbuff.mkv` tiled `gray16le` pipe) | `234.1 fps` (peaks up to `284.5 fps`) | Real-time pre-roll |
| NVDEC Decode (`4K` raw `rgba` stdout pipe — bottleneck!) | `23.4 fps` (`33 MB/frame` CPU swscale+pipe) | **Use `NV12` / WMF GPU interop in Phase 7** |
| G-Buffer Round-Trip Depth Error | `0.0078 m` mean, `0.0506 m` p99 (`7.8 mm` avg) | Clean laser occlusion |
| G-Buffer Round-Trip World Normal Error | `0.25°` mean, `0.92°` p95 | `< 5°` (well inside bar) |
| Foreground Cutout Matte IoU | `1.0000` | Crisp sky/shell swap |
| Beat-Warp Beat 4 Timing Error (`105`, `120`, `136 BPM`) | `0.000 ms` across all 3 tempos | `< 15 ms` |
| **Native 4K Compositor (GPU-resident ring)** | **`p50 = 0.51 ms` (`1946 FPS`), `p99 = 1.51 ms`** | `<= 8.3 ms` (120 Hz) |
| **Native 4K Compositor (1-slot 33 MB upload / 4 frames)** | **`p50 = 0.52 ms`, `p95 = 4.70 ms`, `p99 = 6.44 ms`** | `<= 8.3 ms` (120 Hz) |
| **Stage VRAM Delta (`nvidia-smi`)** | **`+210 MiB`** (`693 MiB -> 903 MiB`) | `<= 2560 MiB` |

## Proof Artifacts & Repro

- Run benchmark & regenerate outputs: `go run ./spikes/spike-b-compositor`
- [`out/void_relight_lasers.png`](out/void_relight_lasers.png) — Low-Key Hero-in-the-Void: lasers cleanly pass behind torso & in front of halo; cyan kick/rim relighting on normals.
- [`out/highkey_sky_swap.png`](out/highkey_sky_swap.png) — High-Key Brutal Sun: same decoded hero plate composited cleanly over sunlit sky with warm normal bounce and zero dark fringe.
- [`out/gbuff_debug.png`](out/gbuff_debug.png) — Side-by-side unpacked Depth + Matte (left) and World Normals (right) after 10-bit HEVC round-trip.
- [`out/bench_report.json`](out/bench_report.json) — Raw JSON timings.
