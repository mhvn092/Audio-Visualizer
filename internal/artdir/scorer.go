package artdir

import (
	"math"
	"sort"
	"strings"

	vctx "visualizer/internal/context"
	"visualizer/internal/listen"
)

// ScoredFamily holds a candidate style family and its decomposed fit score.
type ScoredFamily struct {
	Family      *StyleFamily `json:"family"`
	Score       float32      `json:"score"`
	MoodScore   float32      `json:"mood_score"`
	GenreScore  float32      `json:"genre_score"`
	CoverScore  float32      `json:"cover_score"`
	RepPenalty  float32      `json:"rep_penalty"`
	Reason      string       `json:"reason"`
}

// ScoreOptions customizes scoring context (history window, album/Bible allowed set, feedback).
type ScoreOptions struct {
	RecentHistory []string       // most recent last; checks last 20 tracks & immediate predecessor
	SameAlbumPrev bool           // true if consecutive track is part of the same album Show Bible
	BibleFamilies []string       // if non-empty, strongly prioritizes families belonging to the active Show Bible
	Feedback      *FeedbackStore // optional user preference store
}

// ScoreFamilies ranks all style families in lib for (profile, cover) according to art-direction.md §3.
func ScoreFamilies(
	lib *StyleLibrary,
	profile *listen.TrackProfile,
	cover *vctx.CoverProfile,
	opts ScoreOptions,
) []ScoredFamily {
	if lib == nil || len(lib.Ordered) == 0 || profile == nil {
		return nil
	}
	if cover == nil && profile.Cover != nil {
		cover = profile.Cover
	}

	arousal := clamp01(profile.Mood.Energy*0.65 + (profile.Mood.Tempo/180.0)*0.35)
	valence := clamp01(profile.Mood.Valence)
	organic := inferOrganic(profile)
	darkness := clamp01(1.0 - valence*0.48 - profile.Mood.Warmth*0.24 + profile.Mood.Tension*0.28)
	if cover != nil {
		// Subtle cover luma influence on perceived darkness.
		darkness = clamp01(darkness*0.75 + (1.0-cover.MeanLuma)*0.25)
	}

	coverTokens := collectCoverTokens(cover)
	iconicCover := cover != nil && !cover.HasText && len(cover.Subjects) > 0

	var lastFamily string
	if len(opts.RecentHistory) > 0 {
		lastFamily = opts.RecentHistory[len(opts.RecentHistory)-1]
	}

	// Count frequency in trailing 20-track window.
	window := opts.RecentHistory
	if len(window) > 20 {
		window = window[len(window)-20:]
	}
	histCounts := make(map[string]int, len(window))
	for _, h := range window {
		histCounts[h]++
	}

	bibleSet := make(map[string]bool, len(opts.BibleFamilies))
	for _, id := range opts.BibleFamilies {
		bibleSet[id] = true
	}

	scored := make([]ScoredFamily, 0, len(lib.Ordered))
	for _, fam := range lib.Ordered {
		mScore := (rangeFit(valence, fam.MusicFit.Valence) +
			rangeFit(arousal, fam.MusicFit.Arousal) +
			rangeFit(organic, fam.MusicFit.Organic) +
			rangeFit(darkness, fam.MusicFit.Darkness)) * 0.25

		gScore := genreAffinity(profile, fam)
		cScore := coverAffinity(cover, coverTokens, fam, iconicCover)

		repPenalty := float32(histCounts[fam.ID]) * 0.06
		if !opts.SameAlbumPrev && fam.ID == lastFamily {
			// Art-direction rule §3.4: never the same family twice in a row on unrelated consecutive tracks.
			repPenalty += 0.80
		}

		bibleBonus := float32(0)
		if len(bibleSet) > 0 {
			if bibleSet[fam.ID] {
				bibleBonus = 0.22
			} else {
				bibleBonus = -0.35
			}
		}

		fbBias := opts.Feedback.FamilyBias(profile.TrackKey, fam.ID)

		total := mScore*0.42 + gScore*0.33 + cScore*0.25 + bibleBonus + fbBias - repPenalty
		reason := fam.Name
		if iconicCover && fam.ID == "cover_native" {
			reason = "iconic figurative cover fit"
		} else if gScore >= 0.75 {
			reason = "strong genre & mood alignment"
		} else if cScore >= 0.55 {
			reason = "cover palette & motif match"
		}

		scored = append(scored, ScoredFamily{
			Family:     fam,
			Score:      round3(total),
			MoodScore:  round3(mScore),
			GenreScore: round3(gScore),
			CoverScore: round3(cScore),
			RepPenalty: round3(repPenalty),
			Reason:     reason,
		})
	}

	sort.Slice(scored, func(i, j int) bool {
		if scored[i].Score == scored[j].Score {
			return scored[i].Family.ID < scored[j].Family.ID
		}
		return scored[i].Score > scored[j].Score
	})
	return scored
}

func inferOrganic(profile *listen.TrackProfile) float32 {
	org := clamp01(profile.Mood.Warmth*0.65 + (1.0-profile.Mood.Energy)*0.20 + 0.15)
	for g, w := range profile.Mood.GenreProbs {
		gl := strings.ToLower(g)
		switch {
		case strings.Contains(gl, "techno"), strings.Contains(gl, "industrial"),
			strings.Contains(gl, "synth"), strings.Contains(gl, "hyperpop"),
			strings.Contains(gl, "drum & bass"), strings.Contains(gl, "trance"):
			org -= w * 0.35
		case strings.Contains(gl, "folk"), strings.Contains(gl, "acoustic"),
			strings.Contains(gl, "classical"), strings.Contains(gl, "neoclassical"),
			strings.Contains(gl, "organic"), strings.Contains(gl, "lo-fi"),
			strings.Contains(gl, "soul"), strings.Contains(gl, "indie"):
			org += w * 0.35
		}
	}
	return clamp01(org)
}

func rangeFit(val float32, rng [2]float32) float32 {
	if val >= rng[0] && val <= rng[1] {
		return 1.0
	}
	var dist float32
	if val < rng[0] {
		dist = rng[0] - val
	} else {
		dist = val - rng[1]
	}
	return float32(math.Max(0, 1.0-float64(dist)*2.2))
}

func genreAffinity(profile *listen.TrackProfile, fam *StyleFamily) float32 {
	var best, weighted, wSum float32
	for g, prob := range profile.Mood.GenreProbs {
		if prob <= 0 {
			continue
		}
		gl := strings.ToLower(strings.TrimSpace(g))
		score := float32(0)
		if exact, ok := fam.MusicFit.Genres[gl]; ok {
			score = exact
		} else {
			for fg, fw := range fam.MusicFit.Genres {
				if strings.Contains(gl, fg) || strings.Contains(fg, gl) {
					if fw*0.85 > score {
						score = fw * 0.85
					}
				}
			}
		}
		if score > best {
			best = score
		}
		weighted += score * prob
		wSum += prob
	}
	for _, tag := range profile.Mood.Tags {
		tl := strings.ToLower(strings.TrimSpace(tag))
		if exact, ok := fam.MusicFit.Genres[tl]; ok && exact*0.85 > best {
			best = exact * 0.85
		}
	}
	if wSum > 0 {
		avg := weighted / wSum
		return clamp01(best*0.65 + avg*0.35)
	}
	return best
}

func collectCoverTokens(cover *vctx.CoverProfile) map[string]bool {
	tokens := make(map[string]bool)
	if cover == nil {
		return tokens
	}
	addStr := func(s string) {
		for _, tok := range strings.Fields(strings.ToLower(s)) {
			tok = strings.Trim(tok, ",.;:!?'\"")
			if len(tok) >= 3 {
				tokens[tok] = true
			}
		}
	}
	addStr(cover.Setting)
	for _, x := range cover.Subjects {
		addStr(x)
	}
	for _, x := range cover.Materials {
		addStr(x)
	}
	for _, x := range cover.MoodWords {
		addStr(x)
	}
	for _, x := range cover.WorldSeeds {
		addStr(x)
	}
	return tokens
}

func coverAffinity(cover *vctx.CoverProfile, tokens map[string]bool, fam *StyleFamily, iconicCover bool) float32 {
	if cover == nil {
		return 0.45
	}
	score := float32(0.35)

	// Value key alignment against cover luminance.
	switch fam.ValueKey {
	case ValueKeyLow:
		if cover.MeanLuma < 0.45 {
			score += 0.20
		} else if cover.MeanLuma > 0.70 {
			score -= 0.15
		}
	case ValueKeyHigh:
		if cover.MeanLuma > 0.52 {
			score += 0.22
		} else if cover.MeanLuma < 0.25 {
			score -= 0.15
		}
	case ValueKeyMist:
		if cover.Contrast < 0.28 {
			score += 0.18
		}
	case ValueKeyFromCover:
		if iconicCover {
			score += 0.42
		} else {
			score += 0.18
		}
	}

	// Keyword overlap between cover semantics and family visual keywords.
	matches := 0
	for _, kw := range fam.VisualKeywords {
		if tokens[strings.ToLower(kw)] {
			matches++
		}
	}
	if matches > 0 {
		score += float32(math.Min(0.35, float64(matches)*0.12))
	}

	// Hue corridor fit when cover has a strong chromatic accent.
	if fam.Palette.AccentFromCover && cover.Palette[cover.AccentIndex].Chroma() > 0.06 {
		h := cover.Palette[cover.AccentIndex].HueDeg()
		d := angularDistToRange(h, float32(fam.Palette.AccentHueRangeDeg[0]), float32(fam.Palette.AccentHueRangeDeg[1]))
		if d == 0 {
			score += 0.15
		} else if d <= 30 {
			score += 0.08
		}
	}
	return clamp01(score)
}
