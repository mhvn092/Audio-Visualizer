package artdir

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"

	vctx "visualizer/internal/context"
	"visualizer/internal/listen"
)

// VariantRole identifies a world variant within a single track.
type VariantRole string

const (
	VariantMain      VariantRole = "main"
	VariantIntimate  VariantRole = "intimate"
	VariantEscalated VariantRole = "escalated"
	VariantIntro     VariantRole = "intro"
)

// HeroSpec defines the focal Layer 2 hero, supporting cover subject promotion to 3D mesh (Phase 8).
type HeroSpec struct {
	Archetype         string   `json:"archetype"`
	Source            string   `json:"source"` // "family_archetype" | "cover_subject"
	CoverSubject      string   `json:"cover_subject,omitempty"`
	GeneratedPrompt   string   `json:"generated_prompt,omitempty"`
	FallbackArchetype string   `json:"fallback_archetype"`
	ScaleMeters       float32  `json:"scale_meters"`
	Materials         []string `json:"materials"`
}

// WorldPalette defines the track/variant's limited palette in OKLab and sRGB hex.
type WorldPalette struct {
	ValueKey   ValueKey `json:"value_key"`
	Neutrals   []string `json:"neutrals"` // #RRGGBB
	AccentHex  string   `json:"accent_hex"`
	AccentOK   vctx.OKLab `json:"accent_oklab"`
	ContrastOK float32  `json:"contrast_ratio_luma"`
	FromCover  bool     `json:"from_cover"`
}

// WorldCamera configures camera behavior inside a WorldDNA.
type WorldCamera struct {
	LensesMM    []int   `json:"lenses_mm"`
	BaseLensMM  int     `json:"base_lens_mm"`
	Moves       []string `json:"moves"`
	CutRate     string  `json:"cut_rate"`
	HandheldM   float32 `json:"handheld_m"`
	DOFAperture float32 `json:"dof_aperture"`
}

// WorldAtmosphere configures Stage haze, sky preset, and Layer 3 light/post look.
type WorldAtmosphere struct {
	SkyPreset   string      `json:"sky_preset"`
	HazePreset  string      `json:"haze_preset"`
	HazeDensity float32     `json:"haze_density"`
	Particles   string      `json:"particles"`
	ParticleAmt float32     `json:"particle_density"`
	Lights      FamilyLights `json:"lights"`
	BeamCount   int         `json:"beam_count"`
	Grade       FamilyGrade `json:"grade"`
}

// WorldDNA is the deterministic, validated world specification produced for one track/variant.
type WorldDNA struct {
	DNAHash     string          `json:"dna_hash"`
	FamilyID    string          `json:"family_id"`
	Variant     VariantRole     `json:"variant"`
	Seed        uint64          `json:"seed"`
	TrackKey    string          `json:"track_key"`
	VoidMode    bool            `json:"void_mode"`
	Layer1Shell string          `json:"layer1_shell"`
	Environment string          `json:"environment"`
	WorldScale  float32         `json:"world_scale"`
	Palette     WorldPalette    `json:"palette"`
	Hero        HeroSpec        `json:"hero"`
	Materials   []string        `json:"materials"`
	FX          []string        `json:"fx"`
	Atmosphere  WorldAtmosphere `json:"atmosphere"`
	Camera      WorldCamera     `json:"camera"`
	Motion      string          `json:"motion"`
	Transitions []string        `json:"transitions"`
	Reaction    map[string]string `json:"reaction"`
}

// BibleConstraints captures album/playlist overrides passed into DNA generation.
type BibleConstraints struct {
	PreferredHero   string   `json:"preferred_hero,omitempty"`
	Motif           string   `json:"motif,omitempty"`
	LockedAccentHex string   `json:"locked_accent_hex,omitempty"`
	AvoidDNAHashes  []string `json:"avoid_dna_hashes,omitempty"`
}

// GenerateWorldDNA deterministically builds one validated WorldDNA for (family, profile, variant, seed).
// Same inputs + seed always produce the exact same DNAHash and parameters.
func GenerateWorldDNA(
	fam *StyleFamily,
	profile *listen.TrackProfile,
	cover *vctx.CoverProfile,
	bible *BibleConstraints,
	variant VariantRole,
	seed uint64,
) (*WorldDNA, error) {
	if fam == nil {
		return nil, fmt.Errorf("nil StyleFamily")
	}
	if err := ValidateStyleFamily(fam); err != nil {
		return nil, err
	}
	if profile == nil {
		return nil, fmt.Errorf("nil TrackProfile")
	}
	if cover == nil && profile.Cover != nil {
		cover = profile.Cover
	}

	// Derive a variant-unique deterministic RNG.
	var vIdx uint64
	switch variant {
	case VariantMain:
		vIdx = 1
	case VariantIntimate:
		vIdx = 2
	case VariantEscalated:
		vIdx = 3
	case VariantIntro:
		vIdx = 4
	default:
		variant = VariantMain
		vIdx = 1
	}
	rng := rand.New(rand.NewPCG(seed^0x9E3779B97F4A7C15, vIdx*0xBF58476D1CE4E5B9+1))

	arousal := clamp01(profile.Mood.Energy*0.65 + (profile.Mood.Tempo/180.0)*0.35)
	darkness := clamp01(1.0 - profile.Mood.Valence*0.5 - profile.Mood.Warmth*0.2 + profile.Mood.Tension*0.3)
	scale := clamp01(profile.Mood.Scale)

	// Layer 1 shell & VoidMode (Anyma-inspired Hero-in-the-Void default on escalated drops & void families).
	voidMode := fam.VoidModeDefault
	if variant == VariantEscalated {
		voidMode = true
	} else if variant == VariantIntimate && fam.ValueKey != ValueKeyLow {
		voidMode = false
	}

	shellIdx := rng.IntN(len(fam.Layer1Shells))
	if variant == VariantEscalated && voidMode {
		// Prefer void-leaning shells if present.
		for i, s := range fam.Layer1Shells {
			if strings.Contains(s, "void") {
				shellIdx = i
				break
			}
		}
	}
	envIdx := rng.IntN(len(fam.Environments))
	skyIdx := rng.IntN(len(fam.SkyPresets))

	// Palette in OKLab honoring family value key & cover colors.
	palette := buildWorldPalette(fam, cover, bible, variant)

	// Hero archetype + Cover Subject Promotion cleanly tracked for Phase 8 lifting.
	hero := buildHeroSpec(fam, cover, bible, variant, scale, rng)

	// Scale & environment shifts from MoodVector & Variant.
	worldScale := float32(0.75 + float64(scale)*0.75)
	hazeDensity := float32(0.28 + float64(darkness)*0.32)
	particleAmt := float32(0.25 + float64(arousal)*0.55)
	beamCount := 4 + int(math.Round(float64(arousal)*10.0))
	if variant == VariantIntimate {
		worldScale *= 0.65
		hazeDensity *= 0.8
		beamCount = maxInt(2, beamCount/2)
	} else if variant == VariantEscalated {
		worldScale *= 1.35
		particleAmt = clamp01(particleAmt + 0.25)
		beamCount += 6
	}

	// Camera shifts: intimate = longer lens + shallow DOF; escalated = wider epic lens.
	lenses := append([]int(nil), fam.Camera.LensesMM...)
	baseLens := lenses[len(lenses)/2]
	dof := float32(4.0)
	if variant == VariantIntimate || profile.Mood.Intimacy > 0.68 {
		baseLens = lenses[len(lenses)-1]
		dof = 1.8
	} else if variant == VariantEscalated || scale > 0.72 {
		baseLens = lenses[0]
		dof = 5.6
	}

	grade := fam.Grade
	if variant == VariantIntimate {
		grade.ExposureEV -= 0.15
	} else if variant == VariantEscalated {
		grade.Contrast = float32(math.Min(1.45, float64(grade.Contrast)*1.06))
	}

	// Select subset of materials & FX seeded deterministically.
	mats := pickSubset(fam.Materials, 2, 3, rng)
	fxCount := 2
	if arousal > 0.65 || variant == VariantEscalated {
		fxCount = minInt(len(fam.FX), 4)
	}
	fxs := pickSubset(fam.FX, minInt(2, len(fam.FX)), fxCount, rng)

	dna := &WorldDNA{
		FamilyID:    fam.ID,
		Variant:     variant,
		Seed:        seed,
		TrackKey:    profile.TrackKey,
		VoidMode:    voidMode,
		Layer1Shell: fam.Layer1Shells[shellIdx],
		Environment: fam.Environments[envIdx],
		WorldScale:  round3(worldScale),
		Palette:     palette,
		Hero:        hero,
		Materials:   mats,
		FX:          fxs,
		Atmosphere: WorldAtmosphere{
			SkyPreset:   fam.SkyPresets[skyIdx],
			HazePreset:  fam.Atmosphere.Haze,
			HazeDensity: round3(clamp01(hazeDensity)),
			Particles:   fam.Atmosphere.Particles,
			ParticleAmt: round3(clamp01(particleAmt)),
			Lights:      fam.Lights,
			BeamCount:   beamCount,
			Grade:       grade,
		},
		Camera: WorldCamera{
			LensesMM:    lenses,
			BaseLensMM:  baseLens,
			Moves:       append([]string(nil), fam.Camera.Moves...),
			CutRate:     fam.Camera.CutRate,
			HandheldM:   fam.Camera.Handheld,
			DOFAperture: dof,
		},
		Motion:      fam.Motion,
		Transitions: append([]string(nil), fam.Transitions...),
		Reaction:    cloneStringMap(fam.Reaction),
	}
	dna.DNAHash = computeDNAHash(dna)
	if err := ValidateWorldDNA(dna, fam); err != nil {
		return nil, err
	}
	return dna, nil
}

// GenerateTrackVariants produces 3 distinct WorldDNA variants per track
// (main, intimate for breakdowns, escalated VoidMode for drop 2).
func GenerateTrackVariants(
	fam *StyleFamily,
	profile *listen.TrackProfile,
	cover *vctx.CoverProfile,
	bible *BibleConstraints,
	seed uint64,
) (map[VariantRole]*WorldDNA, error) {
	roles := []VariantRole{VariantMain, VariantIntimate, VariantEscalated}
	out := make(map[VariantRole]*WorldDNA, len(roles))
	for _, r := range roles {
		d, err := GenerateWorldDNA(fam, profile, cover, bible, r, seed)
		if err != nil {
			return nil, fmt.Errorf("variant %s: %w", r, err)
		}
		out[r] = d
	}
	return out, nil
}

// ValidateWorldDNA verifies closed vocabulary membership and universal craft rules.
func ValidateWorldDNA(d *WorldDNA, fam *StyleFamily) error {
	if d == nil {
		return fmt.Errorf("nil WorldDNA")
	}
	if fam != nil && d.FamilyID != fam.ID {
		return fmt.Errorf("family_id mismatch %q vs %q", d.FamilyID, fam.ID)
	}
	if !hexColorRe.MatchString(d.Palette.AccentHex) {
		return fmt.Errorf("invalid accent hex %q", d.Palette.AccentHex)
	}
	if len(d.Palette.Neutrals) < 2 {
		return fmt.Errorf("palette needs >= 2 neutrals")
	}
	if d.Palette.ContrastOK < 0.20 {
		return fmt.Errorf("accent contrast against background too low (%.3f < 0.20)", d.Palette.ContrastOK)
	}
	if d.Hero.Archetype == "" || d.Hero.FallbackArchetype == "" {
		return fmt.Errorf("hero archetype and fallback_archetype must be set")
	}
	if d.Camera.HandheldM > 0.05 {
		return fmt.Errorf("camera handheld exceeds 5 cm rule")
	}
	if fam != nil {
		if !containsStr(fam.Layer1Shells, d.Layer1Shell) {
			return fmt.Errorf("layer1_shell %q not in family %s vocabulary", d.Layer1Shell, fam.ID)
		}
		if !containsStr(fam.Environments, d.Environment) {
			return fmt.Errorf("environment %q not in family %s vocabulary", d.Environment, fam.ID)
		}
		if !containsStr(fam.Heroes, d.Hero.FallbackArchetype) {
			return fmt.Errorf("hero fallback %q not in family %s vocabulary", d.Hero.FallbackArchetype, fam.ID)
		}
	}
	return nil
}

func buildWorldPalette(fam *StyleFamily, cover *vctx.CoverProfile, bible *BibleConstraints, variant VariantRole) WorldPalette {
	neutrals := append([]string(nil), fam.Palette.NeutralHexes...)
	valueKey := fam.ValueKey
	if valueKey == ValueKeyFromCover && cover != nil {
		if cover.MeanLuma >= 0.62 {
			valueKey = ValueKeyHigh
		} else if cover.MeanLuma >= 0.35 && cover.Contrast < 0.25 {
			valueKey = ValueKeyMist
		} else {
			valueKey = ValueKeyLow
		}
		// Derive dark/mid/light neutrals directly from sorted OKLab clusters when cover_native.
		neutrals = []string{
			oklabToHex(vctx.OKLab{L: 0.14, A: cover.Palette[0].A * 0.3, B: cover.Palette[0].B * 0.3}),
			oklabToHex(vctx.OKLab{L: 0.42, A: cover.Palette[1].A * 0.35, B: cover.Palette[1].B * 0.35}),
			oklabToHex(vctx.OKLab{L: 0.88, A: cover.Palette[2].A * 0.2, B: cover.Palette[2].B * 0.2}),
		}
	}

	accentHex := fam.Palette.DefaultAccent
	accentOK := hexToOKLab(accentHex)
	fromCover := false

	if bible != nil && hexColorRe.MatchString(bible.LockedAccentHex) {
		accentHex = bible.LockedAccentHex
		accentOK = hexToOKLab(accentHex)
	} else if fam.Palette.AccentFromCover && cover != nil {
		cand := cover.Palette[cover.AccentIndex]
		if cand.Chroma() > 0.04 {
			hue := cand.HueDeg()
			lo := float32(fam.Palette.AccentHueRangeDeg[0])
			hi := float32(fam.Palette.AccentHueRangeDeg[1])
			if hueInRange(hue, lo, hi) {
				accentOK = cand
				accentHex = oklabToHex(accentOK)
				fromCover = true
			} else if dist := angularDistToRange(hue, lo, hi); dist <= 32.0 {
				// Rotate hue gently into the family's legal hue corridor.
				targetHue := clampHueToRange(hue, lo, hi)
				accentOK = rotateOKLabHue(cand, targetHue)
				accentHex = oklabToHex(accentOK)
				fromCover = true
			}
		}
	}

	// Enforce value-key accent separation & luminance contrast against primary neutral background.
	bgNeutral := hexToOKLab(neutrals[0])
	if valueKey == ValueKeyHigh || bgNeutral.L >= 0.50 {
		// On high-key or bright-paper mist scenes, accent must sit deep enough to read crisply.
		if accentOK.L > 0.62 {
			accentOK.L = 0.54
		}
	} else {
		if accentOK.L < 0.56 {
			accentOK.L = 0.66
		}
	}
	if variant == VariantEscalated {
		// Subtle boost in accent chroma for Drop 2 escalation.
		accentOK.A *= 1.08
		accentOK.B *= 1.08
	}
	accentHex = oklabToHex(accentOK)
	accentOK = hexToOKLab(accentHex)
	contrastOK := float32(math.Abs(float64(accentOK.L - bgNeutral.L)))
	if contrastOK < 0.28 {
		if bgNeutral.L >= 0.50 {
			accentOK.L = float32(math.Max(0.22, float64(bgNeutral.L)-0.38))
		} else {
			accentOK.L = float32(math.Min(0.88, float64(bgNeutral.L)+0.48))
		}
		accentHex = oklabToHex(accentOK)
		accentOK = hexToOKLab(accentHex)
		contrastOK = float32(math.Abs(float64(accentOK.L - bgNeutral.L)))
	}

	return WorldPalette{
		ValueKey:   valueKey,
		Neutrals:   neutrals,
		AccentHex:  accentHex,
		AccentOK:   accentOK,
		ContrastOK: round3(contrastOK),
		FromCover:  fromCover,
	}
}

func buildHeroSpec(
	fam *StyleFamily,
	cover *vctx.CoverProfile,
	bible *BibleConstraints,
	variant VariantRole,
	scale float32,
	rng *rand.Rand,
) HeroSpec {
	fallback := fam.Heroes[rng.IntN(len(fam.Heroes))]
	if bible != nil && bible.PreferredHero != "" && containsStr(fam.Heroes, bible.PreferredHero) {
		fallback = bible.PreferredHero
	}

	scaleM := float32(3.0 + float64(scale)*9.0)
	if variant == VariantIntimate {
		scaleM *= 0.6
	} else if variant == VariantEscalated {
		scaleM *= 1.35
	}

	// Cover subject promotion: strong figurative subject without noisy poster text gets promoted
	// to a cover_subject 3D mesh request (Phase 8), keeping family archetype as reliable fallback.
	if cover != nil && !cover.HasText && len(cover.Subjects) > 0 {
		for _, subj := range cover.Subjects {
			s := strings.TrimSpace(strings.ToLower(subj))
			if s != "" && !strings.Contains(s, "abstract") && !strings.Contains(s, "gradient") {
				return HeroSpec{
					Archetype:         fallback,
					Source:            "cover_subject",
					CoverSubject:      subj,
					GeneratedPrompt:   fmt.Sprintf("%s sculpted in %s aesthetic", subj, fam.Name),
					FallbackArchetype: fallback,
					ScaleMeters:       round3(scaleM),
					Materials:         pickSubset(fam.Materials, 1, 2, rng),
				}
			}
		}
	}

	return HeroSpec{
		Archetype:         fallback,
		Source:            "family_archetype",
		FallbackArchetype: fallback,
		ScaleMeters:       round3(scaleM),
		Materials:         pickSubset(fam.Materials, 1, 2, rng),
	}
}

func computeDNAHash(d *WorldDNA) string {
	clone := *d
	clone.DNAHash = ""
	raw, _ := json.Marshal(clone)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:12])
}

func hexToOKLab(hx string) vctx.OKLab {
	hx = strings.TrimPrefix(strings.TrimSpace(hx), "#")
	if len(hx) != 6 {
		return vctx.OKLab{L: 0.5}
	}
	v, err := strconv.ParseUint(hx, 16, 32)
	if err != nil {
		return vctx.OKLab{L: 0.5}
	}
	r := float32((v>>16)&0xFF) / 255.0
	g := float32((v>>8)&0xFF) / 255.0
	b := float32(v&0xFF) / 255.0
	return vctx.SRGBToOKLab(r, g, b)
}

func oklabToHex(c vctx.OKLab) string {
	r, g, b := c.ToSRGB()
	ri := int(math.Round(float64(clamp01(r)) * 255.0))
	gi := int(math.Round(float64(clamp01(g)) * 255.0))
	bi := int(math.Round(float64(clamp01(b)) * 255.0))
	return fmt.Sprintf("#%02X%02X%02X", ri, gi, bi)
}

func hueInRange(h, lo, hi float32) bool {
	if lo <= hi {
		return h >= lo && h <= hi
	}
	return h >= lo || h <= hi
}

func angularDist(a, b float32) float32 {
	d := float32(math.Mod(math.Abs(float64(a-b)), 360.0))
	if d > 180.0 {
		d = 360.0 - d
	}
	return d
}

func angularDistToRange(h, lo, hi float32) float32 {
	if hueInRange(h, lo, hi) {
		return 0
	}
	dLo := angularDist(h, lo)
	dHi := angularDist(h, hi)
	if dLo < dHi {
		return dLo
	}
	return dHi
}

func clampHueToRange(h, lo, hi float32) float32 {
	if hueInRange(h, lo, hi) {
		return h
	}
	if angularDist(h, lo) <= angularDist(h, hi) {
		return lo
	}
	return hi
}

func rotateOKLabHue(c vctx.OKLab, deg float32) vctx.OKLab {
	chr := float64(c.Chroma())
	rad := float64(deg) * math.Pi / 180.0
	return vctx.OKLab{
		L:    c.L,
		A:    float32(chr * math.Cos(rad)),
		B:    float32(chr * math.Sin(rad)),
		Area: c.Area,
	}
}

func pickSubset(items []string, minN, maxN int, rng *rand.Rand) []string {
	if len(items) == 0 {
		return nil
	}
	perm := append([]string(nil), items...)
	rng.Shuffle(len(perm), func(i, j int) { perm[i], perm[j] = perm[j], perm[i] })
	n := minN
	if maxN > minN {
		n += rng.IntN(maxN - minN + 1)
	}
	if n > len(perm) {
		n = len(perm)
	}
	return perm[:n]
}

func containsStr(slice []string, target string) bool {
	for _, s := range slice {
		if s == target {
			return true
		}
	}
	return false
}

func cloneStringMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func clamp01(v float32) float32 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func round3(v float32) float32 {
	return float32(math.Round(float64(v)*1000.0) / 1000.0)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
