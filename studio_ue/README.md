# Phase 8 Studio UE5 (`studio_ue/`)

Headless Unreal Engine 5.8.4 (`D:\Unreal.Engine-v5.8.4-Compiled_www.P30Day.ir\UE_5.8`) 3-Layer Lego Stage assembly and Relightable G-Buffer MRQ pipeline:
- `assemble_and_render.py`: Reads Phase 5 `WorldDNA` and `PlateRequest` JSON, enforces restrained un-bloomed plate lighting + VoidMode or Layer 1 shells, emits `plate.json`, and interfaces with the deferred `FinalImage` + `WorldDepth` + `WorldNormal` MRQ passes verified in Spike A (`spikes/spike-a-ue5-mrq/`).
- `canonical_hero_bank.json`: 12 reusable Hero-in-the-Void signatures across starter families so cold-start streamed queues get immediate L3 Relightable Plates scrubbed live via `MusicTime`.
