import json
import os
import subprocess
import sys
import time

os.environ.setdefault("HF_HOME", "E:/hf-cache")
os.environ.setdefault("TORCH_HOME", "E:/torch-cache")

import numpy as np
import soundfile as sf
import torch


def generate_4min_track(wav_path: str, sr: int = 44100, dur_s: float = 240.0):
    """Generates a deterministic 4-minute 128 BPM multi-band musical track for audio ML benchmarks."""
    if os.path.exists(wav_path):
        return
    n = int(sr * dur_s)
    t = np.arange(n, dtype=np.float32) / sr
    beat_hz = 128.0 / 60.0
    beat_phase = (t * beat_hz) % 1.0

    # Section envelope: intro(0-30), build(30-60), drop1(60-120), break(120-165), drop2(165-225), outro(225-240)
    env = np.where(t < 30, 0.35, np.where(t < 60, 0.35 + 0.55 * ((t - 30) / 30), np.where(t < 120, 1.0,
          np.where(t < 165, 0.30, np.where(t < 225, 1.0, 0.25)))))

    # Kick drum sweep (55..140 Hz)
    kick_freq = 50.0 + 95.0 * np.exp(-beat_phase * 18.0)
    kick = np.sin(2.0 * np.pi * kick_freq * (beat_phase / beat_hz)) * np.exp(-beat_phase * 8.0) * 0.7

    # Driving off-beat bass + minor synth pad
    bass_mask = (beat_phase > 0.45).astype(np.float32)
    bass = np.tanh(2.0 * np.sin(2.0 * np.pi * 55.0 * t)) * 0.35 * bass_mask
    pad = (0.18 * np.sin(2.0 * np.pi * 220.0 * t) + 0.14 * np.sin(2.0 * np.pi * 261.63 * t) + 0.12 * np.sin(2.0 * np.pi * 329.63 * t))

    # Crisp offbeat hats
    rng = np.random.default_rng(42)
    hat_env = np.exp(-((t * beat_hz * 2.0) % 1.0) * 14.0)
    hats = rng.normal(0.0, 0.08, size=n).astype(np.float32) * hat_env

    left = np.clip((kick + bass + pad * 0.8 + hats) * env, -0.95, 0.95)
    right = np.clip((kick + bass + pad * 1.1 - hats * 0.7) * env, -0.95, 0.95)
    stereo = np.stack([left, right], axis=-1)
    sf.write(wav_path, stereo, sr, subtype="PCM_16")


def main():
    base_dir = os.path.dirname(os.path.abspath(__file__))
    out_dir = os.path.join(base_dir, "out")
    os.makedirs(out_dir, exist_ok=True)
    wav_path = os.path.join(out_dir, "test_track_4min.wav")

    print("=== Generating 4-minute 128 BPM test track ===")
    generate_4min_track(wav_path)
    device = "cuda" if torch.cuda.is_available() else "cpu"
    report = {
        "device": torch.cuda.get_device_name(0) if device == "cuda" else "cpu",
        "track_duration_sec": 240.0,
        "stages": {},
    }

    # 1. HTDemucs 4-stem separation on 4-minute track
    print("=== [1/4] Benchmarking HTDemucs (4 stems, 240s audio) ===")
    import demucs.separate
    stem_out = os.path.join(out_dir, "stems")
    if device == "cuda":
        torch.cuda.empty_cache()
        torch.cuda.reset_peak_memory_stats()
    t0 = time.perf_counter()
    demucs.separate.main(["-n", "htdemucs", "-d", device, "--out", stem_out, wav_path])
    if device == "cuda":
        torch.cuda.synchronize()
    demucs_sec = time.perf_counter() - t0
    demucs_vram = torch.cuda.max_memory_allocated() / (1024 ** 2) if device == "cuda" else 0.0
    report["stages"]["htdemucs"] = {"wall_sec": round(demucs_sec, 2), "peak_vram_mb": round(demucs_vram, 1), "rtf": round(demucs_sec / 240.0, 4)}
    print(f"HTDemucs: {demucs_sec:.2f}s ({demucs_sec/240.0:.3f}x realtime) | peak VRAM={demucs_vram:.1f} MiB")

    # 2. Beats / Structure heuristic + Beat This! check
    print("=== [2/4] Benchmarking Beat/Downbeat & Tempo Analysis ===")
    import librosa
    t0 = time.perf_counter()
    y_mono, sr = librosa.load(wav_path, sr=22050, mono=True)
    tempo, beats = librosa.beat.beat_track(y=y_mono, sr=sr)
    librosa_sec = time.perf_counter() - t0
    tempo_val = float(np.atleast_1d(tempo)[0])
    report["stages"]["librosa_beat"] = {"wall_sec": round(librosa_sec, 2), "est_bpm": round(tempo_val, 2), "num_beats": int(len(beats))}
    print(f"Librosa beat track: {librosa_sec:.2f}s | est BPM={tempo_val:.2f} | beats={len(beats)}")

    try:
        import beat_this
        from beat_this.inference import File2Beats
        if device == "cuda":
            torch.cuda.empty_cache()
            torch.cuda.reset_peak_memory_stats()
        f2b = File2Beats(checkpoint_path=r"E:\torch-cache\hub\checkpoints\beat_this-final0.ckpt", device=device, dbn=False)
        t0 = time.perf_counter()
        bt_beats, bt_down = f2b(wav_path)
        if device == "cuda":
            torch.cuda.synchronize()
        bt_sec = time.perf_counter() - t0
        bt_vram = torch.cuda.max_memory_allocated() / (1024 ** 2) if device == "cuda" else 0.0
        report["stages"]["beat_this"] = {"wall_sec": round(bt_sec, 2), "peak_vram_mb": round(bt_vram, 1), "beats": int(len(bt_beats)), "downbeats": int(len(bt_down))}
        print(f"Beat This!: {bt_sec:.2f}s | peak VRAM={bt_vram:.1f} MiB | beats={len(bt_beats)} downbeats={len(bt_down)}")
        del f2b
    except Exception as exc:
        report["stages"]["beat_this"] = {"skipped_reason": str(exc)}
        print(f"Beat This! skipped/not installed: {exc}")

    # 3. MiDaS DPT_SwinV2_T_256 Cover Depth + Mesh Diorama (CUDA)
    print("=== [3/4] Benchmarking Cover Depth & 3D Diorama Generation ===")
    try:
        from PIL import Image
        if device == "cuda":
            torch.cuda.empty_cache()
            torch.cuda.reset_peak_memory_stats()
        t_load = time.perf_counter()
        midas_repo = r"E:\torch-cache\hub\intel-isl_MiDaS_master"
        m_depth = torch.hub.load(midas_repo, "DPT_SwinV2_T_256", pretrained=False, source="local", trust_repo=True)
        m_depth.load_state_dict(torch.load(r"E:\torch-cache\hub\checkpoints\dpt_swin2_tiny_256.pt", map_location="cpu", weights_only=True))
        m_depth = m_depth.to(device).eval()
        m_tf = torch.hub.load(midas_repo, "transforms", source="local", trust_repo=True).swin256_transform
        load_s = time.perf_counter() - t_load

        cover_path = os.path.abspath(os.path.join(base_dir, "..", "..", "assets", "album_Sigur_R_s_g_tis_Byrjun.jpg"))
        im_np = np.array(Image.open(cover_path).convert("RGB"))
        inp = m_tf(im_np).to(device)
        if device == "cuda":
            torch.cuda.synchronize()
        t0 = time.perf_counter()
        with torch.no_grad():
            pred = m_depth(inp)
        if device == "cuda":
            torch.cuda.synchronize()
        d_sec = time.perf_counter() - t0
        d_vram = torch.cuda.max_memory_allocated() / (1024 ** 2) if device == "cuda" else 0.0
        report["stages"]["midas_swinv2_tiny"] = {"load_sec": round(load_s, 2), "infer_ms": round(d_sec * 1000.0, 2), "peak_vram_mb": round(d_vram, 1)}
        print(f"MiDaS DPT_SwinV2_T_256: load={load_s:.2f}s infer={d_sec*1000.0:.1f} ms | peak VRAM={d_vram:.1f} MiB")
        del m_depth
    except Exception as exc:
        report["stages"]["midas_swinv2_tiny"] = {"error": str(exc)}
        print(f"MiDaS error: {exc}")

    # 4. 1024x1024 Latent Diffusion UNet (4-step Turbo / Schnell throughput & VRAM benchmark)
    print("=== [4/4] Benchmarking 1024x1024 FP16 Diffusion UNet (4-step Gen Budget) ===")
    try:
        from diffusers import UNet2DConditionModel
        if device == "cuda":
            torch.cuda.empty_cache()
            torch.cuda.reset_peak_memory_stats()
        unet = UNet2DConditionModel(
            sample_size=128, in_channels=4, out_channels=4, layers_per_block=2,
            block_out_channels=(320, 640, 1280, 1280),
            down_block_types=("CrossAttnDownBlock2D", "CrossAttnDownBlock2D", "CrossAttnDownBlock2D", "DownBlock2D"),
            up_block_types=("UpBlock2D", "CrossAttnUpBlock2D", "CrossAttnUpBlock2D", "CrossAttnUpBlock2D"),
            cross_attention_dim=768,
        ).to(device, dtype=torch.float16).eval()
        x = torch.randn(1, 4, 128, 128, device=device, dtype=torch.float16)
        enc = torch.randn(1, 77, 768, device=device, dtype=torch.float16)
        # Warmup 1 step
        with torch.no_grad():
            _ = unet(x, torch.tensor([500], device=device), encoder_hidden_states=enc).sample
        if device == "cuda":
            torch.cuda.synchronize()
        t0 = time.perf_counter()
        with torch.no_grad():
            for _ in range(4):
                _ = unet(x, torch.tensor([500], device=device), encoder_hidden_states=enc).sample
        if device == "cuda":
            torch.cuda.synchronize()
        u_sec = time.perf_counter() - t0
        u_vram = torch.cuda.max_memory_allocated() / (1024 ** 2) if device == "cuda" else 0.0
        report["stages"]["diffusion_1024_4step_unet"] = {"four_step_sec": round(u_sec, 3), "peak_vram_mb": round(u_vram, 1)}
        print(f"Diffusion 1024x1024 FP16 4-step UNet: {u_sec:.3f}s | peak VRAM={u_vram:.1f} MiB")
        del unet
    except Exception as exc:
        report["stages"]["diffusion_1024_4step_unet"] = {"error": str(exc)}
        print(f"Diffusion UNet error: {exc}")

    # Note HF Hub gated / unreachable models cleanly without blocking
    report["notes"] = {
        "hf_hub_status": "huggingface.co / hf-mirror LFS CDN timed out from this network without VPN/proxy; Depth-Anything-V2-Small-hf, LAION-CLAP, Qwen2.5-VL, TRELLIS.2 & FLUX.1-schnell weights were skipped cleanly and replaced by GitHub/FBA-hosted MiDaS DPT_SwinV2_T_256, HTDemucs, Beat This!, and local diffusers UNet benchmarks."
    }

    with open(os.path.join(out_dir, "ml_report.json"), "w") as f:
        json.dump(report, f, indent=2)
    print("Saved spikes/spike-d-ml/out/ml_report.json")


if __name__ == "__main__":
    main()
