# Spike D — Music + Vision Models (`ml-sidecar`)

**Verdict: GO (Audio pipeline `47.8 s` total for a `240 s` track ≤ `60 s` target!)**; HF Hub CDN models need proxy/manual weights on restricted networks.

## Measured Benchmark (RTX 3080 12 GB, 4-minute / `240 s` 128 BPM track, `out/ml_report.json`)

| Stage | Model / Tool | Time (`240 s` audio / cover) | Peak CUDA VRAM | Status & Source |
|---|---|---|---|---|
| **Stems (4 stems)** | `HTDemucs` (`demucs==4.1.0`, CUDA) | **`35.31 s`** (`0.147x` RT; ~5.8s GPU core) | **`548.8 MiB`** | **Tested** (`dl.fbaipublicfiles.com`, `80.2 MB` in `10.4 s`) |
| **Beats & Downbeats** | `Beat This!` (`final0.ckpt`, CUDA) | **`1.01 s`** (`0.29 s` load; `513` beats) | **`260.7 MiB`** | **Tested** (`cloud.cp.jku.at`, `77.3 MB` in `11 s`) |
| **Tempo / Onsets** | `librosa.beat.beat_track` (CPU) | **`11.49 s`** (`129.2 BPM`, `477` beats) | `0 MiB` | **Tested** |
| **Total Audio Pipeline** | Combined (`HTDemucs + Beat This! + Librosa`) | **`47.81 s`** (`19.9%` of 240 s track) | `548.8 MiB` peak | **PASSES `<= 60 s` GO BAR** |
| **Cover Depth** | `MiDaS DPT_SwinV2_T_256` (CUDA) | **`86.9 ms`** (`15.7 ms` warm; `0.78 s` load) | **`249.6 MiB`** | **Tested** (GitHub Releases, `164.2 MB`) |
| **Diffusion Gen Budget** | `diffusers` `1024×1024` FP16 4-step UNet | **`0.623 s`** (4 denoising steps) | **`1926.8 MiB`** | **Tested** locally (`aivg` CUDA cache) |
| **Audio-Text / VLM / FLUX weights** | `LAION-CLAP`, `Qwen2.5-VL`, `FLUX.1`, `TRELLIS.2` | *Not timed* | — | HF LFS CDN unreachable here without proxy; `D:\Ollama` already hosts `gemma-4-12B-it-GGUF Q4_K_M` locally |

- **Environment setup note:** Managed via `uv` (`E:\colossus-ml-venv`, Python 3.12) linked to existing `torch 2.6.0+cu124` + `torchaudio 2.6.0+cu124` via `.pth`, keeping all caches on `E:\` (`E:\torch-cache`, `E:\uv-cache`, `E:\ComfyUI` cloned). Use `--no-deps` with `uv pip` so CPU `torch` never shadows CUDA.
