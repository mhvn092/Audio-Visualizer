package artdir

import (
	"fmt"
	"math"
	"sort"
	"time"

	"visualizer/internal/listen"
)

// ArcTemplate captures the album/playlist emotional progression archetype.
type ArcTemplate string

const (
	ArcAscent           ArcTemplate = "ascent"
	ArcDescentRebirth   ArcTemplate = "descent_and_rebirth"
	ArcJourney          ArcTemplate = "journey"
	ArcSteadyState      ArcTemplate = "steady_state"
)

// BibleTrackAssignment records the chosen family, motif role, accent step, and script readiness
// for one track inside an album/playlist Show Bible.
type BibleTrackAssignment struct {
	TrackKey  string  `json:"track_key"`
	Index     int     `json:"index"`
	FamilyID  string  `json:"family_id"`
	ArcStage  string  `json:"arc_stage"` // e.g. "opening", "build", "peak", "valley", "finale"
	AccentHex string  `json:"accent_hex"`
	Seed      uint64  `json:"seed"`
	FitScore  float32 `json:"fit_score"`
	Prepared  bool    `json:"prepared"` // frozen once rendered/prepared unless queue changes drastically
}

// ShowBible coordinates aesthetic coherence across an album or playlist.
type ShowBible struct {
	ID              string                 `json:"id"`
	Title           string                 `json:"title"`
	IsAlbum         bool                   `json:"is_album"`
	Arc             ArcTemplate            `json:"arc"`
	PrimaryFamilies []string               `json:"primary_families"` // 1-3 for albums; broader for mixed playlists
	RecurringHero   string                 `json:"recurring_hero"`
	RecurringMotif  string                 `json:"recurring_motif"`
	Assignments     []BibleTrackAssignment `json:"assignments"`
	CreatedAt       time.Time              `json:"created_at"`
	UpdatedAt       time.Time              `json:"updated_at"`
}

// BuildShowBible constructs an album or playlist Show Bible from sequential TrackProfiles.
func BuildShowBible(
	lib *StyleLibrary,
	id, title string,
	isAlbum bool,
	tracks []*listen.TrackProfile,
	feedback *FeedbackStore,
	baseSeed uint64,
) (*ShowBible, error) {
	if lib == nil || len(tracks) == 0 {
		return nil, fmt.Errorf("cannot build ShowBible without StyleLibrary and at least 1 track")
	}

	arc := chooseArcTemplate(tracks, isAlbum)

	// Score aggregate tracks first to pick 1-3 coherent album families (or top set for playlist).
	famTotals := make(map[string]float32, len(lib.Ordered))
	for _, tr := range tracks {
		scores := ScoreFamilies(lib, tr, tr.Cover, ScoreOptions{Feedback: feedback})
		for _, sf := range scores {
			famTotals[sf.Family.ID] += sf.Score
		}
	}
	type rankedFam struct {
		id    string
		score float32
	}
	var ranked []rankedFam
	for idKey, sc := range famTotals {
		ranked = append(ranked, rankedFam{id: idKey, score: sc})
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].score == ranked[j].score {
			return ranked[i].id < ranked[j].id
		}
		return ranked[i].score > ranked[j].score
	})

	maxFam := 3
	if !isAlbum {
		maxFam = minInt(len(lib.Ordered), maxInt(4, len(tracks)))
	} else if len(tracks) <= 3 {
		maxFam = minInt(2, len(ranked))
	}
	primary := make([]string, 0, maxFam)
	for i := 0; i < len(ranked) && len(primary) < maxFam; i++ {
		primary = append(primary, ranked[i].id)
	}

	leadFam := lib.Families[primary[0]]
	recurringHero := leadFam.Heroes[0]
	motif := fmt.Sprintf("%s_%s", leadFam.ID, leadFam.Layer1Shells[0])

	now := time.Now().UTC()
	bible := &ShowBible{
		ID:              id,
		Title:           title,
		IsAlbum:         isAlbum,
		Arc:             arc,
		PrimaryFamilies: primary,
		RecurringHero:   recurringHero,
		RecurringMotif:  motif,
		CreatedAt:       now,
		UpdatedAt:       now,
	}

	if err := assignTracksToBible(lib, bible, tracks, nil, feedback, baseSeed); err != nil {
		return nil, err
	}
	if err := ValidateShowBible(bible, lib); err != nil {
		return nil, err
	}
	return bible, nil
}

// ReplanShowBible updates an existing ShowBible incrementally when a playlist/queue changes,
// preserving already-prepared tracks unless they disappeared from the queue.
func ReplanShowBible(
	lib *StyleLibrary,
	existing *ShowBible,
	updatedTracks []*listen.TrackProfile,
	feedback *FeedbackStore,
	baseSeed uint64,
) (*ShowBible, error) {
	if existing == nil {
		return BuildShowBible(lib, "replan", "Live Session", false, updatedTracks, feedback, baseSeed)
	}
	preserved := make(map[string]BibleTrackAssignment, len(existing.Assignments))
	for _, a := range existing.Assignments {
		if a.Prepared {
			preserved[a.TrackKey] = a
		}
	}

	next := *existing
	next.Arc = chooseArcTemplate(updatedTracks, existing.IsAlbum)
	next.Assignments = nil
	next.UpdatedAt = time.Now().UTC()

	if err := assignTracksToBible(lib, &next, updatedTracks, preserved, feedback, baseSeed); err != nil {
		return nil, err
	}
	if err := ValidateShowBible(&next, lib); err != nil {
		return nil, err
	}
	return &next, nil
}

func assignTracksToBible(
	lib *StyleLibrary,
	bible *ShowBible,
	tracks []*listen.TrackProfile,
	preserved map[string]BibleTrackAssignment,
	feedback *FeedbackStore,
	baseSeed uint64,
) error {
	var recent []string
	var allowedBible []string
	if bible.IsAlbum {
		allowedBible = bible.PrimaryFamilies
	}

	n := len(tracks)
	assignments := make([]BibleTrackAssignment, 0, n)
	for i, tr := range tracks {
		if prev, ok := preserved[tr.TrackKey]; ok {
			prev.Index = i
			assignments = append(assignments, prev)
			recent = append(recent, prev.FamilyID)
			continue
		}

		scores := ScoreFamilies(lib, tr, tr.Cover, ScoreOptions{
			RecentHistory: recent,
			SameAlbumPrev: bible.IsAlbum && i > 0,
			BibleFamilies: allowedBible,
			Feedback:      feedback,
		})
		if len(scores) == 0 {
			return fmt.Errorf("no style family candidates for track %s", tr.TrackKey)
		}

		chosen := scores[0]
		// Ensure album tracks also don't stay monotonic if >=2 bible families fit closely,
		// while unrelated playlist tracks strictly never share a consecutive family.
		if !bible.IsAlbum && i > 0 && chosen.Family.ID == recent[len(recent)-1] && len(scores) > 1 {
			chosen = scores[1]
		}

		stage := arcStageForIndex(bible.Arc, i, n)
		accentHex := chosen.Family.Palette.DefaultAccent
		if tr.Cover != nil && chosen.Family.Palette.AccentFromCover {
			pal := buildWorldPalette(chosen.Family, tr.Cover, nil, VariantMain)
			accentHex = pal.AccentHex
		}

		seed := baseSeed ^ uint64(i+1)*0x9E3779B97F4A7C15
		assignments = append(assignments, BibleTrackAssignment{
			TrackKey:  tr.TrackKey,
			Index:     i,
			FamilyID:  chosen.Family.ID,
			ArcStage:  stage,
			AccentHex: accentHex,
			Seed:      seed,
			FitScore:  chosen.Score,
		})
		recent = append(recent, chosen.Family.ID)
	}
	bible.Assignments = assignments
	return nil
}

func chooseArcTemplate(tracks []*listen.TrackProfile, isAlbum bool) ArcTemplate {
	if len(tracks) <= 1 {
		return ArcSteadyState
	}
	energies := make([]float64, len(tracks))
	var minE, maxE float64 = 1.0, 0.0
	for i, tr := range tracks {
		e := float64(tr.Mood.Energy)
		energies[i] = e
		if e < minE {
			minE = e
		}
		if e > maxE {
			maxE = e
		}
	}
	if maxE-minE < 0.14 && !isAlbum {
		return ArcSteadyState
	}
	first := energies[0]
	mid := energies[len(energies)/2]
	last := energies[len(energies)-1]
	if last-first > 0.15 {
		return ArcAscent
	}
	if mid < first-0.12 && last > mid+0.15 {
		return ArcDescentRebirth
	}
	return ArcJourney
}

func arcStageForIndex(arc ArcTemplate, idx, total int) string {
	if total <= 1 {
		return "peak"
	}
	p := float64(idx) / float64(total-1)
	switch arc {
	case ArcAscent:
		if p < 0.25 {
			return "opening"
		}
		if p < 0.65 {
			return "build"
		}
		return "peak"
	case ArcDescentRebirth:
		if p < 0.25 {
			return "opening"
		}
		if p < 0.60 {
			return "valley"
		}
		if p < 0.85 {
			return "rebirth"
		}
		return "finale"
	case ArcSteadyState:
		return "groove"
	default:
		if p < 0.2 {
			return "opening"
		}
		if p < 0.55 {
			return "journey"
		}
		if p < 0.85 {
			return "peak"
		}
		return "finale"
	}
}

// ValidateShowBible checks schema integrity, album coherence bounds, and playlist variety constraints.
func ValidateShowBible(b *ShowBible, lib *StyleLibrary) error {
	if b == nil {
		return fmt.Errorf("nil ShowBible")
	}
	if len(b.PrimaryFamilies) == 0 {
		return fmt.Errorf("ShowBible must declare at least 1 primary family")
	}
	if b.IsAlbum && len(b.PrimaryFamilies) > 3 {
		return fmt.Errorf("album ShowBible must constrain to 1-3 families, got %d", len(b.PrimaryFamilies))
	}
	if len(b.Assignments) == 0 {
		return fmt.Errorf("ShowBible has no track assignments")
	}
	for i, a := range b.Assignments {
		if lib != nil {
			if _, ok := lib.Families[a.FamilyID]; !ok {
				return fmt.Errorf("track %d references unknown family %q", i, a.FamilyID)
			}
		}
		if !hexColorRe.MatchString(a.AccentHex) {
			return fmt.Errorf("track %d invalid accent hex %q", i, a.AccentHex)
		}
		if !b.IsAlbum && i > 0 && b.Assignments[i-1].FamilyID == a.FamilyID {
			// Only valid when total library has <=1 family (never true with 13 starter families).
			if lib == nil || len(lib.Ordered) > 1 {
				return fmt.Errorf("playlist consecutive tracks %d & %d repeated family %q", i-1, i, a.FamilyID)
			}
		}
	}
	// Ensure valid arc enum.
	switch b.Arc {
	case ArcAscent, ArcDescentRebirth, ArcJourney, ArcSteadyState:
	default:
		return fmt.Errorf("invalid arc template %q", b.Arc)
	}
	_ = math.NaN
	return nil
}
