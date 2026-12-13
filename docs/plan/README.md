# Colossus Engine Plan (v2): start here

This folder is the plan for turning this project (a Go audio visualizer, see the root `README.md`) into a
stage-grade, "Anyma-level" show engine. It is written so someone with **no prior context** can pick it up. Read this
file first, then the phase file you are working on.

> **v2.1 revision (November 2026 — Hybrid Stage + Offline Studio).** v1 built good plumbing (clean audio, an HDR WebGPU
> renderer, one hand-made world "Chrome Colossus") but the result was not Anyma-level: three fixed "acts", one
> aesthetic for every song, everything invented live, and nothing produced ahead of time. v2.1 locks in the **Hybrid
> Relightable Cinema Plate + Go WebGPU Live 4K Stage Compositor** architecture: **every track gets its own show,
> designed from how it sounds, its cover and its context, pre-produced ahead of playback using Unreal Engine 5
> (headless offline MRQ) + Blender + ComfyUI to render `1080p/1440p → 4K` Relightable G-Buffer Plates (RGB + half-res
> Depth + World Normals) on a beat-warped timeline, while the Go WebGPU engine runs live as STAGE — compositing
> native-4K lasers, froxel haze, particles, and live beat-synced relighting on top (~1.5 GB VRAM, leaving ~8 GB free
> on RTX 3080 for background pre-production).** Phases 0–2 stay; see `00-diagnosis.md` §"Diagnosis v2".

---

## 1. The goal in one paragraph

Anyma's shows look expensive for three reasons: **production value** (content made months ahead in Cinema 4D, Houdini
and Unreal Engine 5, rendered at up to 16K by 100+ people), **authorship** (every visual event is designed against the
music's timeline and runs to timecode) and **specificity** (each song has its own world, character and story, and the
whole show has an arc). We copy all three, at personal scale: while you listen (or while your PC idles in Screensaver
Studio mode), the engine studies what is coming next in your queue, designs a show for each track (3-Layer Lego world,
Hero-in-the-Void or parametric shell, palette, camera language, cue list), builds and renders canonical or track-locked
`1080p/1440p → 4K` Relightable G-Buffer Plates offline in UE5/Blender/ComfyUI, and plays them back in the live Go WebGPU
Stage Compositor locked to the beat, with native-4K live light, relighting, lasers, froxel haze and particles on top.

## 2. What "Anyma-level" means here (three pillars, all measurable)

| Pillar | Meaning | How we check it |
|---|---|---|
| **Craft** | Exposure, contrast, materials, light, lens, motion and frame pacing at professional level. No amateur tells. | `art-direction.md` §1 checklist; blind A/B against pro show stills (properly run, see Phase 7). |
| **Authorship** | Visuals are scheduled on musical time with intent: builds create tension, drops release, cuts land on beat 1, one musical element drives one visual channel. | Drop-cut timing, phrase-quantized cuts, reaction budget (Phase 6). |
| **Specificity** | Each track gets a world that fits its mood, genre and cover; an album/playlist gets a coherent arc; two different songs never look the same. | Mood-fit ratings and variety metrics over a 30-track test set (Phase 5). |

## 3. The five rules (every design decision must follow these)

1. **Every song its own show.** The look is derived from the track (mood, energy, genre, structure), its cover art and
   its context (album, playlist, position in the set). There is no default world that everything falls back to except
   when generation genuinely fails.
2. **Pre-produce ahead of the music.** Analysis, design, asset generation, world assembly and 4K renders happen ahead of
   playback, as far ahead as the queue is known. At runtime the engine plays, relights, composites and directs.
3. **Schedule on musical time.** A beat/bar/phrase/section clock (from full-track analysis when the audio is known, from
   live tracking plus Song Memory when it is streamed) triggers every cue, compensated for audio/video latency.
4. **Use the best engine for the job.** Unreal Engine 5 (`UnrealEditor-Cmd.exe` + Movie Render Queue), Blender and ComfyUI
   run offline in Studio to produce film-grade 4K Relightable G-Buffer Plates and 3D/sky assets. The Go WebGPU engine
   (`internal/render/wgpu/`) runs live as **STAGE** — the 4K Relightable Stage Compositor + Procedural Stage Mode —
   avoiding dual real-time engines and keeping live VRAM around ~1.5 GB. Go is also the brain: listening, art direction,
   directing, scheduling, asset pipeline.
5. **Never hurt the frame.** Nothing heavy runs on the frame's critical path; GPU work for pre-production is leased
   around the live show (quiet sections, idle time, or a second GPU) and the live frame always wins.

## 4. How one listening session works (end to end)

```
t = -∞   Library / queue known (local album, playlist file, Spotify queue, or just "now playing")
         └─ LISTENER analyses each upcoming track (beats, sections, stems, mood, genre)      → TrackProfile
         └─ CONTEXT reads covers + metadata (vision model, tags, album grouping)             → CoverProfile
         └─ ART DIRECTOR writes a Show Bible for the album/playlist (arc, motifs, families)
            and a Show Script per track (scenes per section, worlds, shots, cues, hero beats)
         └─ STUDIO generates assets (textures, 360° skies, Hero-in-the-Void / cover-lifted 3D meshes,
            dioramas), assembles 3-Layer Lego scenes in headless UE5, renders upscaled 4K Relightable
            G-Buffer Plates (RGB + half-res Depth + World Normals)                         → Vault
t = 0    Track starts: DIRECTOR runs the Show Script on the musical clock
         └─ STAGE (Go WebGPU, live) composites beat-warped 4K plates with depth-occluded native-4K
            lasers, froxel haze, particles & normal-buffer relighting (or Procedural Mode if L1/L2)
         └─ ROOM lights follow the same cues
t = end  Song Memory is updated; next track's show is already loaded
```

## 5. Two audio situations (the plan handles both, honestly)

| | **Known audio** (local files, our own player, or an external player matched to a library file) | **Streamed audio** (Spotify, YouTube, Apple Music, via loopback capture) |
|---|---|---|
| What we know ahead | The whole waveform of every upcoming track | Only what is playing now; the *identity* of upcoming tracks if a queue API is connected (Spotify `GET /me/player/queue`, Premium + OAuth) |
| Analysis | Full offline analysis before the track plays: exact beats, sections, drops, stems, mood curve | Live tracking during the first play; the full TrackProfile is built from the captured play and stored in Song Memory (analysis only, never the audio) |
| Show | Linear show script with every cue on its exact beat; 4K relightable plates rendered for key moments or full track | First play: modular show + canonical beat-warped 4K plates scrubbed by live `MusicTime` (pre-built from queue identity + cover + tags). Replays: full linear show like known audio |
| Pre-production horizon | Whole album / playlist (+ idle Screensaver Studio) | Queue identity + recent history (canonical beat-warped Hero-in-the-Void plates, cover dioramas, palette); timing comes live |

Spotify's audio-features/audio-analysis endpoints are closed to new apps since 27 Nov 2024, so we never depend on them.

## 6. Target architecture (details in `01-architecture.md`)

```
                       ┌──────────────────────────── colossus.exe (Go) ────────────────────────────┐
 AUDIO (loopback /     │  EAR (live clock) ─┐                                                       │
 own player) ─────────►│  LISTENER ─────────┼─► ART DIRECTOR ─► Show Bible / Show Scripts ─► VAULT  │
 QUEUE / LIBRARY ─────►│  CONTEXT (covers) ─┘          │                                      ▲     │
                       │                               ▼                                      │     │
                       │                    DIRECTOR (240 Hz) ── Frame ──┬──► STAGE (Go WebGPU│     │
                       │                               │                 │ 4K Compositor+Proc)│     │
                       │                               │                 └──► ROOM (DMX/Hue)  │     │
                       │                    STUDIO (jobs, GPU leases, Screensaver daemon) ────┘     │
                       └──────────────┬─────────────────────────────────────────────────────────────┘
                                      │ supervises offline (never live critical path)
        ┌─────────────────────────────┼───────────────────────────────┬──────────────────────┐
        ▼                             ▼                               ▼                      ▼
  ml-sidecar (Python:          comfyui (Python:                UnrealEditor-Cmd       Blender / ffmpeg
  beats, sections, stems,      images, 360° skies, depth,      (headless 3-Layer      (retopo, VAT,
  mood, vision, TRELLIS.2)     TSR/DLSS/RIFE, textures)        Lego MRQ G-Buffer)     NVENC 10-bit pack)
```

## 7. Glossary

| Term | Meaning |
|---|---|
| **EAR** | Live audio subsystem (exists): capture, features, beat phase, live sections. |
| **LISTENER** | Deep, offline track analysis: beats/downbeats, sections, drops, stems, mood/genre, energy curve, "moments". |
| **CONTEXT** | Everything that is not audio: cover art understanding, metadata, tags, album grouping, queue. |
| **TrackProfile** | LISTENER + CONTEXT output for one track (JSON in the Vault). |
| **MoodVector** | Fused descriptor: valence, arousal, tension, darkness, density, organic↔synthetic, intimate↔monumental, warmth, genre/style probabilities, cover semantics; also as a curve over sections. |
| **Style family** | A named aesthetic (e.g. "Chrome Cathedral", "Abyssal Bioluminescence", "Glass Botanica") with rules for value key, palette, materials, environments, heroes, light, camera, motion. Library in `styles/`. |
| **World DNA** | A concrete, seeded parameter set for one world inside a style family: environment, hero, materials, palette, light rig, atmosphere, FX, camera and motion language. The renderer builds a world from it. |
| **Show Bible** | Album/playlist-level design: arc, recurring motifs and hero, palette progression, family per track, variety constraints. |
| **Show Script** | Track-level cue list: scenes mapped to sections and moments, shots, cues, hero beats, transitions, which moments get 4K plates. |
| **Scene** | One stretch of a Show Script (usually one section) in one world variant. Replaces v1's fixed "acts". |
| **ART DIRECTOR** | Writes Show Bibles and Show Scripts: rule-based composer (offline, deterministic) plus an optional LLM writer with vision, both constrained to the style library vocabulary. |
| **DIRECTOR** | Live show brain: runs the Show Script on the musical clock, issues per-frame cues, enforces reaction budget and safety. |
| **STAGE** | Live Go WebGPU 4K Relightable Stage Compositor (`internal/render/wgpu/`). Plays hardware-decoded 4K Relightable G-Buffer Plates scrubbed by `MusicTime`, composites depth-occluded native-4K optics (lasers, froxel haze, 131k particles) and live normal-buffer relighting on top, and runs Procedural Mode when no plate is active. |
| **Procedural Mode** | Built-in Stage fallback (Phases 1–2 WebGPU PBR + procedural shells, 360° skies, glTF heroes, cover dioramas) used at readiness L1/L2 or between plates—same window, same swapchain, zero process switching. |
| **STUDIO** | Offline pre-production: job system, generators, headless UE5 MRQ (`UnrealEditor-Cmd`), Blender, ComfyUI, quality gate, plus Idle Screensaver Studio daemon. |
| **VAULT** | Content-addressed asset store + SQLite index (TrackProfiles, Song Memory, assets, plates). |
| **Plate** | A pre-rendered **Relightable G-Buffer Plate** rendered offline at `1080p/1440p @ 24–30 fps` and upscaled via TSR/DLSS to 4K (+ optional RIFE 60 fps): 10-bit HEVC/AV1 RGB + packed half-res 16-bit Depth & World Normals + canonical beat-map metadata so STAGE can beat-warp and relight it live. |
| **Hero-in-the-Void** | Anyma-inspired default plate mode: pitch-black/minimalist void containing one extraordinarily detailed 3D centerpiece (curated Fab/MetaHuman/cover-lifted hero) performing hypnotic motion—fast to render in UE5 MRQ with crisp silhouettes, wrapped live in Stage lighting, haze and lasers. |
| **Screensaver Studio** | Idle background daemon that pre-warms favorite local albums, pinned playlists and recent Spotify history whenever the PC is idle, strictly thermally capped. |
| **Readiness level** | How prepared a track is: L0 script → L1 procedural WebGPU world + cover diorama → L2 generated 360° sky + Hero-in-the-Void / cover-lifted 3D mesh → L3 canonical beat-warped 4K relightable plates → L4 full linear 4K render. |
| **Song Memory** | Stored timeline of a streamed track (beats, sections, drops, energy) for perfect replays. |

## 8. Phases (do them in order unless marked parallel)

| # | File | Goal | Size | Status |
|---|---|---|---|---|
| 0 | [`phase-0-foundations.md`](phase-0-foundations.md) | Fix bugs, rebuild audio analysis, record/replay, HUD | 1 wk | Done |
| 1 | [`phase-1-renderer.md`](phase-1-renderer.md) | Go WebGPU renderer: HDR, bloom, governor | 2–3 wk | Done |
| 2 | [`phase-2-look.md`](phase-2-look.md) | Native look: PBR, light cards, haze, particles, lens; "Chrome Colossus" | 3–4 wk | Engineering done; blind A/B **not run** (runs in Phase 7) |
| 3 | [`phase-3-spikes.md`](phase-3-spikes.md) | Go/no-go spikes: UE5 MRQ G-buffer plate, WebGPU compositor + beat-warp, upscale bake-off, ML & GPU sharing | 1–2 wk | |
| 4 | [`phase-4-listening.md`](phase-4-listening.md) | Understand every track and cover: TrackProfile, MoodVector, queue/library awareness | 3 wk | |
| 5 | [`phase-5-art-director.md`](phase-5-art-director.md) | Style families, 3-Layer Lego World DNA, Show Bible, Show Script, LLM + rule writers | 3–4 wk | |
| 6 | [`phase-6-director.md`](phase-6-director.md) | Live director: run Show Scripts on musical time, latency, safety, track transitions | 2–3 wk | |
| 7 | [`phase-7-stage-compositor.md`](phase-7-stage-compositor.md) | Go WebGPU Stage Compositor: NVDEC 4K plates, beat-warping, depth occlusion, normal relighting, Procedural Mode | 3–4 wk | |
| 8 | [`phase-8-studio.md`](phase-8-studio.md) | Offline Studio: Hero-in-the-Void, 3-Layer Lego UE5 MRQ automation, TSR/DLSS→4K, Screensaver daemon, quality gate | 5–6 wk | |
| 9 | [`phase-9-beyond-screen.md`](phase-9-beyond-screen.md) | DMX / Hue / WLED, dual screen, Spout/NDI, MIDI/OSC | 2 wk | |
| 10 | [`phase-10-frontier.md`](phase-10-frontier.md) | Optional: live UE5 StageLink backend, real-time diffusion restyle, live ML stems, splat worlds, learned taste | ongoing | |

Parallel work: Phase 4 (Listening) and Phase 7 Tasks 1–3 (plate decoder & compositor bring-up) can run side by side after Phase 3. Phase 6 builds directly against Stage's Procedural Mode while plate compositing lands.

**The app must keep running after every phase.** New subsystems sit behind interfaces; Stage Procedural Mode keeps working at full speed while plate compositing rolls in; the rule-based art director works before the LLM writer exists.

Supporting documents:

- [`00-diagnosis.md`](00-diagnosis.md): v1 audit of the original app, plus "Diagnosis v2": why v1's result is not Anyma-level.
- [`01-architecture.md`](01-architecture.md): processes, subsystems, data types, protocols, GPU arbitration, package layout.
- [`art-direction.md`](art-direction.md): universal craft rules, the style-family system, mood→style mapping, choreography, safety.
- [`references.md`](references.md): sources, models and libraries with licences.
- [`demo/colossus-demo.html`](demo/colossus-demo.html): browser prototype of one style family (Chrome Cathedral) and the v1 director.

## 9. How to work on this plan

1. Pick the lowest-numbered phase that is not done (see the checklist below).
2. Read that phase file top to bottom: **Goal**, **Prerequisites**, **Tasks**, **Acceptance criteria**, **Pitfalls**.
3. Work task by task on a branch; each task is a separate, reviewable commit that leaves the app runnable.
4. A phase is done only when every acceptance criterion is met **and evidenced** (numbers, screenshots, logs, rater
   sheets) in the phase file's "Results" section. Criteria that need people (A/B tests, ratings) stay unticked until
   the people have actually done them; write "not run" rather than ticking.
5. Tick the checklist below in the same commit that completes the phase.

Development environment: Windows 10/11, Go 1.25+, Unreal Engine 5 (latest 5.x, pinned in Phase 3), Python 3.11+ managed
by `uv` for sidecars, an NVIDIA GPU (see §11).

## 10. Status checklist

- [x] Phase 0: Foundations
- [x] Phase 1: Renderer spike and migration
- [ ] Phase 2: The look (engineering complete; blind A/B deferred to Phase 7; upgraded to Stage)
- [ ] Phase 3: Spikes
- [ ] Phase 4: Listening
- [ ] Phase 5: Art director
- [ ] Phase 6: Live director
- [ ] Phase 7: Stage (Go WebGPU 4K Relightable Compositor & Procedural Mode)
- [ ] Phase 8: Studio (Offline UE5 MRQ + Screensaver pre-production)
- [ ] Phase 9: Beyond the screen
- [ ] Phase 10: Frontier (optional, incl. live UE5 StageLink)

## 11. Hardware assumptions

The plan is written for the current dev PC (NVIDIA RTX 3080, 10 GB VRAM, measured in Phases 1–2) and scales up. Phase 3
measures real numbers and writes `docs/plan/hardware-profile.md`; every budget in Phases 7–8 reads from it.

| Profile | Example | Live Stage (Go WebGPU) | Pre-production while watching | Overnight / Screensaver Studio |
|---|---|---|---|---|
| **Single GPU, 10–12 GB** | RTX 3080 / 4070 | Native 4K optics over `1080p/1440p→4K` plates, 60–120 fps (~1.5–2.5 GB VRAM, ~8 GB free) | Background Studio jobs in quiet sections / non-drop bars (images, skies, canonical Hero-in-the-Void MRQ plates) | Full batch: `1080p/1440p → 4K` TSR/DLSS G-buffer plates, TRELLIS.2 cover-3D |
| **Single GPU, 16–24 GB+** | RTX 4080 / 4090 / 5090 | Native 4K 120 fps | Continuous lookahead with generous VRAM caps (plus optional Phase 10 live UE5 StageLink) | Full-length linear 4K renders for pinned albums |
| **Two GPUs or a second PC** | any + render node | GPU 0 (~1.5 GB) | GPU 1 / node runs Studio continuously | Same |

## 12. Non-negotiables

- **Photosensitivity safety:** never more than 3 full-screen flashes per second (target 2), one limiter at the output
  of every renderer and room light; a global strobe-off switch; strobe off by default when the OS reduced-motion setting
  is on. See `art-direction.md` §7.
- **No allocations in per-frame or audio-thread hot paths** (Go side).
- **The live frame always wins.** Studio jobs yield the GPU; a missed generation deadline falls back, never stalls.
- **Works offline and without API keys.** LLM/vision/cloud services improve results but are optional; the rule-based
  art director, local models and the asset library cover everything.
- **Licences recorded** for every model, asset and generated output (some music models are non-commercial; fine for
  personal use, flagged in `references.md`).
- **Streamed audio is never stored.** Analysis results (beats, sections, embeddings) are kept; audio buffers are not.

## 13. Locked decisions (v2.1)

1. **Architecture:** **Hybrid Offline UE5 Studio + Live Go WebGPU 4K Stage Compositor** (`phase-7-stage-compositor.md`). Optional live UE5 `ColossusStage.exe` / StageLink moves to `phase-10-frontier.md`.
2. **Music sources:** **Both** local library and Spotify/streamed audio are first-class; beat-warped canonical Hero-in-the-Void plates unlock L3 cinema quality even on streamed first plays from queue identity + cover art.
3. **Art director:** Offline deterministic rule engine always available; **optional Claude Vision / cloud LLM** when API key is configured.
4. **Hardware target:** Single **RTX 3080 (10 GB VRAM)** is first-class (~1.5 GB live Stage + ~8 GB headroom for Studio & Idle Screensaver Studio); optional second GPU / render node supported natively.
