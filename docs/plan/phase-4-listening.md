# Phase 4: Listening (3 weeks)

## Goal

Understand every track before (or while) it plays: structure, timing, energy, stems, mood, genre, and what its cover
shows, plus knowing what is coming next in the queue. Output: a `TrackProfile` per track in the Vault.

## Prerequisites

Phase 3 Spike D (models chosen and measured). Phase 0 EAR (live clock).

## Tasks

### Task 1: Audio sources and queue awareness (`internal/source`)

- **Own player** for local files (FLAC, MP3, OGG, WAV, M4A): album/playlist/folder playback with WASAPI output. Gives
  sample-accurate position, so the clock is exact. Library scan with tags (artist, album, title, track number, embedded
  cover). M3U/M3U8 playlist import.
- **External player matched to a file:** GSMTC "now playing" (title/artist/album/position) is matched against the
  library; if found, the track is treated as known audio and aligned by the GSMTC position plus onset cross-correlation.
- **Streamed:** loopback capture (existing). Queue identity from:
  - Spotify Web API `GET /v1/me/player/queue` (optional OAuth, Premium; user's own client ID), polled every 10 s;
  - otherwise only the current track (GSMTC). The album of the current track is a useful guess for "next".
- `QueueProvider` publishes the next N tracks (identity + cover URL + duration + known/streamed flag).

### Task 2: Offline deep analysis for known audio (`sidecars/ml`, `internal/listen`)

The Go side sends a file path; the sidecar returns JSON. Run as soon as a track enters the queue horizon.

- Beats and downbeats (Beat This!), tempo map (tempo changes allowed).
- Sections with labels and boundaries (All-In-One), then mapped to show sections: intro, build, drop, break, outro for
  electronic music; verse, chorus, bridge for song-form music (decide by detected genre + section repetition).
- Stems (HTDemucs): per-bar energy envelopes for drums, bass, vocals, other; vocal activity regions.
- Moments: drops (energy + bass return after a build/gap), risers (rising centroid/flatness), impacts, vocal hooks
  (repeated vocal phrases), silences, key changes.
- Key/mode, loudness curve, density curve.
- Mood and genre: valence, arousal (Essentia regressors and/or CLAP prompts), mood tags, Discogs-style genre
  probabilities; per section (MoodCurve), not just per track.
- Optional lyrics themes: Whisper on the vocal stem → a few theme words (never shown; art director input only).

### Task 3: Live understanding for streams + Song Memory upgrade

- First play: existing EAR clock + live section classifier (from v1 Phase 3 rules: build/drop/break detection,
  drop forecast `DropIn[1,2,4 bars]`). Rolling 20–30 s mood estimate (CLAP embedding via ONNX on CPU/NPU) refines the
  MoodVector as the song plays.
- During the first play, keep analysis results in memory (onset envelope, beat times, section boundaries, per-bar
  features; never the audio). After the play, build a full TrackProfile (`Source = StreamedWithMemory`).
- Replay alignment: media position for coarse alignment, cross-correlate live onsets with the stored envelope over ±2 s
  to < 10 ms. From then on, the track behaves like known audio.

### Task 4: Cover and context understanding (`internal/context`)

- Cover at the best available resolution: embedded art, Cover Art Archive (MusicBrainz), iTunes search, Spotify image
  URL; ≥ 1000 px when possible. Fallback: artist image or generated abstract cover.
- Palette in OKLab (k-means, sorted by area and chroma); accent candidate = most chromatic cluster.
- Vision model → structured `CoverProfile` JSON: subjects, setting, materials, era/graphic style, mood words, text
  present, and 3–5 concrete "world seeds". Local VLM by default; Claude vision when a key is configured (better).
  Validate against a JSON schema.
- Image embedding (SigLIP/CLIP) for similarity search across covers and style families.
- Metadata tags: MusicBrainz genres/tags, Last.fm/Discogs styles when available; album grouping (same album id or
  same artist + album title) for Show Bibles.

### Task 5: MoodVector fusion

- Combine audio mood (valence, arousal, tags), genre probabilities, stem balance (organic instruments vs synths),
  dynamics (tension from build density, darkness from mode/timbre), cover mood words, and lyric themes into the
  `MoodVector` (see `01-architecture.md`). Weights in a data file; tune on the test set.
- Per-section MoodCurve from section-level features.

### Task 6: Test set and tooling

- 30 tracks across genres (techno, house, trance, D&B, hip-hop, pop, indie, ambient, classical/soundtrack, metal,
  lo-fi, afro house), at least 3 full albums. Hand-label beats on a subset, section boundaries, and a mood rating
  (valence/arousal 1–5) by the owner.
- `cmd/analyze` (exists) extended to print and plot a TrackProfile (energy curve, sections, moments).

## Acceptance criteria

- [ ] Known audio: beat F-measure ≥ 0.9 and downbeat ≥ 0.8 on the labeled subset; section boundaries within ±1 bar for
      ≥ 80% of labeled boundaries; drops detected with ≥ 90% recall on electronic tracks.
- [ ] Full analysis time ≤ 25% of track duration on this PC (from `hardware-profile.md`).
- [ ] Mood agreement: Spearman correlation ≥ 0.6 between estimated and owner-rated valence and arousal over 30 tracks.
- [ ] CoverProfile judged "accurate" by the owner for ≥ 25/30 covers.
- [ ] Queue: with a local album or a Spotify queue, profiles for the next 3 tracks exist before they start.
- [ ] Streamed track replay aligns to Song Memory within 10 ms.

## Pitfalls

- Section labels from models are generic; map them with genre context, do not trust "chorus" on a techno track.
- Mood models are trained on western pop datasets; expect noise. Fusion with cover and genre makes it robust.
- Don't block the queue on cloud calls; local first, cloud improves later.

## Results

Implemented Phase 4 foundation packages, optional CUDA ML sidecar, and extended `cmd/analyze` CLI on branch `phase-4-listening`:

- **`internal/context`** (`oklab.go`, `cover.go`, `tags.go`, `context_test.go`):
  - Exact sRGB ↔ Linear RGB ↔ OKLab conversion, deterministic k-means 6-cluster palette + chroma-weighted accent selection, mean luma, contrast, warmth, edge density, cover embedding, rule-based offline semantics + optional local VLM/Claude Vision hook (`COLOSSUS_VLM_URL` / `ANTHROPIC_API_KEY`), local/embedded/AssetsDir/optional cloud `CoverResolver`, canonical `NormalizeTrackKey` / `NormalizeAlbumKey` / `NormalizeTags`, and optional MusicBrainz XML tag client.
  - Verified with `go test -v ./internal/context/...` -> 4/4 tests PASS (`TestOKLabRoundTrip`, `TestExtractOKLabPaletteAndAccent`, `TestAnalyzeRealCoversInAssets`, `TestNormalizeKeysAndTags`, including real covers in `assets/`).
- **`internal/source`** (`types.go`, `tags_parse.go`, `library.go`, `spotify.go`, `source_test.go`):
  - Pure-Go metadata + embedded artwork parser across WAV, FLAC (Vorbis comments + `METADATA_BLOCK_PICTURE`), MP3 (ID3v2.3/2.4 frames + `APIC`), OGG Vorbis, and M4A/MP4 (`ilst` + `covr`).
  - Recursive library scanner + album grouping + GSMTC (`ear.MediaSnapshot`) key matching, M3U/M3U8 parser, `LocalQueueProvider`, `SpotifyQueueProvider` (`/v1/me/player/queue` 5s polling + `OfflineQueueFallback`).
  - Verified with `go test -v ./internal/source/...` -> 2/2 tests PASS.
- **`internal/listen`** (`types.go`, `mood.go`, `memory.go`, `sidecar.go`, `store.go`, `listen_test.go`):
  - `TrackProfile`, multi-axis `MoodVector` (valence, energy, tension, warmth, intimacy, euphoria, scale), `MoodCurve`, cover/genre/audio fusion (`FuseMood`), `SpearmanCorrelation`, `LiveMemoryRecorder` & `AlignReplay` (<10 ms Song Memory replay sync via compact 50 Hz onset correlation without storing raw audio), `SidecarClient`, pure-Go `AnalyzeWAVOffline` fallback, and atomic JSON `ProfileStore`.
  - Verified with `go test -v ./internal/listen/...` -> 4/4 tests PASS (`TestMoodFusionClampingAndSpearman`, `TestSongMemoryRecordAndSub10msReplayAlignment`, `TestOfflineWAVBuildProfileAndStoreRoundTrip`, `TestSidecarHTTPClient`).
- **`sidecars/ml`** (`server.py`, `README.md`):
  - Localhost HTTP/JSON server (`127.0.0.1:8765`) wired to pre-cached CUDA weights (`E:\torch-cache`) for `Beat This!`, `HTDemucs` (condensed 5 Hz 4-stem envelopes), `librosa` (Krumhansl-Schmuckler key/mode, sections, moments, 50 Hz onset envelope), and `MiDaS DPT_SwinV2_T_256` cover depth contrast/bounds.
  - Live-verified against `assets/album_Sigur_R_s_g_tis_Byrjun.jpg` and `spikes/spike-d-ml/out/test_track_4min.wav` (240s track):
    - `POST /cover`: `27940 ms` cold load + CUDA inference (`model_used=midas_swinv2_tiny_256`, `depth_contrast=0.6187`, `foreground_pct=0.2409`).
    - `POST /analyze`: `65500 ms` cold load + CUDA inference (`bpm=130.43`, `beats=513`, `key=A minor`, `sections=9`, `moments=4`, `stems_drums=1200`, `onsets=12001`, `models=beat_this,librosa_structure_key,htdemucs`).
- **`cmd/analyze`** (`main.go`, `main_test.go`):
  - Extended CLI preserving `.frec` and `.beats.csv` export while also generating full `TrackProfile` JSON (`-out-json`, default `<track>.profile.json`), cover analysis (`-cover` or auto-resolve), optional Python sidecar enrichment (`-sidecar`), and structured console summary.
  - Verified with `go test -v ./cmd/analyze/...` (PASS) and full suite `go test ./internal/context/... ./internal/source/... ./internal/listen/... ./internal/ear/... ./internal/replay/... ./cmd/... && go build ./...` (PASS).

### Acceptance status notes
- Programmatic unit/integration verification, offline Song Memory <10 ms alignment, local/Spotify queue lookahead logic, and live CUDA sidecar inference all verified.
- Checkboxes above requiring the owner's 30-track hand-labeled music corpus, human beat/boundary labels, and human 1–5 valence/arousal & cover-accuracy ratings remain unchecked until that evaluation run.
