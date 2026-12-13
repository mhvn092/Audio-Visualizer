"""Colossus Phase 4 Python ML Sidecar Server.

Exposes a zero-dependency stdlib HTTP/JSON API on 127.0.0.1:8765 for:
  - GET  /health  -> sidecar readiness, CUDA status, cached model availability
  - POST /analyze -> Beat This! beats/downbeats, optional HTDemucs 4-stem envelopes,
                     librosa key/mode, sections, moments, and 50 Hz onset envelope
  - POST /cover   -> MiDaS DPT_SwinV2_T_256 depth contrast, foreground %, subject bounds

Uses pre-cached offline weights under E:/torch-cache & E:/hf-cache by default.
"""

from __future__ import annotations

import argparse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
import threading
import time
import traceback
from typing import Any

os.environ.setdefault("HF_HOME", "E:/hf-cache")
os.environ.setdefault("TORCH_HOME", "E:/torch-cache")

import librosa
import numpy as np
from PIL import Image
import soundfile as sf
import torch


MAJOR_PROFILE = np.array(
    [6.35, 2.23, 3.48, 2.33, 4.38, 4.09, 2.52, 5.19, 2.39, 3.66, 2.29, 2.88],
    dtype=np.float32,
)
MINOR_PROFILE = np.array(
    [6.33, 2.68, 3.52, 5.38, 2.60, 3.53, 2.54, 4.75, 3.98, 2.69, 3.34, 3.17],
    dtype=np.float32,
)
PITCH_NAMES = ["C", "C#", "D", "D#", "E", "F", "F#", "G", "G#", "A", "A#", "B"]


class ModelRegistry:
    """Thread-safe lazy loader for cached CUDA/CPU ML models."""

    def __init__(self, device: str | None = None):
        self.device = device or ("cuda" if torch.cuda.is_available() else "cpu")
        self._lock = threading.Lock()
        self._beat_this = None
        self._beat_this_err: str | None = None
        self._htdemucs = None
        self._htdemucs_err: str | None = None
        self._midas = None
        self._midas_tf = None
        self._midas_err: str | None = None

    def get_beat_this(self):
        with self._lock:
            if self._beat_this is None and self._beat_this_err is None:
                try:
                    from beat_this.inference import File2Beats

                    ckpt = os.path.join(
                        os.environ["TORCH_HOME"],
                        "hub",
                        "checkpoints",
                        "beat_this-final0.ckpt",
                    )
                    if not os.path.exists(ckpt):
                        raise FileNotFoundError(f"missing checkpoint: {ckpt}")
                    self._beat_this = File2Beats(
                        checkpoint_path=ckpt, device=self.device, dbn=False
                    )
                except Exception as exc:
                    self._beat_this_err = str(exc)
            return self._beat_this, self._beat_this_err

    def get_htdemucs(self):
        with self._lock:
            if self._htdemucs is None and self._htdemucs_err is None:
                try:
                    from demucs.pretrained import get_model

                    model = get_model("htdemucs")
                    model.to(self.device)
                    model.eval()
                    self._htdemucs = model
                except Exception as exc:
                    self._htdemucs_err = str(exc)
            return self._htdemucs, self._htdemucs_err

    def get_midas(self):
        with self._lock:
            if self._midas is None and self._midas_err is None:
                try:
                    hub_dir = os.path.join(os.environ["TORCH_HOME"], "hub")
                    midas_repo = os.path.join(hub_dir, "intel-isl_MiDaS_master")
                    weights = os.path.join(hub_dir, "checkpoints", "dpt_swin2_tiny_256.pt")
                    if not os.path.isdir(midas_repo) or not os.path.exists(weights):
                        raise FileNotFoundError(
                            f"missing MiDaS local cache at {midas_repo} / {weights}"
                        )
                    model = torch.hub.load(
                        midas_repo,
                        "DPT_SwinV2_T_256",
                        pretrained=False,
                        source="local",
                        trust_repo=True,
                    )
                    state = torch.load(weights, map_location="cpu", weights_only=True)
                    model.load_state_dict(state)
                    model = model.to(self.device).eval()
                    tf = torch.hub.load(
                        midas_repo, "transforms", source="local", trust_repo=True
                    ).swin256_transform
                    self._midas = model
                    self._midas_tf = tf
                except Exception as exc:
                    self._midas_err = str(exc)
            return self._midas, self._midas_tf, self._midas_err


def estimate_key_mode(y: np.ndarray, sr: int) -> tuple[str, str]:
    chroma = librosa.feature.chroma_stft(y=y, sr=sr)
    mean_c = np.mean(chroma, axis=1)
    norm = np.linalg.norm(mean_c)
    if norm <= 1e-8:
        return "C", "minor"
    mean_c = mean_c / norm

    best_score = -1e9
    best_key = "C"
    best_mode = "major"
    for shift in range(12):
        maj_rot = np.roll(MAJOR_PROFILE, shift)
        maj_rot = maj_rot / np.linalg.norm(maj_rot)
        s_maj = float(np.dot(mean_c, maj_rot))
        if s_maj > best_score:
            best_score = s_maj
            best_key = PITCH_NAMES[shift]
            best_mode = "major"

        min_rot = np.roll(MINOR_PROFILE, shift)
        min_rot = min_rot / np.linalg.norm(min_rot)
        s_min = float(np.dot(mean_c, min_rot))
        if s_min > best_score:
            best_score = s_min
            best_key = PITCH_NAMES[shift]
            best_mode = "minor"
    return best_key, best_mode


def derive_sections_and_moments(
    loudness: np.ndarray,
    brightness: np.ndarray,
    onset_env: np.ndarray,
    hop_sec: float,
    dur_sec: float,
    bpm: float,
) -> tuple[list[dict[str, Any]], list[dict[str, Any]]]:
    n = len(loudness)
    if n < 10 or dur_sec <= 0:
        return [
            {
                "start_sec": 0.0,
                "end_sec": float(dur_sec),
                "kind": "drop",
                "energy": 0.6,
                "intensity": 0.6,
                "brightness": 0.5,
                "label": "Main",
            }
        ], []

    # Smooth into ~4-second phrase windows for stable section structure.
    win_frames = max(8, int(round(4.0 / hop_sec)))
    boundaries = list(range(0, n, win_frames))
    if boundaries[-1] != n:
        boundaries.append(n)

    raw_blocks = []
    for i in range(len(boundaries) - 1):
        a, b = boundaries[i], boundaries[i + 1]
        if b <= a:
            continue
        e = float(np.mean(loudness[a:b]))
        br = float(np.mean(brightness[a:b]))
        pk = float(np.max(onset_env[a:b]))
        raw_blocks.append(
            {
                "start_sec": a * hop_sec,
                "end_sec": min(dur_sec, b * hop_sec),
                "energy": e,
                "brightness": br,
                "peak": pk,
            }
        )

    # Merge neighboring blocks that belong to the same gross energy/kind bucket.
    def classify(idx: int, total: int, cur: dict, prev: dict | None, nxt: dict | None) -> str:
        e = cur["energy"]
        if idx == 0 and e < 0.55 and dur_sec >= 20.0:
            return "intro"
        if idx >= total - 1 and e < 0.50 and dur_sec >= 20.0:
            return "outro"
        if nxt is not None and (nxt["energy"] - e) > 0.16:
            return "build"
        if prev is not None and e < 0.42 and (prev["energy"] - e) > 0.14:
            return "break"
        if e >= 0.62:
            return "drop"
        return "build" if (nxt is not None and nxt["energy"] > e + 0.08) else "break"

    classified = []
    m_blocks = len(raw_blocks)
    for i, blk in enumerate(raw_blocks):
        prev_b = raw_blocks[i - 1] if i > 0 else None
        nxt_b = raw_blocks[i + 1] if i + 1 < m_blocks else None
        kind = classify(i, m_blocks, blk, prev_b, nxt_b)
        classified.append({**blk, "kind": kind})

    sections: list[dict[str, Any]] = []
    for item in classified:
        if (
            sections
            and sections[-1]["kind"] == item["kind"]
            and (sections[-1]["end_sec"] - sections[-1]["start_sec"]) < 60.0
        ):
            prev = sections[-1]
            span_prev = max(1e-3, prev["end_sec"] - prev["start_sec"])
            span_cur = max(1e-3, item["end_sec"] - item["start_sec"])
            tot = span_prev + span_cur
            prev["energy"] = (prev["energy"] * span_prev + item["energy"] * span_cur) / tot
            prev["brightness"] = (prev["brightness"] * span_prev + item["brightness"] * span_cur) / tot
            prev["intensity"] = max(prev["intensity"], min(1.0, item["energy"] * 0.7 + item["peak"] * 0.3))
            prev["end_sec"] = item["end_sec"]
        else:
            sections.append(
                {
                    "start_sec": round(item["start_sec"], 3),
                    "end_sec": round(item["end_sec"], 3),
                    "kind": item["kind"],
                    "energy": round(min(1.0, max(0.0, item["energy"])), 4),
                    "intensity": round(min(1.0, max(0.0, item["energy"] * 0.7 + item["peak"] * 0.3)), 4),
                    "brightness": round(min(1.0, max(0.0, item["brightness"])), 4),
                    "label": item["kind"].title(),
                }
            )

    moments: list[dict[str, Any]] = []
    for i in range(1, len(sections)):
        prev_s, cur_s = sections[i - 1], sections[i]
        delta = cur_s["energy"] - prev_s["energy"]
        if cur_s["kind"] == "drop" and delta >= 0.14:
            moments.append(
                {
                    "at_sec": cur_s["start_sec"],
                    "kind": "drop",
                    "strength": round(min(1.0, 0.55 + delta * 1.5), 4),
                    "note": f"Drop entry (ΔE={delta:+.2f})",
                }
            )
        elif cur_s["kind"] == "build" and delta >= 0.08:
            moments.append(
                {
                    "at_sec": cur_s["start_sec"],
                    "kind": "riser",
                    "strength": round(min(1.0, 0.45 + delta * 1.4), 4),
                    "note": f"Build-up transition",
                }
            )
        elif cur_s["kind"] == "break" and delta <= -0.15:
            moments.append(
                {
                    "at_sec": cur_s["start_sec"],
                    "kind": "silence" if cur_s["energy"] < 0.22 else "impact",
                    "strength": round(min(1.0, 0.45 + abs(delta)), 4),
                    "note": "Breakdown transition",
                }
            )

    # Round remaining floats cleanly.
    for sec in sections:
        sec["start_sec"] = round(sec["start_sec"], 3)
        sec["end_sec"] = round(sec["end_sec"], 3)
        sec["energy"] = round(sec["energy"], 4)
        sec["intensity"] = round(sec["intensity"], 4)
        sec["brightness"] = round(sec["brightness"], 4)

    return sections, moments


def compute_htdemucs_envelopes(
    registry: ModelRegistry, audio_path: str, target_hz: float = 5.0
) -> dict[str, Any] | None:
    model, err = registry.get_htdemucs()
    if model is None:
        return None
    from demucs.apply import apply_model

    wav_np, sr = sf.read(audio_path, dtype="float32", always_2d=True)
    # Transpose (N, C) -> (C, N)
    wav_ch = wav_np.T
    if wav_ch.shape[0] == 1:
        wav_ch = np.repeat(wav_ch, 2, axis=0)
    elif wav_ch.shape[0] > 2:
        wav_ch = wav_ch[:2]

    model_sr = int(getattr(model, "samplerate", 44100))
    if sr != model_sr:
        resampled = [
            librosa.resample(wav_ch[c], orig_sr=sr, target_sr=model_sr)
            for c in range(2)
        ]
        wav_ch = np.stack(resampled, axis=0)

    mix = torch.from_numpy(wav_ch).unsqueeze(0).to(registry.device)
    with torch.no_grad():
        stems = apply_model(model, mix, shifts=1, split=True, overlap=0.25, progress=False)
    if registry.device == "cuda":
        torch.cuda.synchronize()

    # stems shape: (1, S, C, T) matching model.sources (usually ['drums','bass','other','vocals'])
    stems_cpu = stems.squeeze(0).cpu().numpy()
    hop = max(1, int(round(model_sr / target_hz)))
    names = list(model.sources)
    out: dict[str, Any] = {"sample_rate_hz": float(target_hz)}
    for idx, name in enumerate(names):
        if name not in ("drums", "bass", "vocals", "other"):
            continue
        mono = np.mean(np.abs(stems_cpu[idx]), axis=0)
        n_frames = max(1, len(mono) // hop)
        trimmed = mono[: n_frames * hop].reshape(n_frames, hop)
        rms = np.sqrt(np.mean(trimmed * trimmed, axis=1))
        peak = float(np.percentile(rms, 98)) if len(rms) > 0 else 1.0
        scale = max(1e-4, peak)
        normed = np.clip(rms / scale, 0.0, 1.0)
        out[name] = [round(float(v), 4) for v in normed]
    return out


def analyze_audio(
    registry: ModelRegistry, audio_path: str, run_stems: bool = True
) -> dict[str, Any]:
    if not audio_path or not os.path.exists(audio_path):
        raise FileNotFoundError(f"audio_path does not exist: {audio_path}")

    models_used: list[str] = []
    y, sr = librosa.load(audio_path, sr=22050, mono=True)
    dur_sec = float(len(y) / sr)

    # 1. Beats & Downbeats: Beat This! primary, librosa fallback.
    beats_list: list[float] = []
    downbeats_list: list[float] = []
    bpm = 0.0
    f2b, bt_err = registry.get_beat_this()
    if f2b is not None:
        bt_beats, bt_down = f2b(audio_path)
        if registry.device == "cuda":
            torch.cuda.synchronize()
        beats_list = [round(float(x), 4) for x in bt_beats]
        downbeats_list = [round(float(x), 4) for x in bt_down]
        models_used.append("beat_this")
    else:
        tempo, beat_frames = librosa.beat.beat_track(y=y, sr=sr)
        bpm = float(np.atleast_1d(tempo)[0])
        beat_times = librosa.frames_to_time(beat_frames, sr=sr)
        beats_list = [round(float(x), 4) for x in beat_times]
        downbeats_list = beats_list[::4]
        models_used.append(f"librosa_beat(fallback:{bt_err})")

    if len(beats_list) >= 2:
        diffs = np.diff(np.array(beats_list, dtype=np.float64))
        valid = diffs[(diffs > 0.22) & (diffs < 1.5)]
        if len(valid) > 0:
            bpm = float(60.0 / np.median(valid))

    # 2. 50 Hz onset + loudness + spectral centroid -> sections, moments, key/mode.
    hop_sec = 0.02
    hop_len = max(128, int(round(sr * hop_sec)))
    actual_hop_sec = float(hop_len / sr)
    rms = librosa.feature.rms(y=y, hop_length=hop_len)[0]
    cent = librosa.feature.spectral_centroid(y=y, sr=sr, hop_length=hop_len)[0]
    onset_env = librosa.onset.onset_strength(y=y, sr=sr, hop_length=hop_len)

    rms_norm = rms / max(1e-5, float(np.percentile(rms, 98))) if len(rms) else rms
    rms_norm = np.clip(rms_norm, 0.0, 1.0)
    cent_norm = np.clip(cent / 6000.0, 0.0, 1.0)
    onset_norm = onset_env / max(1e-5, float(np.percentile(onset_env, 98))) if len(onset_env) else onset_env
    onset_norm = np.clip(onset_norm, 0.0, 1.0)

    key_name, mode_name = estimate_key_mode(y, sr)
    sections, moments = derive_sections_and_moments(
        rms_norm, cent_norm, onset_norm, actual_hop_sec, dur_sec, bpm
    )
    models_used.append("librosa_structure_key")

    # 3. Optional HTDemucs 4-stem envelopes (only if requested & cached).
    stems_dict = None
    if run_stems:
        stems_dict = compute_htdemucs_envelopes(registry, audio_path)
        if stems_dict is not None:
            models_used.append("htdemucs")

    resp: dict[str, Any] = {
        "bpm": round(float(bpm), 2),
        "beats": beats_list,
        "downbeats": downbeats_list,
        "duration_sec": round(dur_sec, 4),
        "key": key_name,
        "mode": mode_name,
        "sections": sections,
        "moments": moments,
        "onset_envelope": [round(float(v), 4) for v in onset_norm],
        "onset_hop_sec": round(actual_hop_sec, 6),
        "models_used": models_used,
    }
    if stems_dict is not None:
        resp["stems"] = stems_dict
    return resp


def analyze_cover_depth(registry: ModelRegistry, cover_path: str) -> dict[str, Any]:
    if not cover_path or not os.path.exists(cover_path):
        raise FileNotFoundError(f"cover_path does not exist: {cover_path}")

    im_np = np.array(Image.open(cover_path).convert("RGB"))
    model, tf, err = registry.get_midas()
    model_used = "midas_swinv2_tiny_256"
    if model is not None and tf is not None:
        inp = tf(im_np).to(registry.device)
        with torch.no_grad():
            pred = model(inp)
            if pred.ndim == 3:
                pred = pred.unsqueeze(1)
            pred = torch.nn.functional.interpolate(
                pred,
                size=im_np.shape[:2],
                mode="bicubic",
                align_corners=False,
            ).squeeze()
        if registry.device == "cuda":
            torch.cuda.synchronize()
        depth = pred.detach().cpu().numpy().astype(np.float32)
    else:
        # Pure-CPU luminance/center-weighted saliency fallback when MiDaS cache is absent.
        model_used = f"cpu_saliency_fallback({err})"
        gray = np.mean(im_np.astype(np.float32) / 255.0, axis=2)
        gy, gx = np.gradient(gray)
        depth = np.hypot(gx, gy)

    dmin, dmax = float(np.min(depth)), float(np.max(depth))
    norm_d = (depth - dmin) / max(1e-6, (dmax - dmin))
    p10, p90 = np.percentile(norm_d, [10, 90])
    depth_contrast = float(np.clip(p90 - p10, 0.0, 1.0))

    thresh = float(np.median(norm_d) + 0.14)
    fg_mask = norm_d >= thresh
    fg_pct = float(np.mean(fg_mask))
    ys, xs = np.where(fg_mask)
    h, w = norm_d.shape
    if len(xs) > 0 and len(ys) > 0:
        x0, x1 = float(np.min(xs) / w), float(np.max(xs) / w)
        y0, y1 = float(np.min(ys) / h), float(np.max(ys) / h)
        bounds = [round(x0, 4), round(y0, 4), round(max(0.01, x1 - x0), 4), round(max(0.01, y1 - y0), 4)]
    else:
        bounds = [0.2, 0.2, 0.6, 0.6]

    return {
        "depth_contrast": round(depth_contrast, 4),
        "foreground_pct": round(fg_pct, 4),
        "subject_bounds": bounds,
        "model_used": model_used,
    }


def make_handler(registry: ModelRegistry):
    class SidecarHandler(BaseHTTPRequestHandler):
        def _send_json(self, status: int, obj: Any):
            raw = json.dumps(obj).encode("utf-8")
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(raw)))
            self.end_headers()
            self.wfile.write(raw)

        def _read_json(self) -> dict[str, Any]:
            length = int(self.headers.get("Content-Length", "0"))
            raw = self.rfile.read(length) if length > 0 else b"{}"
            return json.loads(raw.decode("utf-8"))

        def log_message(self, format: str, *args):
            # Concise server log line.
            print(f"[ml-sidecar] {self.address_string()} - {format % args}", flush=True)

        def do_GET(self):
            if self.path == "/health":
                self._send_json(
                    200,
                    {
                        "status": "ok",
                        "device": registry.device,
                        "cuda": torch.cuda.is_available(),
                        "torch_home": os.environ.get("TORCH_HOME", ""),
                    },
                )
                return
            self._send_json(404, {"error": f"unknown endpoint: {self.path}"})

        def do_POST(self):
            t0 = time.perf_counter()
            try:
                body = self._read_json()
                if self.path == "/analyze":
                    audio_path = str(body.get("audio_path", ""))
                    run_stems = bool(body.get("stems", True))
                    res = analyze_audio(registry, audio_path, run_stems=run_stems)
                    print(
                        f"[ml-sidecar] /analyze {os.path.basename(audio_path)} -> "
                        f"{time.perf_counter()-t0:.2f}s models={res.get('models_used')}",
                        flush=True,
                    )
                    self._send_json(200, res)
                    return
                if self.path == "/cover":
                    cover_path = str(body.get("cover_path", ""))
                    res = analyze_cover_depth(registry, cover_path)
                    print(
                        f"[ml-sidecar] /cover {os.path.basename(cover_path)} -> "
                        f"{(time.perf_counter()-t0)*1000:.1f}ms model={res.get('model_used')}",
                        flush=True,
                    )
                    self._send_json(200, res)
                    return
                self._send_json(404, {"error": f"unknown endpoint: {self.path}"})
            except FileNotFoundError as exc:
                self._send_json(400, {"error": str(exc)})
            except Exception as exc:
                traceback.print_exc()
                self._send_json(500, {"error": str(exc)})

    return SidecarHandler


def main():
    parser = argparse.ArgumentParser(description="Colossus Phase 4 Python ML Sidecar")
    parser.add_argument("--host", default="127.0.0.1")
    parser.add_argument("--port", type=int, default=8765)
    parser.add_argument("--device", default=None, help="cuda or cpu (auto-detected if omitted)")
    args = parser.parse_args()

    registry = ModelRegistry(device=args.device)
    srv = ThreadingHTTPServer((args.host, args.port), make_handler(registry))
    print(
        f"[ml-sidecar] listening on http://{args.host}:{args.port} "
        f"(device={registry.device}, TORCH_HOME={os.environ.get('TORCH_HOME')})",
        flush=True,
    )
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        print("\n[ml-sidecar] shutting down...", flush=True)
        srv.server_close()


if __name__ == "__main__":
    main()
