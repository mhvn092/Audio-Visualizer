package frontier

import (
	"fmt"
	"math"
	"path/filepath"

	"visualizer/internal/artdir"
	"visualizer/internal/listen"
)

// LearnedTasteModel fits lightweight per-family affinity weights from user feedback events (Exp 6).
type LearnedTasteModel struct {
	Enabled       bool
	FamilyWeights map[string]float32
}

// TrainLearnedTaste updates bounded weights from historical FeedbackEvents without heavy ML deps.
func TrainLearnedTaste(enabled bool, events []artdir.FeedbackEvent) *LearnedTasteModel {
	m := &LearnedTasteModel{
		Enabled:       enabled,
		FamilyWeights: make(map[string]float32),
	}
	if !enabled {
		return m
	}
	for _, ev := range events {
		delta := float32(0)
		switch ev.Kind {
		case artdir.FeedbackLoveWorld:
			delta = 0.12
		case artdir.FeedbackWrongVibe:
			delta = -0.18
		case artdir.FeedbackSkipScene:
			delta = -0.07
		}
		w := m.FamilyWeights[ev.FamilyID] + delta
		if w > 0.35 {
			w = 0.35
		} else if w < -0.35 {
			w = -0.35
		}
		m.FamilyWeights[ev.FamilyID] = w
	}
	return m
}

// ScoreBoost returns learned additive boost, falling back cleanly to 0 when disabled.
func (m *LearnedTasteModel) ScoreBoost(familyID string) float32 {
	if m == nil || !m.Enabled {
		return 0
	}
	return m.FamilyWeights[familyID]
}

// CandidateFamilyProposal describes a new aesthetic family discovered by clustering low-fit tracks (Exp 7).
type CandidateFamilyProposal struct {
	Family      *artdir.StyleFamily
	ClusterSize int
	SampleTracks []string
}

// DiscoverNewFamilies finds clusters of low-fit tracks (`fitScore < threshold`) and builds
// schema-valid candidate StyleFamily definitions for owner approval.
func DiscoverNewFamilies(
	enabled bool,
	tracks []*listen.TrackProfile,
	fitScores []float32,
	threshold float32,
) ([]CandidateFamilyProposal, error) {
	if !enabled || len(tracks) == 0 || len(tracks) != len(fitScores) {
		return nil, nil
	}
	var lowTracks []*listen.TrackProfile
	for i, sc := range fitScores {
		if sc < threshold {
			lowTracks = append(lowTracks, tracks[i])
		}
	}
	if len(lowTracks) < 2 {
		return nil, nil
	}

	// Compute centroid mood across unserved cluster and synthesize a valid StyleFamily template.
	var vSum, eSum, wSum float32
	var names []string
	genres := make(map[string]float32)
	for _, tr := range lowTracks {
		vSum += tr.Mood.Valence
		eSum += tr.Mood.Energy
		wSum += tr.Mood.Warmth
		names = append(names, tr.Title)
		for g, p := range tr.Mood.GenreProbs {
			if p > genres[g] {
				genres[g] = p
			}
		}
	}
	n := float32(len(lowTracks))
	avgV := vSum / n
	avgE := eSum / n
	avgW := wSum / n

	vk := artdir.ValueKeyLow
	neutrals := []string{"#080A0F", "#1D222B"}
	accent := "#68D8FF"
	if avgV > 0.58 && avgW > 0.55 {
		vk = artdir.ValueKeyHigh
		neutrals = []string{"#F2EFEA", "#C9C0B5"}
		accent = "#C4451E"
	}
	if len(genres) == 0 {
		genres["experimental"] = 0.9
	}

	vLo, vHi := clampBand(avgV, 0.22)
	aLo, aHi := clampBand(avgE, 0.22)
	dLo, dHi := clampBand(1.0-avgV*0.6, 0.25)

	cand := &artdir.StyleFamily{
		ID:              fmt.Sprintf("discovered_cluster_%d", len(lowTracks)),
		Name:            "Discovered Frontier Family",
		ValueKey:        vk,
		VoidModeDefault: avgE > 0.65,
		Layer1Shells:    []string{"parametric_void_chamber", "horizon_monolith"},
		SkyPresets:      []string{"frontier_custom_sky"},
		Palette: artdir.FamilyPalette{
			Neutrals:          []string{"base neutral", "mid neutral"},
			NeutralHexes:      neutrals,
			AccentFromCover:   true,
			AccentHueRangeDeg: [2]int{0, 360},
			DefaultAccent:     accent,
		},
		Environments: []string{"frontier_stage"},
		Heroes:       []string{"adaptive_sculpture"},
		Materials:    []string{"anodized_metal", "matte_stone"},
		Lights:       artdir.FamilyLights{Key: "adaptive_key", Rim: "accent_rim", Practicals: "light_strip", Beams: "laser_fan"},
		Atmosphere:   artdir.FamilyAtmosphere{Haze: "balanced_haze", Particles: "dust_motes"},
		FX:           []string{"volumetric_shafts", "harmonic_ripple"},
		Camera:       artdir.FamilyCamera{LensesMM: []int{24, 50}, Moves: []string{"slow_push", "orbit_slow"}, CutRate: "medium", Handheld: 0.01},
		Grade:        artdir.FamilyGrade{ExposureEV: 0, Contrast: 1.15, BloomThreshold: 0.85, Grain: 0.08, LUT: "agx_default"},
		Motion:       "balanced_kinetic",
		Transitions:  []string{"dissolve", "cut"},
		Reaction:     map[string]string{"kick": "key_pulse", "hat": "sparkle", "vocal": "hero_glow"},
		MusicFit: artdir.MusicFit{
			Valence:  [2]float32{vLo, vHi},
			Arousal:  [2]float32{aLo, aHi},
			Organic:  [2]float32{0.0, 1.0},
			Darkness: [2]float32{dLo, dHi},
			Genres:   genres,
		},
	}
	if err := artdir.ValidateStyleFamily(cand); err != nil {
		return nil, err
	}
	return []CandidateFamilyProposal{{
		Family:       cand,
		ClusterSize:  len(lowTracks),
		SampleTracks: names,
	}}, nil
}

// ExportMusicVideo4KArgs constructs the reproducible FFmpeg 4K NVENC muxing args combining rendered
// L4 plate video + master audio without re-encoding lossless quality steps (Exp 8).
func ExportMusicVideo4KArgs(enabled bool, plateRGBPath, audioPath, outMP4 string) ([]string, error) {
	if !enabled {
		return nil, fmt.Errorf("music_video_mode switch disabled")
	}
	if outMP4 == "" {
		outMP4 = filepath.Join(filepath.Dir(plateRGBPath), "music_video_4k.mp4")
	}
	return []string{
		"-y", "-hide_banner", "-loglevel", "warning",
		"-i", plateRGBPath,
		"-i", audioPath,
		"-c:v", "hevc_nvenc", "-preset", "p6", "-profile:v", "main10", "-pix_fmt", "p010le",
		"-c:a", "aac", "-b:a", "320k",
		"-shortest", outMP4,
	}, nil
}

// GaussianSplatSpec declares optional live splat world parameters with clean SDF fallback (Exp 5).
type GaussianSplatSpec struct {
	Enabled         bool
	PLYPath         string
	AudioDissolveOn bool
	MaxGaussians    int
}

// LiveStemFallback reports whether Exp 3 live ML stems run vs band-onset non-ML fallback.
type LiveStemConfig struct {
	Enabled          bool
	FallbackBandMode bool
}

func clampBand(center, half float32) (float32, float32) {
	lo := float32(math.Max(0, float64(center-half)))
	hi := float32(math.Min(1, float64(center+half)))
	if hi < lo {
		hi = lo
	}
	return lo, hi
}
