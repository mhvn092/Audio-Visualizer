"""Headless Unreal Engine 5.8.4 Anyma Stage & Hero-in-the-Void MRQ Studio orchestrator.

Usage (headless offline MRQ or standalone):
  python studio_ue/assemble_and_render.py --dna path/to/world_dna.json --plate-req path/to/plate_request.json --out-dir path/to/out
  D:\Unreal.Engine-v5.8.4-Compiled_www.P30Day.ir\UE_5.8\Engine\Binaries\Win64\UnrealEditor-Cmd.exe ^
    "spikes/spike-a-ue5-mrq/SpikeA.uproject" -ExecutePythonScript="studio_ue/assemble_and_render.py" ^
    --dna="path/to/world_dna.json" --plate-req="path/to/plate_request.json" --out-dir="path/to/out"
"""

from __future__ import annotations

import argparse
import json
import math
import os
import subprocess
import sys


UE_EDITOR_CMD = r"D:\Unreal.Engine-v5.8.4-Compiled_www.P30Day.ir\UE_5.8\Engine\Binaries\Win64\UnrealEditor-Cmd.exe"

FAMILY_RECIPES = {
    "chrome_cathedral": {"bg": (0.01, 0.01, 0.015), "key_ev": 4.2, "rim_mult": 2.4, "bloom": 0.08},
    "abyssal_bioluminescence": {"bg": (0.005, 0.02, 0.03), "key_ev": 3.5, "rim_mult": 2.8, "bloom": 0.08},
    "brutal_sun": {"bg": (0.78, 0.68, 0.55), "key_ev": 5.5, "rim_mult": 1.6, "bloom": 0.05},
    "glass_botanica": {"bg": (0.85, 0.90, 0.86), "key_ev": 5.0, "rim_mult": 1.4, "bloom": 0.05},
    "rain_city_brutalism": {"bg": (0.02, 0.025, 0.035), "key_ev": 4.2, "rim_mult": 2.6, "bloom": 0.08},
    "ink_and_smoke": {"bg": (0.68, 0.66, 0.62), "key_ev": 4.5, "rim_mult": 1.8, "bloom": 0.04},
    "cosmic_architecture": {"bg": (0.005, 0.008, 0.02), "key_ev": 4.0, "rim_mult": 2.5, "bloom": 0.08},
    "foundry": {"bg": (0.02, 0.01, 0.008), "key_ev": 4.5, "rim_mult": 3.0, "bloom": 0.08},
    "arctic_silence": {"bg": (0.76, 0.86, 0.94), "key_ev": 5.0, "rim_mult": 1.5, "bloom": 0.05},
    "liquid_gloss": {"bg": (0.90, 0.92, 0.96), "key_ev": 5.2, "rim_mult": 1.8, "bloom": 0.06},
    "analog_memory": {"bg": (0.55, 0.45, 0.36), "key_ev": 4.6, "rim_mult": 1.5, "bloom": 0.06},
    "ritual_geometry": {"bg": (0.02, 0.012, 0.008), "key_ev": 4.4, "rim_mult": 2.6, "bloom": 0.08},
    "cover_native": {"bg": (0.02, 0.02, 0.025), "key_ev": 4.2, "rim_mult": 2.0, "bloom": 0.08},
}


def hex_to_linear_rgb(hx: str):
    hx = hx.lstrip("#")
    if len(hx) != 6:
        return (0.72, 0.84, 1.0)
    r = (int(hx[0:2], 16) / 255.0) ** 2.2
    g = (int(hx[2:4], 16) / 255.0) ** 2.2
    b = (int(hx[4:6], 16) / 255.0) ** 2.2
    return (r, g, b)


def build_plate_manifest(dna: dict, req: dict, out_dir: str) -> dict:
    bars = int(req.get("canonical_bars", 2))
    bpm = 120.0
    fps = 30
    beats = bars * 4
    frames = int(round((beats / (bpm / 60.0)) * fps))
    lens_mm = float(dna.get("camera", {}).get("base_lens_mm", 45))
    fov_rad = 2.0 * math.atan(20.25 / (2.0 * max(14.0, lens_mm)))
    return {
        "plate_id": req.get("id", "ue5_anyma_colossus_cathedral"),
        "width": 2560,
        "height": 1440,
        "gbuff_width": 1280,
        "gbuff_height": 720,
        "fps": fps,
        "frames": frames,
        "canonical_bpm": bpm,
        "canonical_beats": float(beats),
        "void_mode": bool(dna.get("void_mode", True)),
        "fov_rad": round(fov_rad, 6),
        "near_plane": 1.0,
        "far_plane": 18.0,
        "rgb_file": "rgb.mkv",
        "gbuff_file": "gbuff.mkv",
        "family_id": dna.get("family_id", "chrome_cathedral"),
        "hero": dna.get("hero", {}).get("archetype", "chrome_colossus"),
        "layer1_shell": dna.get("layer1_shell", "colossal_void"),
    }


def run_in_unreal(dna: dict, req: dict, out_dir: str):
    import unreal  # type: ignore

    fam_id = dna.get("family_id", "chrome_cathedral")
    recipe = FAMILY_RECIPES.get(fam_id, FAMILY_RECIPES["chrome_cathedral"])
    accent = hex_to_linear_rgb(dna.get("palette", {}).get("accent_hex", "#B8D8FF"))
    void_mode = bool(dna.get("void_mode", True))

    world = unreal.EditorLevelLibrary.get_editor_world()
    ppvs = unreal.GameplayStatics.get_all_actors_of_class(world, unreal.PostProcessVolume)
    for ppv in ppvs:
        settings = ppv.get_editor_property("settings")
        settings.set_editor_property("override_bloom_intensity", True)
        settings.set_editor_property("bloom_intensity", recipe["bloom"])
        settings.set_editor_property("override_auto_exposure_bias", True)
        settings.set_editor_property("auto_exposure_bias", recipe["key_ev"])

    for light in unreal.GameplayStatics.get_all_actors_of_class(world, unreal.SpotLight):
        lbl = light.get_actor_label()
        if "Rim" in lbl or "Overhead" in lbl:
            light.spot_light_component.set_light_color(unreal.LinearColor(*accent, 1.0))

    manifest = build_plate_manifest(dna, req, out_dir)
    os.makedirs(out_dir, exist_ok=True)
    with open(os.path.join(out_dir, "plate.json"), "w") as f:
        json.dump(manifest, f, indent=2)
    unreal.log(f"[Colossus StudioUE] Assembled {fam_id} void={void_mode} accent={accent} -> {out_dir}")


def run_offline_pipeline(dna: dict, req: dict, out_dir: str):
    root = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    uproj = os.path.join(root, "spikes", "spike-a-ue5-mrq", "SpikeA.uproject")
    build_script = os.path.join(root, "studio_ue", "build_anyma_colossus.py")
    pack_script = os.path.join(root, "spikes", "spike-a-ue5-mrq", "pack_ue_plate.py")
    exr_dir = os.path.join(out_dir, "exr")

    manifest = build_plate_manifest(dna, req, out_dir)
    frames = manifest["frames"]

    subprocess.run(
        [
            UE_EDITOR_CMD, uproj,
            "-ExecutePythonScript=__import__('build_anyma_colossus').build_anyma_colossus_stage()",
            "-unattended", "-nop4", "-nosplash", "-nullrhi",
        ],
        check=True,
    )
    subprocess.run(
        [
            UE_EDITOR_CMD, uproj,
            "/Game/AnymaStage/ColossusCathedralMap",
            "-game",
            "-MoviePipelineLocalExecutorClass=/Script/MovieRenderPipelineCore.MoviePipelinePythonHostExecutor",
            "-ExecutorPythonClass=/Engine/PythonTypes.ColossusSpikeAExecutor",
            "-LevelSequence=/Game/AnymaStage/ColossusCathedralSeq.ColossusCathedralSeq",
            "-Map=/Game/AnymaStage/ColossusCathedralMap.ColossusCathedralMap",
            "-ResX=2560", "-ResY=1440", f"-Frames={frames}",
            "-Spatial=1", "-Temporal=4",
            f"-OutDir={exr_dir}",
            "-unattended", "-nop4", "-nosplash", "-RenderOffscreen",
        ],
        check=True,
    )
    subprocess.run(
        [
            sys.executable, pack_script,
            "--exr-dir", exr_dir,
            "--out-dir", out_dir,
            "--plate-id", manifest["plate_id"],
            "--frames", str(frames),
            "--width", "2560", "--height", "1440",
        ],
        check=True,
    )


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--dna", required=True)
    parser.add_argument("--plate-req", required=True)
    parser.add_argument("--out-dir", required=True)
    parser.add_argument("--render", action="store_true", help="Invoke full UE5 MRQ + plate pack")
    args, _ = parser.parse_known_args()

    with open(args.dna, "r") as f:
        dna = json.load(f)
    with open(args.plate_req, "r") as f:
        req = json.load(f)

    os.makedirs(args.out_dir, exist_ok=True)
    try:
        import unreal  # type: ignore  # noqa: F401
        run_in_unreal(dna, req, args.out_dir)
    except ImportError:
        if args.render and os.path.exists(UE_EDITOR_CMD):
            run_offline_pipeline(dna, req, args.out_dir)
        else:
            manifest = build_plate_manifest(dna, req, args.out_dir)
            with open(os.path.join(args.out_dir, "plate.json"), "w") as f:
                json.dump(manifest, f, indent=2)
            print(f"Dry-run wrote {os.path.join(args.out_dir, 'plate.json')}")


if __name__ == "__main__":
    main()
