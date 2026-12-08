import json
import os
import re
import subprocess
import time

BELOW_NORMAL = 0x00004000

ROOT = r"d:\rust visualizer"
STAGE_EXE = os.path.join(ROOT, "spikes", "spike-b-compositor", "spike-b.exe")
PLATE_DIR = os.path.join(ROOT, "spikes", "spike-a-ue5-mrq", "out", "plate")
PY_EXE = r"E:\colossus-ml-venv\Scripts\python.exe"
UE_CMD = r"D:\Unreal.Engine-v5.8.4-Compiled_www.P30Day.ir\UE_5.8\Engine\Binaries\Win64\UnrealEditor-Cmd.exe"
UPROJ = "D:/rust visualizer/spikes/spike-a-ue5-mrq/SpikeA.uproject"
WAV = os.path.join(ROOT, "spikes", "spike-d-ml", "out", "test_track_4min.wav")
OUT_DIR = os.path.join(ROOT, "spikes", "spike-e-gpu-share", "out")


def parse_stage_windows(text: str):
    wins = []
    for m in re.finditer(
        r"\[STAGE_WIN\] frames=(\d+) p50=([0-9.]+) ms p95=([0-9.]+) ms p99=([0-9.]+) ms vram=(\d+) MiB",
        text,
    ):
        wins.append({
            "frames": int(m.group(1)),
            "p50_ms": float(m.group(2)),
            "p95_ms": float(m.group(3)),
            "p99_ms": float(m.group(4)),
            "vram_mb": int(m.group(5)),
        })
    return wins


def summarize(wins):
    if not wins:
        return {}
    return {
        "windows": len(wins),
        "p50_ms_median": round(sorted(w["p50_ms"] for w in wins)[len(wins) // 2], 2),
        "p95_ms_max": round(max(w["p95_ms"] for w in wins), 2),
        "p99_ms_max": round(max(w["p99_ms"] for w in wins), 2),
        "vram_peak_mb": max(w["vram_mb"] for w in wins),
    }


def run_case(name: str, stage_sec: int, bg_cmd=None, bg_env=None, wait_bg: bool = True):
    print(f"\n=== SPIKE E TEST: {name} ===", flush=True)
    st_proc = subprocess.Popen(
        [STAGE_EXE, "-plate-dir", PLATE_DIR, "-out-prefix", f"se_{name}_", "-loop-sec", str(stage_sec)],
        cwd=ROOT,
        stdout=subprocess.PIPE,
        stderr=subprocess.STDOUT,
        text=True,
    )
    bg_proc = None
    t_bg0 = None
    if bg_cmd is not None:
        time.sleep(2.5)  # let Stage decode & stabilize into steady loop first
        env = os.environ.copy()
        if bg_env:
            env.update(bg_env)
        env.setdefault("TORCH_HOME", r"E:\torch-cache")
        env.setdefault("HF_HOME", r"E:\hf-cache")
        t_bg0 = time.perf_counter()
        bg_proc = subprocess.Popen(
            bg_cmd,
            cwd=ROOT,
            env=env,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
            creationflags=BELOW_NORMAL,
        )

    bg_out = ""
    bg_sec = 0.0
    bg_rc = None
    if bg_proc is not None and wait_bg:
        bg_out, _ = bg_proc.communicate()
        bg_sec = time.perf_counter() - t_bg0
        bg_rc = bg_proc.returncode

    st_out, _ = st_proc.communicate()
    if bg_proc is not None and not wait_bg:
        if bg_proc.poll() is None:
            bg_proc.terminate()
        bg_out, _ = bg_proc.communicate()
        bg_sec = time.perf_counter() - t_bg0
        bg_rc = bg_proc.returncode

    if st_proc.returncode != 0:
        print("STAGE ERROR:", st_out)
        raise RuntimeError(f"Stage failed in {name}")

    wins = parse_stage_windows(st_out)
    # Ignore very first warmup window if we have >= 3 windows so steady overlap reflects real contention
    overlap_wins = wins[1:] if len(wins) >= 3 else wins
    summ = summarize(overlap_wins)
    print(f"[STAGE {name}] windows={len(wins)} overlap_summary={summ}", flush=True)
    if bg_proc is not None:
        print(f"[BG {name}] rc={bg_rc} elapsed={bg_sec:.2f}s", flush=True)
    with open(os.path.join(OUT_DIR, f"stage_{name}.log"), "w", encoding="utf-8") as f:
        f.write(st_out)
    if bg_out:
        with open(os.path.join(OUT_DIR, f"bg_{name}.log"), "w", encoding="utf-8") as f:
            f.write(bg_out)
    return {"stage": summ, "all_windows": wins, "bg_rc": bg_rc, "bg_sec": round(bg_sec, 2)}


def main():
    os.makedirs(OUT_DIR, exist_ok=True)
    report = {}

    # 0. Baseline: 4K Stage Compositor alone (10s)
    report["baseline_stage_alone"] = run_case("baseline", 10)

    # 1. Stage + HTDemucs (4-min track separation, BelowNormal priority)
    report["stage_plus_htdemucs"] = run_case(
        "htdemucs",
        28,
        bg_cmd=[PY_EXE, "-m", "demucs.separate", "-n", "htdemucs", "-d", "cuda", "--out", os.path.join(OUT_DIR, "stems"), WAV],
    )

    # 2. Stage + 1024x1024 FP16 Diffusion UNet (45% VRAM cap, BelowNormal)
    report["stage_plus_diffusion_unet_cap"] = run_case(
        "diffusion_cap",
        18,
        bg_cmd=[PY_EXE, os.path.join(ROOT, "spikes", "spike-e-gpu-share", "gpu_diffusion_sim.py")],
    )

    # 3. Stage + Headless UE 5.8.4 MRQ (HeroVoidMap 1080p 30f, BelowNormal; 70s covers boot + full active MRQ pass)
    report["stage_plus_ue5_mrq"] = run_case(
        "ue5_mrq",
        70,
        bg_cmd=[
            UE_CMD,
            UPROJ,
            "/Game/SpikeA/HeroVoidMap",
            "-game",
            "-MoviePipelineLocalExecutorClass=/Script/MovieRenderPipelineCore.MoviePipelinePythonHostExecutor",
            "-ExecutorPythonClass=/Engine/PythonTypes.ColossusSpikeAExecutor",
            "-LevelSequence=/Game/SpikeA/HeroVoidSeq.HeroVoidSeq",
            "-ResX=1920",
            "-ResY=1080",
            "-Frames=30",
            "-Spatial=1",
            "-Temporal=4",
            "-Variant=exr_se",
            "-RenderOffscreen",
            "-Unattended",
            "-NoSound",
            "-NoSplash",
            "-stdout",
            "-FullStdOutLogOutput",
        ],
    )

    with open(os.path.join(OUT_DIR, "spike_e_report.json"), "w") as f:
        json.dump(report, f, indent=2)
    print("\nSaved spikes/spike-e-gpu-share/out/spike_e_report.json")


if __name__ == "__main__":
    main()
