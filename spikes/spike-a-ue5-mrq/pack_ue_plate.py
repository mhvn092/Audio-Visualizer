import argparse
import json
import math
import os
import subprocess
import time

os.environ["OPENCV_IO_ENABLE_OPENEXR"] = "1"
import cv2
import numpy as np


def oct_encode_batch(nx: np.ndarray, ny: np.ndarray, nz: np.ndarray):
    denom = np.abs(nx) + np.abs(ny) + np.abs(nz)
    denom = np.maximum(denom, 1e-6)
    px = nx / denom
    py = ny / denom
    mask = nz <= 0.0
    if np.any(mask):
        sx = np.where(px >= 0.0, 1.0, -1.0)
        sy = np.where(py >= 0.0, 1.0, -1.0)
        ox = (1.0 - np.abs(py)) * sx
        oy = (1.0 - np.abs(px)) * sy
        px = np.where(mask, ox, px)
        py = np.where(mask, oy, py)
    return np.clip(px * 0.5 + 0.5, 0.0, 1.0), np.clip(py * 0.5 + 0.5, 0.0, 1.0)


def main():
    base_dir = os.path.dirname(os.path.abspath(__file__))
    parser = argparse.ArgumentParser(description="Pack UE5 EXR passes into crisp relightable plate")
    parser.add_argument("--exr-dir", default=os.path.join(base_dir, "out", "exr_anyma_1440p"))
    parser.add_argument("--out-dir", default=os.path.join(base_dir, "out", "plate"))
    parser.add_argument("--plate-id", default="ue5_anyma_colossus_cathedral")
    parser.add_argument("--frames", type=int, default=120)
    parser.add_argument("--width", type=int, default=2560)
    parser.add_argument("--height", type=int, default=1440)
    parser.add_argument("--focal-mm", type=float, default=45.0)
    parser.add_argument("--near-m", type=float, default=1.0)
    parser.add_argument("--far-m", type=float, default=18.0)
    parser.add_argument("--upscale-4k", action="store_true", help="Upscale to 3840x2160 instead of native encoding")
    args = parser.parse_args()

    exr_dir = args.exr_dir
    plate_dir = args.out_dir
    os.makedirs(plate_dir, exist_ok=True)

    frames = args.frames
    w, h = args.width, args.height
    gb_w, gb_h = w // 2, h // 2
    out_w, out_h = (3840, 2160) if args.upscale_4k else (w, h)
    near_m, far_m = args.near_m, args.far_m
    fov_rad = 2.0 * math.atan(20.25 / (2.0 * max(10.0, args.focal_mm)))

    rgb_path = os.path.join(plate_dir, "rgb.mkv")
    gb_path = os.path.join(plate_dir, "gbuff.mkv")

    cmd_rgb = [
        "ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
        "-f", "rawvideo", "-pix_fmt", "rgb24", "-s", f"{w}x{h}", "-r", "30", "-i", "-",
    ]
    if args.upscale_4k and (out_w != w or out_h != h):
        cmd_rgb += ["-vf", f"scale={out_w}:{out_h}:flags=lanczos"]
    cmd_rgb += [
        "-c:v", "hevc_nvenc", "-preset", "p5", "-tune", "hq", "-profile:v", "main10",
        "-pix_fmt", "p010le", "-rc", "vbr", "-cq", "14", "-b:v", "0", rgb_path,
    ]
    cmd_gb = [
        "ffmpeg", "-y", "-hide_banner", "-loglevel", "error",
        "-f", "rawvideo", "-pix_fmt", "gray16le", "-s", f"{w}x{h}", "-r", "30", "-i", "-",
        "-c:v", "hevc_nvenc", "-preset", "p5", "-tune", "hq", "-profile:v", "main10",
        "-pix_fmt", "p010le", "-rc", "constqp", "-qp", "10", gb_path,
    ]

    p_rgb = subprocess.Popen(cmd_rgb, stdin=subprocess.PIPE)
    p_gb = subprocess.Popen(cmd_gb, stdin=subprocess.PIPE)
    t0 = time.perf_counter()

    gb_tiled = np.zeros((h, w), dtype=np.uint16)

    for idx in range(frames):
        tag = f"{idx:04d}"
        rgb_exr = cv2.imread(os.path.join(exr_dir, f"FinalImage.{tag}.exr"), cv2.IMREAD_UNCHANGED)
        dep_exr = cv2.imread(os.path.join(exr_dir, f"FinalImageMovieRenderQueue_WorldDepth.{tag}.exr"), cv2.IMREAD_UNCHANGED)
        nrm_exr = cv2.imread(os.path.join(exr_dir, f"FinalImageMovieRenderQueue_WorldNormal.{tag}.exr"), cv2.IMREAD_UNCHANGED)
        if rgb_exr is None or dep_exr is None or nrm_exr is None:
            raise RuntimeError(f"Missing EXR frame {tag} in {exr_dir}")

        # RGB EXR is linear BGR(A) -> gentle soft-highlight rolloff & sRGB OETF -> rgb24
        rgb_lin = np.clip(rgb_exr[..., [2, 1, 0]], 0.0, 1.0)
        rgb_u8 = (np.power(rgb_lin, 1.0 / 2.2) * 255.0 + 0.5).astype(np.uint8)
        p_rgb.stdin.write(rgb_u8.tobytes())

        # Half-res G-Buffer extraction (2x2 stride on exact geometry pixels so silhouette edges stay crisp)
        dep_cm = dep_exr[0::2, 0::2, 1].astype(np.float32)  # G channel = linear SceneDepth in cm
        nrm_half = nrm_exr[0::2, 0::2, :3].astype(np.float32)  # BGR in UE [0..1]

        # Foreground matte from depth (< far_m * 100 cm)
        is_fg = dep_cm < (far_m * 100.0 + 100.0)
        depth_m = dep_cm / 100.0
        depth_norm = np.where(is_fg, np.clip((depth_m - near_m) / (far_m - near_m), 0.002, 1.0), 0.0)
        matte = np.where(is_fg, 1.0, 0.0)

        # UE WorldNormal: BGR = (Z_ue, Y_ue, X_ue) * 0.5 + 0.5 -> Stage Y-up: (Y_ue, Z_ue, -X_ue)
        nx_ue = nrm_half[..., 2] * 2.0 - 1.0
        ny_ue = nrm_half[..., 1] * 2.0 - 1.0
        nz_ue = nrm_half[..., 0] * 2.0 - 1.0
        sx, sy, sz = ny_ue, nz_ue, -nx_ue
        slen = np.sqrt(sx * sx + sy * sy + sz * sz)
        valid_n = is_fg & (slen > 0.1)
        sx = np.where(valid_n, sx / np.maximum(slen, 1e-6), 0.0)
        sy = np.where(valid_n, sy / np.maximum(slen, 1e-6), 0.0)
        sz = np.where(valid_n, sz / np.maximum(slen, 1e-6), 1.0)
        oct_x, oct_y = oct_encode_batch(sx, sy, sz)

        gb_tiled[0:gb_h, 0:gb_w] = (depth_norm * 65535.0 + 0.5).astype(np.uint16)
        gb_tiled[0:gb_h, gb_w:w] = (np.where(valid_n, oct_x, 0.5) * 65535.0 + 0.5).astype(np.uint16)
        gb_tiled[gb_h:h, 0:gb_w] = (np.where(valid_n, oct_y, 0.5) * 65535.0 + 0.5).astype(np.uint16)
        gb_tiled[gb_h:h, gb_w:w] = (matte * 65535.0 + 0.5).astype(np.uint16)
        p_gb.stdin.write(gb_tiled.tobytes())

    p_rgb.stdin.close()
    p_gb.stdin.close()
    rc_rgb = p_rgb.wait()
    rc_gb = p_gb.wait()
    if rc_rgb != 0 or rc_gb != 0:
        raise RuntimeError(f"ffmpeg failed: rgb={rc_rgb} gb={rc_gb}")

    elapsed = time.perf_counter() - t0
    manifest = {
        "plate_id": args.plate_id,
        "width": out_w,
        "height": out_h,
        "gbuff_width": gb_w,
        "gbuff_height": gb_h,
        "fps": 30,
        "frames": frames,
        "canonical_bpm": 120.0,
        "canonical_beats": 8.0,
        "void_mode": True,
        "fov_rad": fov_rad,
        "near_plane": near_m,
        "far_plane": far_m,
        "rgb_file": "rgb.mkv",
        "gbuff_file": "gbuff.mkv",
        "rgb_bytes": os.path.getsize(rgb_path),
        "gbuff_bytes": os.path.getsize(gb_path),
    }
    with open(os.path.join(plate_dir, "plate.json"), "w") as f:
        json.dump(manifest, f, indent=2)

    print(
        f"Packed UE5 Relightable Plate in {elapsed:.2f}s | {out_w}x{out_h} | "
        f"rgb.mkv={manifest['rgb_bytes']/1048576:.2f} MB | "
        f"gbuff.mkv={manifest['gbuff_bytes']/1048576:.2f} MB | fov_rad={fov_rad:.4f}"
    )


if __name__ == "__main__":
    main()
