# 01: Target architecture (v2.1)

This is the end state. Phases 0–2 built the Go core and the Go WebGPU renderer; Phases 3–10 add listening, art
direction, the 4K Relightable Stage Compositor upgrade, and the offline UE5/Blender/ComfyUI Studio behind interfaces so
the app keeps running after every phase.

## 1. Processes

The system is several processes on one PC (optionally a second render node), supervised by the Go app.

| Process | Language | Role | Lifetime |
|---|---|---|---|
| `colossus.exe` | Go | Brain & **STAGE**: EAR, LISTENER orchestration, CONTEXT, ART DIRECTOR, DIRECTOR, STUDIO scheduler (+ Screensaver daemon), VAULT, ROOM, Live Go WebGPU 4K Relightable Stage Compositor & Procedural Mode, control UI | Always |
| `ml-sidecar` | Python (uv env, PyTorch/ONNX) | Music analysis (beats, sections, stems, mood, genre), vision (cover understanding), cover-to-3D (`TRELLIS.2`) & depth dioramas | On demand, kept warm |
| `comfyui` | Python (ComfyUI, HTTP API) | Image, texture, 360° sky/HDRI, upscale (`TSR`/`DLSS`/RIFE) workflows | On demand (Studio) |
| `UnrealEditor-Cmd.exe` | UE5 editor, headless | Offline 3-Layer Lego world assembly (Python editor scripting), Movie Render Queue `1080p/1440p → 4K` Relightable G-Buffer plates (RGB + half-res Depth + World Normals) | Per Studio job |
| `blender` | Blender headless | Automated retopology, UV prep, Vertex Animation Textures (VAT) for procedural Stage heroes | Per Studio job |
| `ffmpeg` | — | NVENC 10-bit HEVC/AV1 plate & packed depth/normal encoding, thumbnails; NVDEC/MF assist if needed | Per job |

Why separate processes: Python ML stacks, Blender and Unreal cannot live inside a Go binary; keeping Unreal purely offline
eliminates a dual real-time C++ codebase and prevents ~5–7 GB VRAM contention on a single 10 GB RTX 3080. Each sidecar
can be restarted, throttled by GPU leases, or moved to another machine without risking live frame pacing.

All sidecars talk to Go over localhost: HTTP/JSON for jobs, files in the Vault for large outputs. Go starts them with
low process priority and a VRAM budget (environment variables / model flags), restarts them on crash, and kills
heavy ones during drops.

## 2. Subsystems

| Subsystem | Runs on | Rate | Must never |
|---|---|---|---|
| EAR (live capture + clock) | Go, OS-locked goroutine | Every audio packet | Block, allocate, take a lock the render path holds |
| LISTENER (deep analysis) | Go orchestrates, `ml-sidecar` computes | Per track, ahead of time | Run heavy GPU models during a drop |
| CONTEXT (covers, metadata, queue) | Go + `ml-sidecar` (vision) + optional cloud | Per track / per queue change | Block the UI on the network |
| ART DIRECTOR | Go (rules) + optional LLM over HTTP | Per album/playlist and per track | Emit anything outside the style vocabulary |
| DIRECTOR | Go goroutine | 240 Hz | Touch GPU objects; wait on disk/network |
| STAGE | `colossus.exe` (`internal/render/wgpu`, Go WebGPU) | Display rate | Wait on disk/network, allocate per frame, or stall decode ring buffer |
| STUDIO | Go job scheduler + offline sidecars (`UnrealEditor-Cmd`, Blender, ComfyUI, `ml-sidecar`) | Background / idle | Use the GPU without a lease |
| VAULT | Go library (disk + SQLite) | On demand | Be read synchronously from a render loop |
| ROOM | Go goroutine (UDP) | 40–60 Hz | Drift from what the viewer sees |

Threads inside Go communicate with lock-free single-writer snapshots (`atomic.Pointer` to immutable structs), as in v1.

## 3. Package layout (Go)

```
main.go                     // wiring only
internal/ear/               // live capture, features, beat tracker, live sections (exists)
internal/clock/             // Features, Clock (exists), + MusicTime helpers
internal/listen/            // TrackProfile builder, sidecar client, Song Memory upgrade, MoodVector fusion
internal/context/           // cover fetch, CoverProfile, metadata tags, album grouping, queue sources
internal/source/            // audio sources: loopback, own player (local files), replay; queue providers
internal/artdir/            // style library loader, World DNA generator, Show Bible + Show Script writers, validators
internal/director/          // scheduler, shots, cues, reaction budget, safety limiter, transitions
internal/render/            // Backend interface; render/wgpu = STAGE (4K Relightable Compositor + Procedural Mode)
internal/studio/            // jobs, GPU leases, Screensaver daemon, lookahead planner, generators/*, unreal/*, gate/*
internal/vault/             // content-addressed store, SQLite index, Song Memory
internal/room/              // DMX, WLED, Hue
sidecars/ml/                // Python: analysis + vision + TRELLIS.2 / depth dioramas (uv project)
sidecars/comfy/             // ComfyUI workflows (JSON) + model manifest
studio_ue/                  // Headless UE5 project (3-Layer Lego shells, Hero-in-the-Void templates, MRQ Python scripts)
styles/families/*.yaml      // style family library (data)
shows/                      // grammar, fixtures, overrides (hot-reloaded)
assets/vault/               // Vault (git-ignored)
```

## 4. Core data types (Go sketches; refine while implementing)

```go
// internal/listen
type TrackProfile struct {
    Key        TrackKey          // normalized artist|title|duration, plus file hash when known
    Source     SourceKind        // KnownAudio | Streamed | StreamedWithMemory
    BPM        float32
    Beats      []float64         // seconds; exact for known audio
    Downbeats  []float64
    Sections   []Section         // {Start, End, Label: intro|build|drop|break|outro|verse|chorus..., Energy}
    Moments    []Moment          // {T, Kind: drop|riser|impact|vocal_hook|silence|key_change, Strength}
    Energy     []float32         // per-bar loudness/density curve
    Stems      *StemEnvelopes    // per-bar drums/bass/vocals/other energy (known audio, or after first play)
    Key        string; Mode string
    Mood       MoodVector
    MoodCurve  []MoodVector      // per section
    Cover      CoverProfile
    Tags       []string          // genre/style tags from metadata providers
}

type MoodVector struct {
    Valence, Arousal, Tension, Darkness, Density float32 // 0..1
    Organic                                           float32 // 0 synthetic .. 1 organic
    Scale                                             float32 // 0 intimate .. 1 monumental
    Warmth                                            float32
    Genre    map[string]float32                              // style probabilities (e.g. "melodic techno": 0.7)
    Words    []string                                        // short mood words ("euphoric", "melancholic")
}

// internal/context
type CoverProfile struct {
    Palette    [6]OKLab           // sorted by area; Accent = most chromatic cluster
    Subjects   []string           // "lone figure", "ocean", "neon sign", "marble statue"
    Setting    string             // "night city", "desert", "abstract", "studio portrait"
    Materials  []string           // "chrome", "glass", "paper", "skin", "concrete"
    Era        string             // "80s airbrush", "90s rave flyer", "contemporary 3D"
    MoodWords  []string
    WorldSeeds []string           // concrete ideas the art director may use ("the statue becomes the hero")
    Embedding  []float32          // image embedding for retrieval/similarity
    HasText    bool
}

// internal/artdir
type WorldDNA struct {
    Family      string            // style family id
    Seed        uint64
    VoidMode    bool              // Anyma-style Hero-in-the-Void default (pitch-black/minimalist void + high-detail centerpiece)
    ShellID     string            // 3-Layer Lego Layer 1 architectural shell (when VoidMode is false or shell accents are active)
    SkyRef      vault.AssetRef    // Layer 1 infinite 360° equirectangular HDR sky
    Environment EnvSpec           // archetype, scale, terrain/architecture params, horizon treatment
    Hero        HeroSpec          // Layer 2 archetype (android, statue, creature, monolith, cover-3d, cover-diorama...), asset ref, materials, poses
    Palette     PaletteSpec       // value key (low/high), neutrals, accent(s) in OKLab
    Lights      LightRigSpec      // key/rim/fill, light cards, beams, lasers, practicals
    Atmosphere  AtmosSpec         // haze density/height, fog color, volumetric quality
    FX          []FXSpec          // particle systems, sims (VAT/geometry cache), weather
    Camera      CameraLanguage    // lens range, move vocabulary, cut rate, handheld amount
    Motion      MotionLanguage    // how things move: slow/monumental, fluid, jittery, mechanical
    Reaction    map[string]string // musical element -> visual channel (family default, per-world override)
}

type ShowScript struct {
    Track     TrackKey
    Bible     BibleRef
    Worlds    []WorldDNA         // usually 2–4 per track (variants/locations)
    Scenes    []Scene
    Plates    []PlateRequest     // signature moments to pre-render (e.g. drop 1, beats 0–32)
    Fallback  bool               // true when written by rules because the LLM was unavailable
}

type Scene struct {
    From, To     MusicTime        // bar/beat (known audio) or section index (streamed first play)
    World        int              // index into Worlds
    Shots        []ShotRef        // ordered; cut rules from the family's camera language
    Cues         []Cue            // flashes, blackouts, hero beats, light changes, FX bursts
    Intensity    int              // 0..5: how many reaction channels are live
    TransitionIn TransitionSpec   // cut, flash cut, crossfade, morph, camera fly-through, dissolve
}

// internal/director (per frame, immutable once published)
type Frame struct {
    MusicTime float64            // beats, latency-compensated for display time
    Scene     int; World int
    Shot      ShotState          // camera transform, lens (focal mm, f-stop, focus), rig id
    Lights    [16]LightCue
    Lasers    LaserCue
    Strobe    float32            // already rate-limited
    Hero      HeroCue            // emissive, pose blend, dissolve
    FX        [8]FXCue
    Look      LookCue            // exposure, LUT id, bloom, grain, haze
    Plate     PlateCue           // active G-buffer plate, beat-warped playhead, relight gains
}

type PlateCue struct {
    PlateID       vault.Key
    CanonicalBeat float64 // continuous beat position inside canonical 8/16-bar plate (driven by MusicTime)
    Rate          float32 // musical stretch factor / flow hint
    Opacity       float32 // 0 = pure procedural Stage; 1 = full plate + live optics
    HasDepth      bool    // true = composite live lasers/haze/particles against half-res plate depth
    HasNormal     bool    // true = bounce live kick/rim/strobe lights off packed world normals
    RelightGain   float32 // 0..2 intensity multiplier for live Stage relighting over the plate
}
```

## 5. Interfaces

```go
// internal/render: implemented by STAGE (Go WebGPU in internal/render/wgpu);
// Phase 10 optionally adds an external live UE5 StageLink backend.
type Backend interface {
    Init(cfg Config) error
    LoadWorld(ctx context.Context, w artdir.WorldDNA, assets []vault.AssetRef) (WorldHandle, error) // async
    Prewarm(h WorldHandle) error              // decode plate ring buffer / compile shaders ahead of scene change
    Draw(f *director.Frame) (Stats, error)    // draws relightable plate + native-4K live optics + procedural fallback
    Capabilities() Caps                       // supported resolutions, codec decode, max relight passes
    Close()
}

// internal/source
type QueueProvider interface { // local playlist, our own player, Spotify queue, GSMTC "now playing"
    Upcoming(ctx context.Context, n int) ([]TrackRef, error)
    Changes() <-chan struct{}
}

// internal/studio
type Job struct {
    Key      vault.Key        // hash of inputs; identical jobs deduplicated
    Kind     string           // "analyze", "cover", "texture", "sky", "hero3d", "plate", "assemble", "mrq"...
    Track    TrackKey
    Deadline time.Time        // derived from the queue and the Show Script
    Needs    Resources        // GPU VRAM MB, est. GPU seconds, CPU cores, sidecar
    Run      func(ctx context.Context, lease *GPULease) (vault.AssetRef, error)
}
```

## 6. Relightable Plate Contract (Studio → Stage)

Studio and Stage communicate cleanly through Vault artifacts rather than a live dual-engine RPC link:

| Artifact | Format | Content |
|---|---|---|
| Color pass (`rgb.mkv` / `.mp4`) | 4K (upscaled from `1080p`/`1440p` @ `24–30 fps`, optional RIFE `60 fps`), 10-bit HEVC or AV1 (NVENC) | Clean hero/world plate with restrained baked bloom (live optics happen in Stage) |
| G-Buffer companion (`gbuff.mkv`) | Half-res (`1920×1080`) packed stream or tiled atlas | Left/top: 16-bit view-space Depth (also yields a crisp foreground alpha/matte cutout where `Depth < farClip`, or packed 8-bit matte channel); Right/bottom: octahedral 16-bit World Normals (+ optional rim/emissive mask), letting `VoidMode` Hero-in-the-Void plates composite onto live 360° AI skies, bright high-key cycloramas, or procedural shells without re-rendering |
| Manifest (`plate.json`) | JSON metadata | Canonical `BPM`, bar/beat count (e.g. 8-bar build, 16-bar drop), `VoidMode`, camera FOV & near/far planes for exact live laser/haze depth alignment, licence provenance |

STAGE pre-rolls upcoming plates via hardware decode (`NVDEC` / Windows Media Foundation) into a GPU texture ring buffer ahead of scene boundaries. If a plate is not ready (L1/L2) or finishes early, STAGE seamlessly renders the same `WorldDNA` in Procedural Mode without switching windows or processes.

## 7. GPU arbitration & Screensaver Studio

- Live STAGE (`internal/render/wgpu/`) uses ~1.5–2.5 GB VRAM on RTX 3080 (10 GB), leaving ~7.5–8 GB free for Studio.
- Studio jobs declare `Needs` (VRAM, estimated GPU seconds). A **GPU lease** is granted when:
  live intensity ≤ 2 (no drop in the next 8 bars per the Show Script), VRAM headroom ≥ need + 1 GB, and Stage's frame
  time p95 over the last 2 s is below 80% of budget.
- Leases are revocable: on a forecast drop or a frame-time spike, Go pauses the job (ComfyUI interrupt, MRQ job kill
  and resume from the last frame, sidecar batch boundary).
- **Idle "Screensaver Studio" daemon:** when nothing is playing or the user is AFK (`lastInput > idleThreshold`, GPU temp < thermal cap), Studio wakes automatically to pre-warm favorite local albums, pinned playlists, and recent Spotify history with canonical beat-warped Hero-in-the-Void plates.
- When the show window is visible again, live Stage reclaims priority cleanly within one frame.
- With a second GPU or render node, Studio jobs go there and never lease GPU 0.

## 8. Data flow during playback

1. EAR publishes `Features`/`Clock`; when a TrackProfile exists, the clock aligns to its beat grid (known audio: exact;
   streamed: Song Memory cross-correlation).
2. DIRECTOR advances the Show Script at 240 Hz and publishes `Frame` for `now + displayLatency` (including `PlateCue.CanonicalBeat` scrubbed by `MusicTime`).
3. STAGE (Go WebGPU) decodes/warps any active Relightable Plate, composites native-4K depth-occluded lasers/haze/particles and normal-buffer relighting (or Procedural Mode when `Opacity == 0`), and reports frame pacing stats.
4. ROOM sends light values stamped for the same display time.
5. STUDIO keeps working down the queue; finished plates and 3D/sky assets are registered in the Vault (`Prewarm` for upcoming scenes) and activated cleanly at scene boundaries.

## 9. Latency model (unchanged from v1)

`audible = capture time + audio output latency`; `visible = render time + swapchain/present latency + display lag`.
Cues for music time `m` are drawn at `wall(m) - (displayLatency - audioOutputLatency)`. Running a single live
WebGPU renderer keeps display-path latency tight and deterministic; hardware video decode pre-rolls frames into a
beat-indexed GPU ring buffer so plate scrub latency stays ≤ 1 frame. Calibration screen (Phase 6) verifies end-to-end sync.

## 10. Why Hybrid UE5 Offline Studio + Go WebGPU Live Stage (decision record)

| Option | Verdict |
|---|---|
| **Hybrid: Offline UE5 Studio + Live Go WebGPU Stage** | **Chosen.** UE5 Movie Render Queue (`UnrealEditor-Cmd.exe`, Lumen, Nanite, MetaHuman, Python scripting) produces film-grade `1080p/1440p → 4K` Relightable G-Buffer Plates (RGB + Depth + Normals) offline with zero 10 GB VRAM contention and zero C++ live-engine maintenance. Our proven 2.55 ms p99 Go WebGPU engine composites native-4K live optics, froxel haze, 131k particles, and beat-synced relighting on top at 60–120 fps. |
| Live `ColossusStage.exe` (UE5 runtime) | Deferred to `phase-10-frontier.md` as an optional backend for multi-GPU / 4090+ setups: running live Lumen on a 10 GB RTX 3080 leaves zero headroom for background Studio pre-production and adds a heavy real-time C++ codebase. |
| Unity 6 | Not chosen: HDRP is in maintenance mode with weaker offline MRQ/film pipeline than UE5. |
| Blender only | Used in Studio (headless retopology, VAT bakes), alongside UE5 MRQ and ComfyUI. |
| Procedural WebGPU only | Stays inside STAGE as Procedural Mode (L1/L2 & between plates), while Hero-in-the-Void + 3-Layer Lego UE5 plates supply Anyma-grade production value (fixing Diagnosis v2, V5). |
| TouchDesigner / Notch | Not automatable/headless in the same way; fine for look-dev sketches. |

v2.0 briefly proposed replacing Go WebGPU live with a packaged UE5 runtime (`ColossusStage.exe`); v2.1 locks in the cleaner
hybrid split so the user's existing RTX 3080 can render 4K cinema plates offline *and* composite live at 120 fps with
8 GB of free VRAM headroom.
