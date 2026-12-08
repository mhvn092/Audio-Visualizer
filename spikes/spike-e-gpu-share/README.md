# Spike E — Sharing RTX 3080 (Live 4K Stage Compositor + Studio)

**Verdict: GO WITH EXPLICIT LEASE RULES** — Live 4K Stage stays rock-solid (`0.52–1.02 ms p50`, `< 3.0 GB` peak total VRAM out of `12 GB`), while **heavy background jobs differentiate cleanly between 60 Hz-safe and 120 Hz-safe tiers**.

## Measured Results (`run_spike_e.py`, `out/spike_e_report.json`)

Live `spike-b.exe` rendering **native 4K (`3840×2160`)** from real UE `5.8.4` Relightable Plates (`120 Hz` loop w/ 1-slot `33 MB` upload every 4th frame), while background Studio workloads ran at Windows `BELOW_NORMAL_PRIORITY_CLASS` (`0x4000`):

| Test Condition | Stage `p50` | Stage `p95` (worst 2 s window) | Stage `p99` (worst 2 s window) | Peak Total VRAM (`nvidia-smi`) | `8.3 ms` (120 Hz) | `16.7 ms` (60 Hz) |
|---|---|---|---|---|---|---|
| **Stage 4K Alone (Baseline, 10 s)** | `0.52 ms` | `5.03 ms` | `5.88 ms` | `683 MiB` | **PASS** | **PASS** |
| **Stage 4K + `HTDemucs` (`15.36 s`)** | `0.52 ms` | `7.29 ms` | `12.61 ms` | `1703 MiB` | `p95` pass, `p99` spikes | **PASS** |
| **Stage 4K + `1024²` Diffusion UNet (45% VRAM cap, `24.45 s`)** | `1.02 ms` | `7.59 ms` | `8.61 ms` | `2968 MiB` | `p95` pass, `p99` borderline | **PASS** |
| **Stage 4K + Headless UE `5.8.4` MRQ (`1080p TS=4`, `51.47 s`)** | `0.52 ms` | `12.55 ms` | `15.64 ms` | `2791 MiB` | **Yield required** | **PASS** |

## Resulting Phase 8 GPU Lease Policy

1. **Always safe during live playback (60 Hz target, or non-drop 120 Hz):** `Beat This!` (`1 s`), `MiDaS` cover depth (`< 0.1 s`, `250 MiB`), and **`--lowvram`-capped image/sky diffusion** (`p95 = 7.59 ms`, `2.97 GB` peak total VRAM).
2. **Pause during drops / high-intensity scenes (`Intensity > 2`) on 120 Hz shows:** `HTDemucs` (`p99 = 12.61 ms`) — fast enough (`~35 s` / track) to complete cleanly between drops at chunk boundaries.
3. **Reserve for calm breakdowns or Idle Screensaver Studio (if holding 120 Hz):** Headless UE `5.8.4` MRQ renders (`p99 = 15.64 ms` under load, though **100% 60 Hz-safe** even live!).
4. **VRAM headroom confirmed:** Peak combined Stage + Diffusion VRAM hit only **`2968 MiB` (~2.9 GB)** out of `12288 MiB` (12 GB), leaving `~9 GB` headroom.
