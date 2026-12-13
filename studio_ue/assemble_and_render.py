"""Headless Unreal Engine 5.8.4 3-Layer Lego & Hero-in-the-Void MRQ Studio script.

Usage (headless offline MRQ):
  D:\Unreal.Engine-v5.8.4-Compiled_www.P30Day.ir\UE_5.8\Engine\Binaries\Win64\UnrealEditor-Cmd.exe ^
    "spikes/spike-a-ue5-mrq/SpikeA.uproject" -ExecutePythonScript="studio_ue/assemble_and_render.py" ^
    --dna="path/to/world_dna.json" --plate-req="path/to/plate_request.json" --out-dir="path/to/out"
"""

from __future__ import annotations

import argparse
import json
import math
import os
import sys


# Maps Phase 5 StyleFamily IDs & Layer1Shell presets onto 3-Layer Lego lighting/environment recipes.
FAMILY_RECIPES = {
    "chrome_cathedral": {"bg": (0.01, 0.01, 0.015), "key_ev": 6.5, "rim_mult": 2.4, "bloom": 0.0},
    "abyssal_bioluminescence": {"bg": (0.005, 0.02, 0.03), "key_ev": 3.5, "rim_mult": 2.8, "bloom": 0.0},
    "brutal_sun": {"bg": (0.78, 0.68, 0.55), "key_ev": 14.0, "rim_mult": 1.6, "bloom": 0.0},
    "glass_botanica": {"bg": (0.85, 0.90, 0.86), "key_ev": 11.0, "rim_mult": 1.4, "bloom": 0.0},
    "rain_city_brutalism": {"bg": (0.02, 0.025, 0.035), "key_ev": 7.5, "rim_mult": 2.6, "bloom": 0.0},
    "ink_and_smoke": {"bg": (0.68, 0.66, 0.62), "key_ev": 8.0, "rim_mult": 1.8, "bloom": 0.0},
    "cosmic_architecture": {"bg": (0.005, 0.008, 0.02), "key_ev": 7.0, "rim_mult": 2.5, "bloom": 0.0},
    "foundry": {"bg": (0.02, 0.01, 0.008), "key_ev": 9.0, "rim_mult": 3.0, "bloom": 0.0},
    "arctic_silence": {"bg": (0.76, 0.86, 0.94), "key_ev": 10.5, "rim_mult": 1.5, "bloom": 0.0},
    "liquid_gloss": {"bg": (0.90, 0.92, 0.96), "key_ev": 12.0, "rim_mult": 1.8, "bloom": 0.0},
    "analog_memory": {"bg": (0.55, 0.45, 0.36), "key_ev": 8.5, "rim_mult": 1.5, "bloom": 0.0},
    "ritual_geometry": {"bg": (0.02, 0.012, 0.008), "key_ev": 8.0, "rim_mult": 2.6, "bloom": 0.0},
    "cover_native": {"bg": (0.02, 0.02, 0.025), "key_ev": 7.5, "rim_mult": 2.0, "bloom": 0.0},
}


def hex_to_linear_rgb(hx: str):
    hx = hx.lstrip("#")
    if len(hx) != 6:
        return (1.0, 1.0, 1.0)
    r = (int(hx[0:2], 16) / 255.0) ** 2.2
    g = (int(hx[2:4], 16) / 255.0) ** 2.2
    b = (int(hx[4:6], 16) / 255.0) ** 2.2
    return (r, g, b)


def build_plate_manifest(dna: dict, req: dict, out_dir: str) -> dict:
    bars = int(req.get("canonical_bars", 16))
    bpm = 120.0
    fps = 30
    beats = bars * 4
    frames = int(round((beats / (bpm / 60.0)) * fps))
    lens_mm = float(dna.get("camera", {}).get("base_lens_mm", 35))
    fov_rad = 2.0 * math.atan(20.25 / (2.0 * max(14.0, lens_mm)))
    return {
        "plate_id": req.get("id", "plate_01"),
        "width": 3840,
        "height": 2160,
        "gbuff_width": 960,
        "gbuff_height": 540,
        "fps": fps,
        "frames": frames,
        "canonical_bpm": bpm,
        "canonical_beats": float(beats),
        "void_mode": bool(dna.get("void_mode", True)),
        "fov_rad": round(fov_rad, 6),
        "near_plane": 1.0,
        "far_plane": 14.0,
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
    accent = hex_to_linear_rgb(dna.get("palette", {}).get("accent_hex", "#E83E28"))
    void_mode = bool(dna.get("void_mode", True))

    # Configure restrained un-bloomed PostProcessVolume so live Stage relighting stays crisp
    world = unreal.EditorLevelLibrary.get_editor_world()
    ppvs = unreal.GameplayStatics.get_all_actors_of_class(world, unreal.PostProcessVolume)
    for ppv in ppvs:
        settings = ppv.get_editor_property("settings")
        settings.set_editor_property("override_bloom_intensity", True)
        settings.set_editor_property("bloom_intensity", recipe["bloom"])

    # Emit manifest ready for NVENC G-Buffer packing alongside MRQ queue invocation
    manifest = build_plate_manifest(dna, req, out_dir)
    os.makedirs(out_dir, exist_ok=True)
    with open(os.path.join(out_dir, "plate.json"), "w") as f:
        json.dump(manifest, f, indent=2)
    unreal.log(f"[Colossus StudioUE] Assembled {fam_id} void={void_mode} accent={accent} -> {out_dir}")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--dna", required=True)
    parser.add_argument("--plate-req", required=True)
    parser.add_argument("--out-dir", required=True)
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
        # Standalone dry-run validation outside UnrealEditor-Cmd
        manifest = build_plate_manifest(dna, req, args.out_dir)
        with open(os.path.join(args.out_dir, "plate.json"), "w") as f:
            json.dump(manifest, f, indent=2)
        print(f"Dry-run wrote {os.path.join(args.out_dir, 'plate.json')}")


if __name__ == "__main__":
    main()
