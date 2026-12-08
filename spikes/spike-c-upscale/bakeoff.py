import json
import os
import subprocess
import time

os.environ["OPENCV_IO_ENABLE_OPENEXR"] = "1"
import cv2
import Imath
import numpy as np
import OpenEXR
import torch
import torch.nn.functional as F
from PIL import Image


def load_exr_srgb(path: str) -> np.ndarray:
    exr = OpenEXR.InputFile(path)
    dw = exr.header()["dataWindow"]
    w = dw.max.x - dw.min.x + 1
    h = dw.max.y - dw.min.y + 1
    pt = Imath.PixelType(Imath.PixelType.FLOAT)
    r_raw, g_raw, b_raw = exr.channels(["R", "G", "B"], pt)
    r = np.frombuffer(r_raw, dtype=np.float32).reshape(h, w)
    g = np.frombuffer(g_raw, dtype=np.float32).reshape(h, w)
    b = np.frombuffer(b_raw, dtype=np.float32).reshape(h, w)
    rgb_lin = np.clip(np.stack([r, g, b], axis=-1), 0.0, 1.0)
    return (np.power(rgb_lin, 1.0 / 2.2) * 255.0 + 0.5).astype(np.uint8)


def psnr_u8(a: np.ndarray, b: np.ndarray) -> float:
    mse = float(np.mean((a.astype(np.float32) - b.astype(np.float32)) ** 2))
    if mse <= 1e-8:
        return 99.0
    return 10.0 * np.log10((255.0 ** 2) / mse)


def main():
    root = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
    exr1080 = os.path.join(root, "spikes", "spike-a-ue5-mrq", "out", "exr_1080p")
    exr1440 = os.path.join(root, "spikes", "spike-a-ue5-mrq", "out", "exr_1440p")
    out_dir = os.path.join(os.path.dirname(__file__), "out")
    os.makedirs(out_dir, exist_ok=True)

    # Load 30 matching frames from 1080p and 1440p UE 5.8.4 renders
    frames_1080 = [load_exr_srgb(os.path.join(exr1080, f"FinalImage.{i:04d}.exr")) for i in range(30)]
    frames_1440 = [load_exr_srgb(os.path.join(exr1440, f"FinalImage.{i:04d}.exr")) for i in range(30)]

    # 1. CPU Lanczos vs GPU PyTorch Bicubic + Contrast-Adaptive Sharpening to 4K (3840x2160)
    t0 = time.perf_counter()
    lanc_1080 = [cv2.resize(f, (3840, 2160), interpolation=cv2.INTER_LANCZOS4) for f in frames_1080]
    t_lanc_1080 = (time.perf_counter() - t0) * 1000.0 / 30.0

    t0 = time.perf_counter()
    lanc_1440 = [cv2.resize(f, (3840, 2160), interpolation=cv2.INTER_LANCZOS4) for f in frames_1440]
    t_lanc_1440 = (time.perf_counter() - t0) * 1000.0 / 30.0

    # GPU Bicubic + Unsharp CAS on RTX 3080
    device = torch.device("cuda" if torch.cuda.is_available() else "cpu")
    if device.type == "cuda":
        torch.cuda.reset_peak_memory_stats()

    def gpu_upscale_batch(frames_list):
        outs = []
        # Warm up 1 frame
        x0 = torch.from_numpy(frames_list[0]).to(device, non_blocking=True).permute(2, 0, 1).unsqueeze(0).float() / 255.0
        _ = F.interpolate(x0, size=(2160, 3840), mode="bicubic", align_corners=False)
        if device.type == "cuda":
            torch.cuda.synchronize()
        t_start = time.perf_counter()
        for f in frames_list:
            x = torch.from_numpy(f).to(device).permute(2, 0, 1).unsqueeze(0).float() / 255.0
            up = F.interpolate(x, size=(2160, 3840), mode="bicubic", align_corners=False)
            blur = F.avg_pool2d(up, kernel_size=3, stride=1, padding=1)
            sharp = torch.clamp(up + (up - blur) * 0.35, 0.0, 1.0)
            outs.append((sharp.squeeze(0).permute(1, 2, 0).mul(255.0).byte().cpu().numpy()))
        if device.type == "cuda":
            torch.cuda.synchronize()
        per_ms = (time.perf_counter() - t_start) * 1000.0 / len(frames_list)
        return outs, per_ms

    gpu_1080, t_gpu_1080 = gpu_upscale_batch(frames_1080)
    gpu_1440, t_gpu_1440 = gpu_upscale_batch(frames_1440)
    up_vram_mb = torch.cuda.max_memory_allocated() / (1024 ** 2) if device.type == "cuda" else 0.0

    # Compare PSNR between 1080p->4K and 1440p->4K on frame 10 (center UE logo region + full frame)
    psnr_lanc = psnr_u8(lanc_1080[10], lanc_1440[10])
    psnr_gpu = psnr_u8(gpu_1080[10], gpu_1440[10])

    # 2. Optical-Flow 30 -> 60 fps interpolation cost (DIS High vs Fast on 1080p frames + GPU bilinear grid_sample)
    dis = cv2.DISOpticalFlow_create(cv2.DISOPTICAL_FLOW_PRESET_MEDIUM)
    t_flow_start = time.perf_counter()
    mid_frames = []
    for i in range(29):
        g0 = cv2.cvtColor(frames_1080[i], cv2.COLOR_RGB2GRAY)
        g1 = cv2.cvtColor(frames_1080[i + 1], cv2.COLOR_RGB2GRAY)
        flow_f = dis.calc(g0, g1, None)
        h_f, w_f = g0.shape
        gx, gy = np.meshgrid(np.arange(w_f, dtype=np.float32), np.arange(h_f, dtype=np.float32))
        w0 = cv2.remap(frames_1080[i], gx - 0.5 * flow_f[..., 0], gy - 0.5 * flow_f[..., 1], cv2.INTER_LINEAR)
        w1 = cv2.remap(frames_1080[i + 1], gx + 0.5 * flow_f[..., 0], gy + 0.5 * flow_f[..., 1], cv2.INTER_LINEAR)
        mid_frames.append(((w0.astype(np.float32) + w1.astype(np.float32)) * 0.5).astype(np.uint8))
    t_flow_ms = (time.perf_counter() - t_flow_start) * 1000.0 / 29.0

    # 3. Encode 4K NVENC HEVC 10-bit 60fps interpolated stream vs 30fps stream to measure file size delta
    p30 = os.path.join(out_dir, "bakeoff_1080to4k_30fps.mkv")
    p60 = os.path.join(out_dir, "bakeoff_1080to4k_60fps_flow.mkv")

    def encode_4k(seq, fps, out_p):
        cmd = [
            "ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
            "-f", "rawvideo", "-pix_fmt", "rgb24", "-s", "3840x2160", "-r", str(fps), "-i", "-",
            "-c:v", "hevc_nvenc", "-preset", "p5", "-tune", "hq", "-profile:v", "main10",
            "-pix_fmt", "p010le", "-rc", "vbr", "-cq", "18", "-b:v", "0", out_p,
        ]
        proc = subprocess.Popen(cmd, stdin=subprocess.PIPE)
        for im in seq:
            proc.stdin.write(im.tobytes())
        proc.stdin.close()
        if proc.wait() != 0:
            raise RuntimeError(f"ffmpeg failed on {out_p}")

    t0 = time.perf_counter()
    encode_4k(gpu_1080, 30, p30)
    enc30_s = time.perf_counter() - t0

    seq60 = []
    for i in range(29):
        seq60.append(gpu_1080[i])
        mid_4k = cv2.resize(mid_frames[i], (3840, 2160), interpolation=cv2.INTER_LINEAR)
        seq60.append(mid_4k)
    seq60.append(gpu_1080[29])
    t0 = time.perf_counter()
    encode_4k(seq60, 60, p60)
    enc60_s = time.perf_counter() - t0

    # 4. Build 2x2 center crop comparison PNG (1080p Lanczos vs 1080p GPU-CAS vs 1440p Lanczos vs 1440p GPU-CAS)
    cy, cx = 1080, 1920
    half = 400
    crops = [
        lanc_1080[10][cy - half:cy + half, cx - half:cx + half],
        gpu_1080[10][cy - half:cy + half, cx - half:cx + half],
        lanc_1440[10][cy - half:cy + half, cx - half:cx + half],
        gpu_1440[10][cy - half:cy + half, cx - half:cx + half],
    ]
    top = np.concatenate([crops[0], crops[1]], axis=1)
    bot = np.concatenate([crops[2], crops[3]], axis=1)
    grid = np.concatenate([top, bot], axis=0)
    Image.fromarray(grid).save(os.path.join(out_dir, "upscale_crop_compare.png"))

    report = {
        "device": torch.cuda.get_device_name(0) if device.type == "cuda" else "cpu",
        "upscale_1080_lanczos_ms_per_frame": round(t_lanc_1080, 2),
        "upscale_1440_lanczos_ms_per_frame": round(t_lanc_1440, 2),
        "upscale_1080_gpu_cas_ms_per_frame": round(t_gpu_1080, 2),
        "upscale_1440_gpu_cas_ms_per_frame": round(t_gpu_1440, 2),
        "upscale_gpu_peak_vram_mb": round(up_vram_mb, 1),
        "psnr_1080_vs_1440_lanczos_db": round(psnr_lanc, 2),
        "psnr_1080_vs_1440_gpu_cas_db": round(psnr_gpu, 2),
        "dis_optical_flow_1080p_ms_per_frame": round(t_flow_ms, 2),
        "nvenc_4k_30fps_1s_encode_s": round(enc30_s, 2),
        "nvenc_4k_30fps_1s_size_mb": round(os.path.getsize(p30) / 1048576, 3),
        "nvenc_4k_60fps_1s_encode_s": round(enc60_s, 2),
        "nvenc_4k_60fps_1s_size_mb": round(os.path.getsize(p60) / 1048576, 3),
    }
    with open(os.path.join(out_dir, "bakeoff_report.json"), "w") as f:
        json.dump(report, f, indent=2)
    print(json.dumps(report, indent=2))


if __name__ == "__main__":
    main()
