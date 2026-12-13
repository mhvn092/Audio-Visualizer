import glob
import json
import os
import subprocess
import time

os.environ.setdefault("HF_HOME", "E:/hf-cache")
os.environ.setdefault("TORCH_HOME", "E:/torch-cache")

import numpy as np
import torch
import trimesh
from PIL import Image


def build_diorama_glb(rgb_img: Image.Image, depth_map: np.ndarray, out_glb: str, grid_res: int = 192):
    """Builds a subdivided layered displacement mesh (Cover-Comes-Alive L1/L2 diorama)."""
    rgb_rs = np.asarray(rgb_img.resize((grid_res, grid_res), Image.Resampling.LANCZOS), dtype=np.uint8)
    dep_rs = np.asarray(
        Image.fromarray((depth_map * 255.0).astype(np.uint8)).resize((grid_res, grid_res), Image.Resampling.BILINEAR),
        dtype=np.float32,
    ) / 255.0

    xs = np.linspace(-1.0, 1.0, grid_res, dtype=np.float32)
    ys = np.linspace(1.0, -1.0, grid_res, dtype=np.float32)
    gx, gy = np.meshgrid(xs, ys)
    gz = dep_rs * 0.45  # relief extrusion toward camera

    verts = np.stack([gx, gy, gz], axis=-1).reshape(-1, 3)
    colors = np.concatenate([rgb_rs.reshape(-1, 3), np.full((grid_res * grid_res, 1), 255, dtype=np.uint8)], axis=1)

    faces = []
    for r in range(grid_res - 1):
        for c in range(grid_res - 1):
            i0 = r * grid_res + c
            i1 = i0 + 1
            i2 = i0 + grid_res
            i3 = i2 + 1
            faces.append([i0, i2, i1])
            faces.append([i1, i2, i3])
    mesh = trimesh.Trimesh(vertices=verts, faces=np.array(faces, dtype=np.int32), vertex_colors=colors, process=False)
    mesh.export(out_glb)
    return len(verts), len(faces), os.path.getsize(out_glb)


def main():
    root = os.path.abspath(os.path.join(os.path.dirname(__file__), "..", ".."))
    covers = sorted(glob.glob(os.path.join(root, "assets", "album_*.jpg")))[:3]
    out_dir = os.path.join(os.path.dirname(__file__), "out", "cover_alive")
    os.makedirs(out_dir, exist_ok=True)

    device = "cuda" if torch.cuda.is_available() else "cpu"
    model_id = "intel-isl/MiDaS:DPT_SwinV2_Tiny_256"
    if device == "cuda":
        torch.cuda.reset_peak_memory_stats()

    t_load = time.perf_counter()
    midas_repo = r"E:\torch-cache\hub\intel-isl_MiDaS_master"
    model = torch.hub.load(midas_repo, "DPT_SwinV2_T_256", pretrained=False, source="local", trust_repo=True)
    sd = torch.load(r"E:\torch-cache\hub\checkpoints\dpt_swin2_tiny_256.pt", map_location="cpu", weights_only=True)
    model.load_state_dict(sd)
    model = model.to(device).eval()
    transforms = torch.hub.load(midas_repo, "transforms", source="local", trust_repo=True)
    transform = transforms.swin256_transform
    load_sec = time.perf_counter() - t_load

    blender_exe = None
    for cand in sorted(glob.glob(r"C:\Program Files\Blender Foundation\Blender*\blender.exe")):
        blender_exe = cand

    results = {
        "model": model_id,
        "device": torch.cuda.get_device_name(0) if device == "cuda" else "cpu",
        "model_load_sec": round(load_sec, 2),
        "blender_exe": blender_exe,
        "covers": [],
    }

    blender_script = os.path.join(os.path.dirname(__file__), "blender_retopo.py")
    with open(blender_script, "w") as bf:
        bf.write(
            "import bpy, sys\n"
            "argv = sys.argv[sys.argv.index('--') + 1:]\n"
            "in_glb, out_glb = argv[0], argv[1]\n"
            "bpy.ops.wm.read_factory_settings(use_empty=True)\n"
            "bpy.ops.import_scene.gltf(filepath=in_glb)\n"
            "for obj in bpy.context.scene.objects:\n"
            "    if obj.type == 'MESH':\n"
            "        mod = obj.modifiers.new(name='Dec', type='DECIMATE')\n"
            "        mod.ratio = 0.25\n"
            "        bpy.context.view_layer.objects.active = obj\n"
            "        bpy.ops.object.modifier_apply(modifier='Dec')\n"
            "bpy.ops.export_scene.gltf(filepath=out_glb, export_format='GLB')\n"
        )

    for idx, cpath in enumerate(covers):
        im = Image.open(cpath).convert("RGB")
        im_np = np.array(im)
        inp = transform(im_np).to(device)
        if device == "cuda":
            torch.cuda.synchronize()
        t0 = time.perf_counter()
        with torch.no_grad():
            pred = model(inp)
            pred = torch.nn.functional.interpolate(
                pred.unsqueeze(1), size=im_np.shape[:2], mode="bicubic", align_corners=False
            ).squeeze()
        if device == "cuda":
            torch.cuda.synchronize()
        infer_ms = (time.perf_counter() - t0) * 1000.0

        d = pred.cpu().numpy()
        d_norm = (d - d.min()) / max(float(d.max() - d.min()), 1e-6)
        tag = f"cover_{idx}"
        Image.fromarray((d_norm * 255.0).astype(np.uint8)).save(os.path.join(out_dir, f"{tag}_depth.png"))

        raw_glb = os.path.join(out_dir, f"{tag}_diorama.glb")
        t_mesh = time.perf_counter()
        v_cnt, f_cnt, raw_bytes = build_diorama_glb(im, d_norm, raw_glb, grid_res=192)
        mesh_ms = (time.perf_counter() - t_mesh) * 1000.0

        entry = {
            "cover": os.path.basename(cpath),
            "infer_ms": round(infer_ms, 1),
            "mesh_build_ms": round(mesh_ms, 1),
            "verts": v_cnt,
            "tris": f_cnt,
            "raw_glb_kb": round(raw_bytes / 1024.0, 1),
        }

        if blender_exe:
            retopo_glb = os.path.join(out_dir, f"{tag}_retopo.glb")
            t_bl = time.perf_counter()
            subprocess.check_call(
                [blender_exe, "--background", "--python", blender_script, "--", raw_glb, retopo_glb],
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
            entry["blender_retopo_sec"] = round(time.perf_counter() - t_bl, 2)
            entry["retopo_glb_kb"] = round(os.path.getsize(retopo_glb) / 1024.0, 1)

        results["covers"].append(entry)

    results["peak_vram_mb"] = round(torch.cuda.max_memory_allocated() / (1024 ** 2), 1) if device == "cuda" else 0.0
    with open(os.path.join(out_dir, "cover_alive_report.json"), "w") as f:
        json.dump(results, f, indent=2)
    print(json.dumps(results, indent=2))


if __name__ == "__main__":
    main()
