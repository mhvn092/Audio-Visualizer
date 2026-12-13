# Phase 4 Python ML Sidecar (`sidecars/ml`)

Optional localhost HTTP/JSON sidecar running in the CUDA Python environment (`E:\colossus-ml-venv`) using pre-cached models under `E:\torch-cache` and `E:\hf-cache`.

When this sidecar is not running, the Go engine (`internal/listen` + `cmd/analyze`) automatically falls back to pure-Go offline WAV/cover/mood analysis with zero Python dependencies.

## Endpoints
- `GET /health`: returns `{"status": "ok", "device": "cuda", "cuda": true, ...}`
- `POST /analyze`: body `{"audio_path": "<path>", "stems": true}` -> returns `SidecarResponse` JSON (`bpm`, `beats`, `downbeats`, `duration_sec`, `key`, `mode`, `sections`, `moments`, condensed 5 Hz `stems` from HTDemucs, and 50 Hz `onset_envelope`).
- `POST /cover`: body `{"cover_path": "<path>"}` -> returns `CoverDepthResult` JSON (`depth_contrast`, `foreground_pct`, `subject_bounds`, `model_used` via MiDaS `DPT_SwinV2_T_256`).

## Usage
```powershell
E:\colossus-ml-venv\Scripts\python.exe sidecars\ml\server.py
```
