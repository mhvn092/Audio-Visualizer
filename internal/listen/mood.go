package listen

import (
	"math"
	"sort"
	"strings"

	"visualizer/internal/clock"
	vctx "visualizer/internal/context"
)

// AudioMoodInput aggregates track-level acoustic measurements used in MoodVector fusion.
type AudioMoodInput struct {
	BPM            float32
	Loudness       float32 // [0..1]
	Centroid       float32 // [0..1] bright vs dark timbre
	DynamicRange   float32 // [0..1] quiet/loud contrast
	BassRatio      float32 // [0..1]
	Percussiveness float32 // [0..1]
	ModeMajorProb  float32 // [0..1] (0.5 unknown, >0.6 major, <0.4 minor)
	Key            string
	Mode           string
}

// FusionWeights controls relative influence of audio, cover, and metadata tags.
type FusionWeights struct {
	Audio float32
	Cover float32
	Tags  float32
}

// DefaultFusionWeights returns balanced prior weights (0.65 audio, 0.20 cover, 0.15 tags).
func DefaultFusionWeights() FusionWeights {
	return FusionWeights{Audio: 0.65, Cover: 0.20, Tags: 0.15}
}

// FuseMood combines acoustic features, OKLab CoverProfile priors, and metadata tags/genres
// into a clamped MoodVector in [0..1]. When cover or tags are missing, weights renormalize cleanly.
func FuseMood(audio AudioMoodInput, cover *vctx.CoverProfile, tags []string, weights FusionWeights) MoodVector {
	if weights.Audio <= 0 && weights.Cover <= 0 && weights.Tags <= 0 {
		weights = DefaultFusionWeights()
	}

	normTempo := clamp01((audio.BPM - 60.0) / 90.0)
	if audio.BPM <= 0 {
		normTempo = 0.45
	}

	// Acoustic base dimensions
	aEnergy := clamp01(0.45*audio.Loudness + 0.35*audio.Percussiveness + 0.20*normTempo)
	aValence := clamp01(0.40*audio.Centroid + 0.35*audio.ModeMajorProb + 0.25*normTempo)
	aTension := clamp01(0.40*(1.0-audio.ModeMajorProb) + 0.35*audio.DynamicRange + 0.25*audio.Percussiveness)
	aWarmth := clamp01(0.55*audio.BassRatio + 0.45*(1.0-audio.Centroid))
	aIntimacy := clamp01(0.55*(1.0-audio.Loudness) + 0.45*(1.0-audio.Percussiveness))
	aEuphoria := clamp01(0.40*aValence + 0.35*aEnergy + 0.25*audio.Centroid)
	aScale := clamp01(0.45*audio.DynamicRange + 0.35*audio.BassRatio + 0.20*audio.Loudness)

	// Normalize active modality weights
	wA := weights.Audio
	var wC, wT float32
	if cover != nil {
		wC = weights.Cover
	}
	normTags := vctx.NormalizeTags(tags)
	if len(normTags) > 0 {
		wT = weights.Tags
	}
	wSum := wA + wC + wT
	if wSum <= 0 {
		wA, wSum = 1, 1
	}
	wA /= wSum
	wC /= wSum
	wT /= wSum

	// Cover contribution
	var cValence, cEnergy, cTension, cWarmth, cIntimacy, cEuphoria, cScale float32
	if cover != nil {
		accentChroma := cover.Palette[cover.AccentIndex].Chroma()
		satBoost := clamp01(accentChroma * 4.0)
		// cover.Warmth is roughly in [-1..1] or [-0.5..0.5]; map cleanly to [0..1]
		covWarmth := clamp01(0.5 + cover.Warmth*1.2)
		cValence = clamp01(0.50*cover.MeanLuma + 0.30*covWarmth + 0.20*satBoost)
		cEnergy = clamp01(0.55*satBoost + 0.45*cover.Contrast)
		cTension = clamp01(0.50*(1.0-cover.MeanLuma) + 0.50*cover.Contrast)
		cWarmth = covWarmth
		cIntimacy = clamp01(0.60*(1.0-satBoost) + 0.40*(1.0-cover.Contrast))
		cEuphoria = clamp01(0.45*cover.MeanLuma + 0.35*satBoost + 0.20*covWarmth)
		cScale = clamp01(0.60*(1.0-cover.MeanLuma) + 0.40*cover.Contrast)
	}

	// Tag priors
	tValence, tEnergy, tTension, tWarmth, tIntimacy, tEuphoria, tScale := scoreTagMood(normTags)
	genres := inferGenreProbs(audio, normTags)

	mode := audio.Mode
	if mode == "" {
		if audio.ModeMajorProb >= 0.55 {
			mode = "major"
		} else if audio.ModeMajorProb <= 0.45 {
			mode = "minor"
		}
	}

	return MoodVector{
		Valence:    clamp01(wA*aValence + wC*cValence + wT*tValence),
		Energy:     clamp01(wA*aEnergy + wC*cEnergy + wT*tEnergy),
		Tension:    clamp01(wA*aTension + wC*cTension + wT*tTension),
		Warmth:     clamp01(wA*aWarmth + wC*cWarmth + wT*tWarmth),
		Intimacy:   clamp01(wA*aIntimacy + wC*cIntimacy + wT*tIntimacy),
		Euphoria:   clamp01(wA*aEuphoria + wC*cEuphoria + wT*tEuphoria),
		Scale:      clamp01(wA*aScale + wC*cScale + wT*tScale),
		Tempo:      audio.BPM,
		Key:        audio.Key,
		Mode:       mode,
		Tags:       normTags,
		GenreProbs: genres,
	}
}

// ComputeMoodCurve modulates the track-level MoodVector per structural Section.
func ComputeMoodCurve(sections []Section, base MoodVector) []MoodVector {
	if len(sections) == 0 {
		return nil
	}
	curve := make([]MoodVector, len(sections))
	for i, sec := range sections {
		m := base
		switch sec.Kind {
		case clock.SectionIntro:
			m.Energy = clamp01(base.Energy*0.65 + sec.Energy*0.35 - 0.10)
			m.Intimacy = clamp01(base.Intimacy + 0.15)
			m.Scale = clamp01(base.Scale - 0.08)
		case clock.SectionBuild:
			m.Energy = clamp01(base.Energy*0.5 + sec.Energy*0.5 + 0.08)
			m.Tension = clamp01(base.Tension + 0.25)
			m.Euphoria = clamp01(base.Euphoria + 0.10)
		case clock.SectionDrop:
			m.Energy = clamp01(0.35 + sec.Energy*0.65)
			m.Euphoria = clamp01(base.Euphoria + 0.22)
			m.Scale = clamp01(base.Scale + 0.20)
			m.Intimacy = clamp01(base.Intimacy - 0.20)
		case clock.SectionBreak:
			m.Energy = clamp01(sec.Energy*0.75 + base.Energy*0.25 - 0.15)
			m.Intimacy = clamp01(base.Intimacy + 0.25)
			m.Warmth = clamp01(base.Warmth + 0.10)
		case clock.SectionOutro:
			m.Energy = clamp01(sec.Energy*0.70 - 0.10)
			m.Tension = clamp01(base.Tension - 0.18)
			m.Intimacy = clamp01(base.Intimacy + 0.18)
		default:
			m.Energy = clamp01(0.5*base.Energy + 0.5*sec.Energy)
		}
		curve[i] = m
	}
	return curve
}

func scoreTagMood(tags []string) (val, ene, ten, wrm, inti, euph, scale float32) {
	val, ene, ten, wrm, inti, euph, scale = 0.5, 0.5, 0.35, 0.5, 0.45, 0.45, 0.5
	if len(tags) == 0 {
		return
	}
	for _, t := range tags {
		switch {
		case strings.Contains(t, "ambient"), strings.Contains(t, "post-rock"), strings.Contains(t, "chill"), strings.Contains(t, "classical"), strings.Contains(t, "acoustic"):
			ene -= 0.22
			inti += 0.18
			scale += 0.16
			wrm += 0.10
		case strings.Contains(t, "edm"), strings.Contains(t, "house"), strings.Contains(t, "trance"), strings.Contains(t, "tropical"), strings.Contains(t, "dance"):
			ene += 0.22
			euph += 0.24
			val += 0.18
			inti -= 0.15
		case strings.Contains(t, "techno"), strings.Contains(t, "dubstep"), strings.Contains(t, "industrial"), strings.Contains(t, "metal"), strings.Contains(t, "dark"):
			ene += 0.24
			ten += 0.28
			val -= 0.18
			wrm -= 0.15
			scale += 0.18
		case strings.Contains(t, "piano"), strings.Contains(t, "folk"), strings.Contains(t, "jazz"), strings.Contains(t, "soul"):
			wrm += 0.22
			inti += 0.22
			ten -= 0.12
		}
	}
	return clamp01(val), clamp01(ene), clamp01(ten), clamp01(wrm), clamp01(inti), clamp01(euph), clamp01(scale)
}

func inferGenreProbs(audio AudioMoodInput, tags []string) map[string]float32 {
	probs := map[string]float32{
		"electronic": 0.20,
		"ambient":    0.15,
		"rock":       0.15,
		"pop":        0.15,
		"cinematic":  0.15,
		"hiphop":     0.10,
	}
	if audio.BPM >= 118 && audio.BPM <= 138 && audio.Percussiveness > 0.45 {
		probs["electronic"] += 0.35
	}
	if audio.Percussiveness < 0.30 && audio.DynamicRange > 0.35 {
		probs["ambient"] += 0.30
		probs["cinematic"] += 0.25
	}
	if audio.BassRatio > 0.50 && audio.BPM < 110 {
		probs["hiphop"] += 0.25
	}
	for _, t := range tags {
		switch {
		case strings.Contains(t, "house"), strings.Contains(t, "edm"), strings.Contains(t, "electro"), strings.Contains(t, "trance"):
			probs["electronic"] += 0.45
		case strings.Contains(t, "ambient"), strings.Contains(t, "drone"), strings.Contains(t, "post-rock"):
			probs["ambient"] += 0.45
		case strings.Contains(t, "rock"), strings.Contains(t, "indie"), strings.Contains(t, "metal"):
			probs["rock"] += 0.45
		case strings.Contains(t, "pop"):
			probs["pop"] += 0.45
		case strings.Contains(t, "soundtrack"), strings.Contains(t, "orchestral"), strings.Contains(t, "classical"):
			probs["cinematic"] += 0.45
		case strings.Contains(t, "hip"), strings.Contains(t, "rap"), strings.Contains(t, "trap"):
			probs["hiphop"] += 0.45
		}
	}
	var sum float32
	for _, v := range probs {
		sum += v
	}
	if sum > 0 {
		for k, v := range probs {
			probs[k] = v / sum
		}
	}
	return probs
}

// SpearmanCorrelation computes Spearman rank correlation rho in [-1, 1] between two slices.
func SpearmanCorrelation(a, b []float64) float64 {
	n := len(a)
	if n == 0 || len(b) != n || n < 2 {
		return 0
	}
	ra := rankSlice(a)
	rb := rankSlice(b)
	return pearson(ra, rb)
}

func rankSlice(vals []float64) []float64 {
	type idxVal struct {
		idx int
		val float64
	}
	items := make([]idxVal, len(vals))
	for i, v := range vals {
		items[i] = idxVal{idx: i, val: v}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].val < items[j].val })

	ranks := make([]float64, len(vals))
	for i := 0; i < len(items); {
		j := i + 1
		for j < len(items) && items[j].val == items[i].val {
			j++
		}
		avgRank := float64(i+j-1)/2.0 + 1.0
		for k := i; k < j; k++ {
			ranks[items[k].idx] = avgRank
		}
		i = j
	}
	return ranks
}

func pearson(a, b []float64) float64 {
	n := float64(len(a))
	var sumA, sumB float64
	for i := range a {
		sumA += a[i]
		sumB += b[i]
	}
	meanA := sumA / n
	meanB := sumB / n
	var num, denA, denB float64
	for i := range a {
		da := a[i] - meanA
		db := b[i] - meanB
		num += da * db
		denA += da * da
		denB += db * db
	}
	den := math.Sqrt(denA * denB)
	if den <= 1e-12 {
		return 0
	}
	return num / den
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
