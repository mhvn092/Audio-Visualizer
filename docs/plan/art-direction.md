# Art direction (v2): craft rules + style system

v1 defined one look (black, chrome, one accent) and applied it to every song. v2 separates two things:

- **Craft** (§1): universal, non-negotiable production rules. Every frame of every style must pass them.
- **Aesthetic** (§2–4): chosen per track from a library of style families, driven by the music's mood, the cover and
  the album/playlist context. The Chrome Colossus look is now just one family ("Chrome Cathedral").

## 1. Universal craft rules (checked by the quality gate and in reviews)

1. **Deliberate value key.** Each world declares a value key: *low-key* (mostly dark, light where the eye goes) or
   *high-key* (mostly bright, shadows sparse and soft). Check against the key, not against "dark":
   - low-key: ≥ 55% of pixels below 10% luminance, true black point (≤ 2% luma) present;
   - high-key: ≥ 50% of pixels above 60% luminance, a true white point present, shadows never muddy gray;
   - both: no gray veil (luma histogram must not pile up in 20–50% unless the family declares a "mist" look).
2. **Limited palette.** Neutrals plus at most one accent, or a declared 2–3 color harmony taken from the cover (OKLab).
   No hue cycling. Palette changes happen on scene boundaries, not continuously.
3. **Light has sources.** Every bright area is explained by a light, an emissive object or the sky. Reflective
   materials always have something to reflect (light cards, HDRI, practicals).
4. **Scale cues.** Monumental worlds show something of known size (figures, doors, vehicles); intimate worlds use
   shallow depth of field and close lenses.
5. **Composition.** One focal point per shot; negative space; the hero fills ≤ 1/3 of the frame except in close-ups.
6. **Motion discipline.** Camera moves are eased and start/end on musical boundaries; handheld ≤ 5 cm; no constant
   orbit; cuts are phrase-quantized (drop cut on beat 1 is the exception that proves the rule).
7. **Reaction budget.** One musical element drives one visual channel at a time (§5). Intensity level decides how many
   channels are live. Everything else holds still.
8. **Image quality.** No banding (dither), no aliasing or shimmer on thin lines, no stutter (even frame pacing beats a
   higher average), no visible LOD pops or streaming hitches at cuts.
9. **Sync.** Visual hits within ±10 ms of the audio after calibration.
10. **Safety.** §7.

## 2. Style families

A style family is a data file in `styles/families/<id>.yaml`. It constrains what the World DNA generator may produce.
Fields:

```yaml
id: abyssal_bioluminescence
name: Abyssal Bioluminescence
value_key: low                    # low | high | mist
palette:
  neutrals: [deep teal-black, wet slate]
  accent_from_cover: true         # take the most chromatic cover cluster if it fits the hue range below
  accent_hue_range_deg: [150, 300] # cyan..violet; outside → fall back to family default
  default_accent: "#3CF2FF"
environments: [deep_trench, kelp_cathedral, sunken_city, open_abyss]
heroes: [colossal_jellyfish, leviathan_skeleton, diver_figure, cover_diorama]
materials: [translucent_sss, wet_rock, bioluminescent_emissive, pearl]
lights: { key: none, rim: soft_top_caustics, practicals: bioluminescent, beams: god_rays_from_surface }
atmosphere: { haze: dense, particles: marine_snow }
fx: [caustics, plankton_swarm, bubble_columns, ink_bloom]
camera: { lenses_mm: [24, 85], moves: [slow_drift, descent, orbit_slow], cut_rate: low, handheld: 0.0 }
motion: fluid_slow
transitions: [ink_dissolve, descent_cut, flash_cut_on_drop]
reaction: { kick: bioluminescent_pulse, hat: plankton_sparkle, vocal: hero_glow, bass: current_strength }
music_fit:                        # used by the mood→style scorer (§3)
  valence: [0.2, 0.7]; arousal: [0.2, 0.7]; organic: [0.5, 1.0]; darkness: [0.5, 1.0]
  genres: { deep house: 0.8, ambient: 0.9, progressive house: 0.6, downtempo: 0.7 }
```

Starter library (12 families + cover-native). Instead of 12 giant bespoke AAA UE5 levels, realize them via the
**3-Layer Lego Stage**:
- **Layer 1 (Spaces):** Anyma-inspired **Hero-in-the-Void** (pitch-black/minimalist void — default plate mode) plus 4–5
  parametric architectural shells and infinite AI 360° equirectangular skies.
- **Layer 2 (Heroes):** curated Fab/MetaHuman figures, `TRELLIS.2` cover-lifted 3D meshes, and animated Depth Anything V2
  cover dioramas.
- **Layer 3 (Style recipes):** data-driven material, lighting, camera, and grade parameters per family in Stage and
  offline UE5 MRQ.

| Family | Value key | Feel | Typical fit |
|---|---|---|---|
| Chrome Cathedral | low | Monumental chrome hero, halos, light cards, lasers in haze (v1 look) | Melodic techno, progressive, cinematic |
| Abyssal Bioluminescence | low | Deep sea, glowing creatures, caustics | Deep house, ambient, downtempo |
| Brutal Sun | high | Desert monoliths, hard sun, long shadows, heat haze | Minimal, afro house, hypnotic techno |
| Glass Botanica | high | Glass plants, refraction, soft daylight, dew | Organic house, chill, acoustic electronic |
| Rain City Brutalism | low | Wet concrete, neon practicals, rain, reflections | Drum & bass, hip-hop, synthwave, garage |
| Ink & Smoke | mist | Monochrome fluid sims, ink in water, paper | Ambient, neoclassical, soundtrack |
| Cosmic Architecture | low | Megastructures, nebulae, ring worlds, scale | Trance, progressive, epic |
| Foundry | low | Molten metal, sparks, machinery, heat | Hard techno, industrial, metal |
| Arctic Silence | high | Ice caves, auroras, snow, cold light | Ambient, minimal, melancholic electronic |
| Liquid Gloss | high | Saturated glossy blobs, soft studio light, toy-like | Pop, hyperpop, K-pop, dance-pop |
| Analog Memory | mist | 16 mm grain, warm interiors, window light, nostalgia | Lo-fi, indie, folk, soul |
| Ritual Geometry | low | Firelit stone, totems, sacred geometry, drums | Tribal, afro house, psytrance, world |
| **Cover-native** | from cover | The cover becomes the world: depth diorama, extended/outpainted, 3D-lifted subjects | Always available; strong default when the cover is iconic |

Families are added over time (Phase 8 can propose new ones from clustering rejected/low-fit tracks; the owner approves).

## 3. Mood → style mapping

Inputs: `MoodVector` (+ per-section `MoodCurve`), genre/style probabilities, `CoverProfile`, the album/playlist Show
Bible, and history (recently used families/worlds).

1. **Score** every family: weighted distance between the track's MoodVector and the family's `music_fit` ranges, plus
   genre affinity, plus cover affinity (similarity between cover subjects/setting/materials/era and the family's
   environments/materials, via text embeddings), minus a repetition penalty.
2. **Cover override:** if the cover is strongly figurative and iconic (subjects detected with high confidence, low text
   ratio), boost Cover-native or let the cover's subject become the hero inside the chosen family
   ("the marble statue on the cover becomes the Chrome Cathedral's hero").
3. **Album coherence:** within an album or a curated playlist, the Show Bible fixes 1–3 families and a recurring hero or
   motif; tracks vary the world (location, time of day, palette accent, hero state) instead of jumping families.
4. **Variety:** across unrelated consecutive tracks, never the same family twice in a row; never the same World DNA
   twice in the history window (20 tracks) unless it is a replay of the same song (replays reuse their show).
5. **Section mapping:** the MoodCurve chooses world variants per section (e.g. breakdown moves to an intimate location
   of the same world; drop 2 escalates scale or palette).
6. The LLM art director (Phase 5) may propose, but its choice must come from the scored top-k and pass validation.

## 4. Choreography playbook (intent per section, realized per family)

| Section | Intent | Generic realization (families adapt it) |
|---|---|---|
| Intro | Establish the world and its scale | One slow establishing move; low light rising; the hero unrevealed or silhouetted |
| Build | Tension | Shots get closer and shorter; light converges; color drains toward white or toward the accent; FX gather; **last half bar: blackout or breath** |
| Drop | Release | Hard cut (or flash cut) on beat 1 to the widest/most spectacular view; hero "awakens"; full reaction budget; cut every 4 or 8 bars; signature 4K plate if one exists |
| Breakdown / verse | Intimacy | Slow, close, shallow DOF; warmer or quieter variant of the world; emissive/hero follows the melody or vocal |
| Build 2 / chorus | Return, faster | As build, escalated |
| Drop 2 / final chorus | Bigger than drop 1 | Escalate scale, palette, hero state (re-form, transform, reveal a second location) |
| Outro | Resolve | Pull back, fade into atmosphere; hand off to the next track's world (Phase 6 transitions) |

Songs that are not built on builds and drops (ballads, folk, rap verses) use verse/chorus intents: verses intimate,
choruses wider, bridge = new location, final chorus = biggest moment.

## 5. Reaction budget

One musical element → one visual channel at a time. Families choose the mapping; defaults:

| Element | Default channel | Examples by family |
|---|---|---|
| Kick | Key light pulse | bioluminescent pulse; sun flare flicker; spark burst |
| Snare / clap | Strobe (rate-limited) | lightning in rain; flash of molten light |
| Hats | Lasers / particle sparkle | plankton sparkle; rain streak brightness |
| Melody / vocal | Hero emissive / hero motion | glow, breathing, head turn |
| Bass | Haze density / camera weight | current strength; heat haze |

With stems (Phase 4) the channels bind to true drum/bass/vocal stems instead of frequency bands.

## 6. Relightable Plates + Live Stage Compositing

- **Relightable G-Buffer Plates (Offline UE5 / Blender):** `1080p/1440p → 4K` TSR/DLSS upscaled plates (defaulting to
  clean **Hero-in-the-Void** silhouettes or 3-Layer Lego shots) carrying RGB + half-res Depth + World Normals and a
  canonical beat map. Lighting inside the plate stays restrained and un-bloomed so it never fights the live rig.
- **Live Stage (Go WebGPU):** composites native-4K lasers, froxel haze, 131k particles, dynamic normal-buffer kick/rim
  relighting, and physical lens optics (anamorphic bloom, halation, grain, family LUT) over the plate on every frame,
  and fills between-plate sections in Procedural Mode.
- **Beat-warped continuity:** canonical plates scrub to `MusicTime` so drops hit Beat 1 even on streamed tracks;
  handoffs between plate and procedural Stage match camera FOV/exposure and cut on Beat 1 or a clean flash/blackout.

## 7. Safety (non-negotiable)

- Never more than **3 flashes in any 1 s window** (target 2); one limiter stage at the output of every backend and of
  room lights.
- A global strobe-off switch; default off when the OS reduced-motion setting is enabled.
- Pre-rendered plates are scanned for flash frequency at render time; plates that violate the limit are rejected by the
  quality gate (or the director dims them through the limiter).
- Warn users that the show contains flashing lights.

## 8. Amateur tells (review checklist)

- [ ] Every song looks the same (same world, same hero, same palette)
- [ ] Style ignores the music (dark industrial world for a happy pop song) or ignores the cover entirely
- [ ] Gray veil (too much bloom/haze) or muddy high-key (gray instead of white)
- [ ] Banding in gradients
- [ ] Rainbow hue cycling; palette drifting continuously
- [ ] Everything pulsing on every beat
- [ ] Constant orbit camera with no cuts; cuts off the phrase
- [ ] Aliasing/shimmer on thin lines
- [ ] Stutter, LOD pops, streaming hitches at cuts
- [ ] Reflective materials with nothing to reflect
- [ ] Visible seams between pre-rendered plates and live rendering
- [ ] Visual hits late relative to the audio
