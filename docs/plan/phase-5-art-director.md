# Phase 5: Art director (3–4 weeks)

## Goal

Replace the fixed acts with designed shows. For each album/playlist a **Show Bible**; for each track a **Show Script**
of scenes in generated worlds, chosen from a style library to fit the music, the cover and the context.

## Prerequisites

Phase 4 (TrackProfiles). Builds immediately against Stage's Procedural Mode (`internal/render/wgpu`) for L1/L2 worlds,
and schedules L3/L4 Hero-in-the-Void + 3-Layer Lego Relightable G-Buffer Plates once Phase 7–8 land.

## Tasks

### Task 1: Style library (`styles/families/*.yaml`)

- Write the 12 starter families + Cover-native from `art-direction.md` §2 as data files with the full schema.
- Map each family onto the **3-Layer Lego Stage**: compatible Layer 1 shells (plus `VoidMode` Hero-in-the-Void default),
  Layer 2 hero archetypes, Layer 3 material/lighting/camera/grade presets, transitions, reaction mapping, and `music_fit`.
- A validator (`cmd/styles check`) and a contact-sheet tool that renders one thumbnail per family in Stage Procedural Mode
  (upgraded as Studio templates land) for review.

### Task 2: World DNA generator (`internal/artdir/dna.go`)

- Input: family, TrackProfile (MoodVector, cover), Bible constraints, seed. Output: a valid `WorldDNA`.
- Palette: start from the cover palette in OKLab; pick the accent within the family's hue range (rotate toward it if
  close, else use the family default); set neutrals and value key from the family; check contrast rules.
- Hero: from the family's archetypes; **cover subject promotion** when the CoverProfile has a strong subject (e.g. a
  statue, an animal, a face): request a generated hero mesh (Phase 8) and use the archetype as fallback.
- Environment, lights, atmosphere, FX: sample within family ranges with the seed; MoodVector shifts them (arousal →
  more beams/FX density/cut rate; darkness → lower key; scale → wider lenses and bigger environment).
- **VoidMode & 3-Layer Lego fields:** default high-focus drop/climax worlds to `VoidMode: true` (Anyma-style
  **Hero-in-the-Void**: dark/minimalist void + one rich hero performing hypnotic choreography so plates render fast and
  composite cleanly with live Stage beams/haze); pick one of the 4–5 Layer 1 shells + 360° sky for architectural sections.
- Variants: generate 2–4 worlds per track (main, intimate variant for breaks, escalated VoidMode/Lego variant for drop 2).
- Determinism: same inputs + seed → same DNA (cache key).

### Task 3: Show Bible (album / playlist)

- Arc template chosen from the sequence of track MoodVectors (e.g. *ascent*, *descent and rebirth*, *journey*,
  *steady state* for a DJ-style playlist).
- 1–3 families for an album (more for a mixed playlist), a recurring hero or motif, a palette progression, and variety
  constraints (`art-direction.md` §3).
- Re-planned incrementally when the queue changes; tracks already prepared keep their scripts unless the change is big.

### Task 4: Show Script (track)

- Scenes from sections: one scene per section by default; long sections split at phrase boundaries; short ones merge.
- Shots from the family's camera language and the section intent (`art-direction.md` §4); cuts on phrases, drop cut on
  beat 1, blackout/breath before drops.
- Cues: flashes (through the limiter), blackouts, hero beats (awaken, transform, dissolve, re-form) placed on moments
  from the TrackProfile (drops, impacts, vocal hooks).
- Intensity level per scene (0–5) from energy + section.
- Plate requests: 1–4 signature moments per track (drop 1 reveal, drop 2 escalation, a transformation), emitted either as
  **canonical beat-warped plate specs** (e.g., 8-bar build / 16-bar drop rendered ahead of time even for streamed/Spotify
  queues via `MusicTime`) or exact beat ranges for known local tracks.
- Streamed first play: a **modular** script (one scene template per section type + transition rules); the live
  director binds it to sections as they are detected.

### Task 5: Writers

- **Rule-based composer** (always available, deterministic): scores families (`art-direction.md` §3), generates DNA,
  fills scripts from templates. This alone must produce good, varied shows.
- **LLM art director** (optional): Claude with vision via the official Go SDK
  (`github.com/anthropics/anthropic-sdk-go`; read its docs for current model names and structured-output parameters
  instead of guessing). Input: TrackProfile summary, the cover image, the Bible, the family library (cached prompt),
  the rule-based top-k families and a draft script. Output: a JSON patch to the draft (family choice from the top-k,
  world seeds, hero idea, scene/shot/cue edits, plate choices, a one-paragraph "concept" for the log). Validated against
  the schema and the vocabulary; invalid output is discarded. Timeout 30 s; no key → rules only.
- Local fallback model for the same patch format is optional (Phase 10 can evaluate).

### Task 6: Feedback and evaluation

- In-show feedback keys: "love this world" / "wrong vibe" / "skip scene". Stored per track and per family; the scorer
  uses them as a per-user bias (simple weights, no ML needed).
- Evaluation tool: run the art director over the 30-track test set and produce a contact sheet (one thumbnail per scene)
  plus a CSV (family, palette, hero, fit score).

## Acceptance criteria

- [ ] Every generated Bible and Script validates against the schemas; the app runs with rules only (no network).
- [ ] 30-track test set: ≥ 8 different families used; no unrelated consecutive tracks share a family; no repeated
      World DNA.
- [ ] Mood fit: the owner (and ideally 2 others) rate "the world fits the song" ≥ 4/5 on average, with no track below 2.
- [ ] Albums: all tracks of a test album share the Bible's motif/hero and families, and still differ visibly.
- [ ] LLM writer on vs off: raters prefer the LLM version in ≥ 60% of pairs (or the LLM writer is dropped).

## Pitfalls

- Free-form LLM output breaks things; it only patches a valid draft, within a closed vocabulary.
- Variety without fit is noise. Score fit first, then apply variety among the good options.
- Families need distinct Layer 2 heroes, 360° skies, and Layer 3 material/grade recipes to feel truly different;
  ensure procedural thumbnails already test distinct value keys and palettes before Studio MRQ plates exist.

## Results

(Fill in.)
