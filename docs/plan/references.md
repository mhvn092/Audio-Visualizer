# References

Licences matter: record them in the Vault for every model and asset. "NC" = non-commercial (fine for personal use).

## About Anyma's production

- Y.M.Cinema, "The Making of Anyma's The End of Genesys at the Las Vegas Sphere": https://ymcinema.com/2025/01/30/the-making-of-anymas-the-end-of-genesys-at-the-las-vegas-sphere-a-groundbreaking-fusion-of-music-and-technology/ (C4D/Houdini, custom pipelines, cloud render farms, 16K, 100+ people)
- "How Anyma's live shows use Unreal Engine": https://virtualproduction.services/how-anymas-live-shows-use-unreal-engine-to-create-a-cybernetic-opera/ (UE5, timecode via disguise)
- Pollstar, "Anyma at Sphere": https://news.pollstar.com/2025/01/01/anyma-at-sphere-the-future-is-here/
- Collater.al on Alessio De Vecchi (visual co-creative director): https://www.collater.al/en/anyma-afterlife-genesys-sphere-las-vegas-new-year-alessio-de-vecchi-visual-art/

## Offline Studio engine: Unreal Engine 5 & Blender (Phases 3, 8; optional live UE5 in Phase 10)

- Unreal Engine 5 documentation (Epic Developer Community): Lumen, Nanite, Virtual Shadow Maps, Niagara, Movie Render
  Queue (headless command-line rendering with `-game -MoviePipelineConfig=... -RenderOffscreen -Unattended`, Deferred
  Rendering G-Buffer passes: Depth / World Normals, TSR/DLSS upscaling), Python editor scripting.
- Blender headless (4.x): automated retopology, UVs, and Vertex Animation Textures (VAT).
- Fab / Quixel Megascans (free for Unreal use; check the licence per asset): https://www.fab.com/
- Poly Haven (CC0 HDRIs, textures, models): https://polyhaven.com/
- MetaHuman licence change (usable outside Unreal since 2025): https://www.cgchannel.com/2025/06/you-can-now-sell-metahumans-or-use-them-in-unity-or-godot/
- Unity render pipeline direction (HDRP in maintenance, features moving to URP): Unity's official roadmap posts; reason Unity was not chosen.

## Live Stage engine & compositor (Phases 1–2, 7)

- gogpu/wgpu (pure-Go WebGPU, used): https://github.com/gogpu/wgpu ; go-webgpu/webgpu: https://github.com/go-webgpu/webgpu
- Hardware video decode / encode & frame interpolation: NVIDIA NVENC / NVDEC (`ffmpeg`), Windows Media Foundation;
  RIFE optical-flow frame interpolation (for optional `24/30 → 60 fps` plate upscaling evaluated in Spike C)
- Jimenez, "Next Generation Post Processing in Call of Duty: Advanced Warfare" (SIGGRAPH 2014): bloom
- Heitz et al., "Real-Time Polygonal-Light Shading with Linearly Transformed Cosines" (2016): area lights
- Wronski, "Volumetric Fog" (SIGGRAPH 2014); Hillaire, "Physically Based and Unified Volumetric Rendering in Frostbite" (2015)
- AgX tonemapping: Blender 4.x and three.js implementations
- glTF for Go: https://github.com/qmuntal/gltf

## Listening (Phase 4)

- Beat This! (beat/downbeat tracking): https://github.com/CPJKU/beat_this
- All-In-One music structure analyzer: https://github.com/mir-aidj/all-in-one
- Demucs / HTDemucs (stems; original repo archived, maintained fork exists): https://github.com/facebookresearch/demucs
- Essentia models (mood valence/arousal, Discogs-EffNet genre/style; **CC BY-NC-SA 4.0**, commercial licence on request): https://essentia.upf.edu/models.html
- LAION-CLAP (audio-text embeddings, zero-shot mood/genre): https://github.com/LAION-AI/CLAP
- Whisper (optional lyric themes from the vocal stem): https://github.com/openai/whisper
- Qwen2.5-VL (local vision-language model for covers): https://github.com/QwenLM/Qwen2.5-VL
- MusicBrainz API: https://musicbrainz.org/doc/MusicBrainz_API ; Cover Art Archive: https://coverartarchive.org/
- Spotify Web API changes of 27 Nov 2024 (audio-features/analysis closed to new apps; Player queue still available): https://developer.spotify.com/blog/2024-11-27-changes-to-the-web-api
- winrt-go media control (GSMTC): https://pkg.go.dev/github.com/saltosystems/winrt-go/windows/media/control
- Pure-Go SQLite: https://pkg.go.dev/modernc.org/sqlite

## Studio generators (Phase 8)

- ComfyUI (local generation server with HTTP API): https://github.com/comfyanonymous/ComfyUI
- FLUX.1 (schnell: Apache-2.0; dev: non-commercial licence): https://github.com/black-forest-labs/flux
- Wan 2.x video models: https://github.com/Wan-Video/Wan2.2
- LTX-Video: https://github.com/Lightricks/LTX-Video
- TRELLIS.2 image-to-3D (MIT; 16 GB+ native, community low-VRAM setups for 8–12 GB): https://github.com/microsoft/TRELLIS.2
- Hunyuan3D 2 (check its regional licence limits): https://github.com/Tencent-Hunyuan/Hunyuan3D-2
- Depth Anything V2 (cover dioramas): https://github.com/DepthAnything/Depth-Anything-V2
- Anthropic Go SDK (LLM art director): https://github.com/anthropics/anthropic-sdk-go
- ONNX Runtime from Go without cgo: https://github.com/shota3506/onnxruntime-purego ; Windows ML: https://blogs.windows.com/windowsdeveloper/2025/09/23/windows-ml-is-generally-available-empowering-developers-to-scale-local-ai-across-windows-devices/

## Frontier (Phase 10)

- StreamDiffusion: https://github.com/cumulo-autumn/StreamDiffusion ; StreamDiffusionV2: https://arxiv.org/abs/2511.07399
- HS-TasNet (real-time stems): https://arxiv.org/abs/2402.17701
- BeatNet: https://github.com/mjhydri/BeatNet ; BEAST: https://arxiv.org/abs/2312.17156

## Room output (Phase 9)

- Hue Entertainment API: https://iotech.blog/posts/philips-hue-entertainment-api/
- WLED DDP: https://kno.wled.ge/interfaces/ddp/
