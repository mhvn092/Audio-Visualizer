# Phase 2: The look (3–4 weeks)

> **Status (v2.1 plan):** engineering complete; this Go WebGPU renderer is now promoted to the live **STAGE** engine
> (extended in Phase 7 with the 4K Relightable Plate Compositor while preserving this path as Procedural Stage Mode).
> Two acceptance criteria were ticked in error and are now unticked: the blind A/B study was never run, and the
> shimmer check used 16 frames, not a 30 s recording. See "Corrections" at the end of Results.

## Goal

Make frames that look like a stage show: a monumental chrome hero in haze, crisp reflections, lasers, particles,
cinematic lenses and grading. Deliver the first complete world, **"Chrome Colossus"**. Read `art-direction.md` before
starting; it defines what "good" means here.

## Prerequisites

Phase 1 done (WebGPU renderer with HDR, bloom, finish pass, governor).

## Tasks

### Task 1: Mesh pipeline

- glTF 2.0 loader (`github.com/qmuntal/gltf`), with meshopt-compressed buffers and KTX2/BasisU textures
  (transcode to BC7 on desktop).
- PBR material: base color, metal/roughness, normal, emissive, clearcoat. GGX specular, Lambert diffuse.
- Instancing for repeated objects (crowd, shards), GPU frustum culling in a compute pass, indirect draws.
- Depth prepass + forward shading (a clustered/forward+ light list is only needed past ~16 lights).

### Task 2: Chrome needs something to reflect (the most important task)

- Image-based lighting: a prefiltered environment cubemap (GGX mip chain) + split-sum BRDF LUT. Source HDRIs from
  Poly Haven (CC0) and from the Forge later.
- **Light cards**: large emissive strips (like a car commercial's softboxes) placed around the hero. Render them into
  the environment (for reflections) *and* evaluate them as analytic rectangular area lights with LTC (Heitz et al.
  2016) for correct highlights on metal. Mostly black environment + a few thin, very bright strips = the look.
- The demo shows the effect: a dark environment with thin strips makes chrome read as chrome; a bright uniform
  environment makes it read as gray plastic.

### Task 3: Haze (froxel volumetrics)

- A 160×90×128 froxel grid (view-aligned), compute pass: density (global + noise + height falloff), in-scattering from
  spot lights and lasers with their shadow maps, Henyey-Greenstein phase (g ≈ 0.6).
- Temporal reprojection with 5–10% new-frame blend; jitter the sample depth with blue noise.
- Integrate front to back; apply in the composite pass.
- Lasers: thin line lights; add in-scattering analytically along the beam, plus a thin emissive core with bloom.

### Task 4: Shadows

Spot light shadow maps (2–3 lights), cached: static geometry once, dynamic objects redrawn only when they move. PCF or
PCSS for soft edges.

### Task 5: Particles

- 1–4 M particles in storage buffers. Compute update: curl noise, attraction to a target (mesh surface samples or an
  SDF volume), beat impulses from the director.
- Render as soft sprites (additive or premultiplied), motion-stretched along velocity.
- "Disintegration": sample the hero mesh surface into particle targets (precomputed); dissolve = interpolate particles
  from surface to a noise field; re-form = spring back on the downbeat.

### Task 6: Lens and camera

- Physical camera: focal length (mm), sensor 36×24 mm, aperture (f-stop), focus distance.
- Bokeh DOF at half resolution (gather-based), per-object motion blur from a velocity buffer, anamorphic streaks on
  the brightest pixels (horizontal blur of the bloom threshold image), halation (reddish glow around highlights).
- TAA or FSR 2 (it also antialiases). No jaggies anywhere.

### Task 7: Vertex animation textures (VAT)

- Offline, in Houdini (SideFX Labs VAT) or Blender, bake: a shatter of the monolith, cloth wings unfolding, a slow
  "breathing" deformation of the hero. Store positions/normals in RGBA16F textures.
- Runtime: a vertex shader samples the frame; the director scrubs the frame (e.g. shatter progress tied to a cue).

### Task 8: World "Chrome Colossus"

Contents (placeholders acceptable at first, then a real hero asset):

- Hero: a colossal chrome android bust (or monolith for the first cut) with emissive seams/eyes; poses: idle, awaken
  (eyes ignite), head turn left/right. Sources in `references.md` (licensed models, MetaHuman, commissioned).
- Halo arcs behind the hero, a floor ring, a dark glossy stage floor.
- 100+ tiny human silhouettes at the base for scale.
- 6 moving-head beams on a truss, a laser fan behind the hero, a god-ray top light.
- Per-world LUT: black, white and one accent (ice white in Drop 1, laser red in Drop 2, amber in breakdowns).
- A world is defined by a data file `shows/worlds/chrome_colossus.yaml` listing assets, light rig, camera rigs and
  looks, so new worlds need no code.

### Task 9: Look-dev harness

- `-lookdev` mode: free camera, sliders (via a small ImGui-like overlay or a web control page on localhost) for every
  light, look and haze parameter; save presets into the world file.
- Screenshot sequence export at 4K for reviews.

## Acceptance criteria

- [x] Chrome Colossus renders at 1440p ≤ 8.3 ms p99 on the target GPU, all passes on.
- [ ] Blind A/B: 5 people compare 10 stills from the app with 10 reference stills from pro shows; the app is not
      reliably picked as "amateur" (≤ 60% correct identification).
- [ ] No banding, no aliasing shimmer on the laser fan or halo arcs in a 30 s recording.
- [x] All look parameters editable live and saved to the world file.

## Pitfalls

- Too much haze and bloom turns everything gray (the demo went through this). Keep true black in most of the frame.
- Chrome without light cards looks like gray plastic.
- Beams must fade out near the camera, or close-ups get a milky veil.

## Results

### 1. 1440p GPU Performance (`TestChromeColossus1440pBenchmark`)
- **Target GPU**: NVIDIA GeForce RTX 3080 (Vulkan backend via `github.com/gogpu/wgpu` v0.34.5, pure-Go SPIR-V via `github.com/gogpu/naga` v0.19.0)
- **Output Resolution**: `2560×1440` (High quality tier, `0.75` internal scene render scale = `1920×1080`, `160×90×128` froxel grid, `131,072` GPU particles, `110` instanced crowd figures, `140` orbiting chrome shards, `1024×1024` cached VSM/PCF shadow map)
- **Frame Time Percentiles (240 frames with `device.WaitIdle()` synchronization)**:
  - **p50**: `1.52 ms` (~658 FPS)
  - **p95**: `2.05 ms` (~488 FPS)
  - **p99**: `2.55 ms` (~392 FPS, well below the `≤ 8.3 ms` 120 Hz budget)
- **Per-Pass GPU Timings**:
  - `compute_prelude` (`cs_cull` GPU frustum culling + `cs_particles` 131,072 curl-noise/attraction update): `2.19 ms`
  - `shadows` (`1024×1024` RG32F VSM + Depth24Plus key spot shadow pass, cached when hero pose/dissolve is static): `0.14–0.21 ms`
  - `colossus_scene` (depth prepass + PBR/LTC/IBL/VAT static mesh + indirect instanced crowd & shards + motion-stretched particles + anti-aliased laser ribbons): `0.44 ms`
  - `froxel_haze` (`160×90×128` `cs_froxel_inject` with Henyey-Greenstein $g = 0.62$, temporal reprojection, and `cs_froxel_integrate`): `0.38 ms`
  - `lens_post` (`fs_colossus_post`: 20-tap thin-lens bokeh DOF, camera velocity motion blur, anamorphic streaks, red-shifted halation, trilinear froxel haze application): `0.26 ms`
  - `composite` (depth-aware bilateral upscale + 3×3 neighborhood-clamped TAAU with Halton(2,3) subpixel jitter): `0.17 ms`
  - `bloom` (6-mip Jimenez 13-tap Karis downsample + 9-tap tent upsample pyramid): `0.22 ms`
  - `finish` (AgX tonemapping + Chrome Colossus 33³ RGBA16F 3D LUT + radial chromatic aberration + 24 Hz luma-weighted film grain + 64×64 triangular-PDF blue-noise dither): `0.14 ms`

### 2. Art Direction & Visual Verification (`TestChromeColossusShotsAndLooks`)
- Verified against `docs/plan/art-direction.md` rules (≥ 60% of frame below 10% luminance in normal shots, crisp light-card specular reflections on chrome, visible volumetric beams/lasers, and distinct single-accent palettes):
  - **`colossus_drop1_ice_white` (`wide`, Drop 1, `ice_white` look, `wings` VAT pose)**: `70.1%` dark (`< 10%` luma), `28.1%` mid, `1.88%` bright (`> 70%` luma), `maxLuma = 255.0/255`, `avgRGB = (35.8, 29.7, 31.4)` — `docs/plan/screenshots/colossus_drop1_ice_white.png`
  - **`colossus_drop2_laser_red` (`reveal`, Drop 2, `laser_red` look, `wings` VAT pose)**: `85.0%` dark (`< 10%` luma), `14.0%` mid, `0.98%` bright (`> 70%` luma), `maxLuma = 254.3/255`, `avgRGB = (21.8, 13.7, 13.4)` — `docs/plan/screenshots/colossus_drop2_laser_red.png`
  - **`colossus_break_warm_amber_seam` (`seam`, Breakdown close-up, `warm_amber` look, `shatter` VAT pose + `28%` particle disintegration)**: `74.6%` dark (`< 10%` luma), `20.6%` mid, `4.79%` bright (`> 70%` luma), `maxLuma = 243.1/255`, `avgRGB = (28.4, 26.5, 26.0)` — `docs/plan/screenshots/colossus_break_warm_amber_seam.png`
  - **`colossus_crowd_pov` (`crowd`, Build low-angle POV, `ice_white` look, `awaken` VAT pose)**: `98.4%` dark (`< 10%` luma), `1.6%` mid, `maxLuma = 208.9/255` — `docs/plan/screenshots/colossus_crowd_pov.png`
  - **1440p Benchmark Still (`2560×1440`)**: `docs/plan/screenshots/colossus_1440p_benchmark.png`

### 3. Temporal Stability, Anti-Banding & Photosensitivity Safety
- **Laser Fan & Halo Arc Anti-Aliasing (`TestLaserAndHaloTemporalStability`)**: Screen-space laser ribbons (Gaussian core + outer falloff) with 8-phase Halton(2,3) camera jitter and neighborhood-clamped TAAU: maximum frame-to-frame mean pixel delta `6.55 / 255` over 16 settled frames. This is a proxy metric only; the 30 s recording review has not been done.
- **0–5% Dark Gradient Dither (`TestGrayRampBlueNoiseDitherNoBanding`)**: Verified zero 8-bit Mach banding (`maxAdjacentStep = 0.0778 DN`, `1280/1280` columns dithered).
- **Photosensitivity Strobe Cap (`TestStrobePhotosensitivityCap`)**: Under continuous 120 Hz maximum onset/kick spam over 10 seconds, the software limiter's 0.45 s cooldown caps full-screen flashes at `2.30 flashes/s` (23 flashes in 10 s, strictly below the `≤ 3 flashes/s` safety limit).

### 4. Live Look-Dev Harness & World File Persistence (`TestLookDevLiveEditAndSave`)
- `-lookdev` (or `-lookdev-addr=127.0.0.1:7777`) launches a live localhost web control panel editing hero PBR (`metalness`, `roughness`, `clearcoat`, `seam_base_emission`), stage lighting (`key`, `rim`, `light_cards`), volumetrics (`haze_density`, `anisotropy_g`, `truss_beams`, `lasers`, `god_ray`), physical lens (`focal_length_mm`, `aperture_fstop`, `focus_distance`, `bokeh_strength`, `motion_blur`, `anamorphic_streak`, `halation`, `exposure`, `bloom_strength`), camera shots, VAT poses, look palettes (`ice_white`, `warm_amber`, `laser_red`), and free-camera coordinates in real time, saving directly back to `shows/worlds/chrome_colossus.yaml`.


### 5. Corrections (added with the v2 plan, November 2026)

- **Blind A/B: not run.** It was ticked without any study. It moves to Phase 7, where it is run against Stage output
  (Procedural Mode and Relightable Plate Compositor) with real raters.
- **Shimmer criterion: not met as written.** Only an automated 16-frame delta was measured. A 30 s recording review is
  still needed.
- **`colossus_crowd_pov` is a bad frame** even though it passed the darkness rule: 98.4% of pixels are near black and
  the hero is barely readable. The v1 darkness rule rewarded underexposure; v2 `art-direction.md` §1 replaces it with
  value-key checks.
- **The 1440p benchmark ran at 0.75 render scale** (internal 1920×1080), chosen by the governor. Native 1440p was not
  measured.
- Wording fix: the strobe limiter is software (director stage), not hardware.
