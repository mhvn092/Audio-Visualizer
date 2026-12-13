package artdir

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"visualizer/internal/clock"
	"visualizer/internal/listen"
)

// CueKind enumerates musical timeline cue actions.
type CueKind string

const (
	CueBlackout      CueKind = "blackout"
	CueFlash         CueKind = "flash"
	CueHeroAwaken    CueKind = "hero_awaken"
	CueHeroTransform CueKind = "hero_transform"
	CueHeroDissolve  CueKind = "hero_dissolve"
	CueHeroReForm    CueKind = "hero_re_form"
	CueTransitionCut CueKind = "transition_cut"
)

// Shot describes one camera composition span within a Scene (cuts happen cleanly on phrase boundaries).
type Shot struct {
	Start       time.Duration `json:"start"`
	End         time.Duration `json:"end"`
	LensMM      int           `json:"lens_mm"`
	Move        string        `json:"move"`
	Framing     string        `json:"framing"` // "establishing", "medium", "close", "epic_wide"
	CutOnBeat1  bool          `json:"cut_on_beat1"`
	Transition  string        `json:"transition"`
}

// Cue describes a beat/moment-aligned visual impulse or hero state beat.
type Cue struct {
	At       time.Duration `json:"at"`
	Kind     CueKind       `json:"kind"`
	Strength float32       `json:"strength"` // [0..1]
	Note     string        `json:"note,omitempty"`
}

// PlateRequest asks Studio (Phase 8) for 1-4 high-impact Relightable G-Buffer Plates.
type PlateRequest struct {
	ID            string      `json:"id"`
	Mode          string      `json:"mode"` // "exact_range" (known audio) | "canonical_beat_warped" (streamed MusicTime)
	SectionKind   string      `json:"section_kind"`
	Variant       VariantRole `json:"variant"`
	DNAHash       string      `json:"dna_hash"`
	Start         time.Duration `json:"start,omitempty"`
	End           time.Duration `json:"end,omitempty"`
	CanonicalBars int         `json:"canonical_bars"` // e.g., 8 or 16 bars for beat-warped scrubbing
	VoidMode      bool        `json:"void_mode"`
	PromptSummary string      `json:"prompt_summary"`
}

// Scene covers one musical stretch (usually a section) inside one WorldDNA variant.
type Scene struct {
	Index           int               `json:"index"`
	Start           time.Duration     `json:"start"`
	End             time.Duration     `json:"end"`
	SectionKind     clock.SectionKind `json:"section_kind"`
	Intent          string            `json:"intent"` // establish, tension, release, intimacy, escalate, resolve
	Variant         VariantRole       `json:"variant"`
	WorldDNAHash    string            `json:"world_dna_hash"`
	Intensity       int               `json:"intensity"`        // 0..5
	ReactionBudget  map[string]string `json:"reaction_budget"`  // element -> active channel (respecting intensity budget)
	Shots           []Shot            `json:"shots"`
	Cues            []Cue             `json:"cues,omitempty"`
	TransitionIn    string            `json:"transition_in"`
	PlateID         string            `json:"plate_id,omitempty"`
}

// ModularRule binds a section kind to a reusable template when streaming a track for the first time.
type ModularRule struct {
	SectionKind clock.SectionKind `json:"section_kind"`
	Variant     VariantRole       `json:"variant"`
	Intensity   int               `json:"intensity"`
	Transition  string            `json:"transition"`
	CutBars     int               `json:"cut_bars"`
}

// ShowScript is the complete beat- and section-aligned show script for one track.
type ShowScript struct {
	TrackKey     string                 `json:"track_key"`
	Title        string                 `json:"title,omitempty"`
	Artist       string                 `json:"artist,omitempty"`
	FamilyID     string                 `json:"family_id"`
	Concept      string                 `json:"concept,omitempty"`
	BPM          float32                `json:"bpm"`
	Duration     time.Duration          `json:"duration"`
	Modular      bool                   `json:"modular"`
	Variants     map[VariantRole]*WorldDNA `json:"variants"`
	Scenes       []Scene                `json:"scenes"`
	Plates       []PlateRequest         `json:"plates"`
	ModularRules []ModularRule          `json:"modular_rules,omitempty"`
	CreatedAt    time.Time              `json:"created_at"`
}

// BuildShowScript deterministically constructs and validates a ShowScript from a TrackProfile,
// StyleFamily, and generated WorldDNA variants.
func BuildShowScript(
	fam *StyleFamily,
	profile *listen.TrackProfile,
	variants map[VariantRole]*WorldDNA,
	modularStreamed bool,
) (*ShowScript, error) {
	if fam == nil || profile == nil || len(variants) == 0 {
		return nil, fmt.Errorf("fam, profile, and variants are required")
	}
	mainDNA := variants[VariantMain]
	if mainDNA == nil {
		return nil, fmt.Errorf("variants missing VariantMain")
	}
	intimateDNA := variants[VariantIntimate]
	if intimateDNA == nil {
		intimateDNA = mainDNA
	}
	escDNA := variants[VariantEscalated]
	if escDNA == nil {
		escDNA = mainDNA
	}

	bpm := profile.BPM
	if bpm < 40 || bpm > 220 {
		bpm = 124
	}
	barDur := time.Duration(math.Round((240.0 / float64(bpm)) * float64(time.Second)))
	phraseDur := 4 * barDur

	sections := normalizeSections(profile, phraseDur)
	scenes := make([]Scene, 0, len(sections))
	plates := make([]PlateRequest, 0, 4)

	dropCount := 0
	for idx, sec := range sections {
		varRole := VariantMain
		dna := mainDNA
		intent := "establish"
		switch sec.Kind {
		case clock.SectionIntro:
			intent = "establish"
		case clock.SectionBuild:
			intent = "tension"
		case clock.SectionDrop:
			dropCount++
			if dropCount >= 2 {
				intent = "escalate"
				varRole = VariantEscalated
				dna = escDNA
			} else {
				intent = "release"
				varRole = VariantEscalated
				dna = escDNA
			}
		case clock.SectionBreak:
			intent = "intimacy"
			varRole = VariantIntimate
			dna = intimateDNA
		case clock.SectionOutro:
			intent = "resolve"
			varRole = VariantIntimate
			dna = intimateDNA
		}

		intensity := computeSceneIntensity(sec.Kind, sec.Energy, dropCount)
		budget := applyReactionBudget(dna.Reaction, intensity)
		shots := buildSceneShots(sec, dna, barDur, fam.Camera.CutRate)

		var cues []Cue
		// Pre-drop breath / blackout in last half-bar of Build before a Drop (art-direction.md §4).
		if sec.Kind == clock.SectionBuild && idx+1 < len(sections) && sections[idx+1].Kind == clock.SectionDrop {
			halfBar := barDur / 2
			if sec.End-sec.Start > halfBar {
				cues = append(cues, Cue{
					At:       sec.End - halfBar,
					Kind:     CueBlackout,
					Strength: 0.90,
					Note:     "Pre-drop half-bar breath",
				})
			}
		}
		if sec.Kind == clock.SectionDrop {
			heroCue := CueHeroAwaken
			if dropCount >= 2 {
				heroCue = CueHeroTransform
			}
			cues = append(cues,
				Cue{At: sec.Start, Kind: CueFlash, Strength: 0.72, Note: "Drop Beat 1 impact"},
				Cue{At: sec.Start, Kind: heroCue, Strength: 0.95, Note: "Drop hero beat"},
			)
		} else if sec.Kind == clock.SectionBreak && idx > 0 {
			cues = append(cues, Cue{
				At:       sec.Start,
				Kind:     CueHeroDissolve,
				Strength: 0.65,
				Note:     "Intimate breakdown shift",
			})
		}

		// Fold matching TrackProfile moments into scene cues.
		for _, m := range profile.Moments {
			if m.At >= sec.Start && m.At < sec.End {
				cKind := mapMomentCueKind(m.Kind)
				cues = append(cues, Cue{
					At:       m.At,
					Kind:     cKind,
					Strength: m.Strength,
					Note:     m.Note,
				})
			}
		}
		cues = enforceFlashRateLimit(cues, 3, time.Second)

		transIn := fam.Transitions[0]
		if sec.Kind == clock.SectionDrop && len(fam.Transitions) > 1 {
			transIn = fam.Transitions[1]
		}

		var plateID string
		if (sec.Kind == clock.SectionDrop || sec.Kind == clock.SectionBuild) && len(plates) < 4 {
			plateID = fmt.Sprintf("plate_%02d_%s", len(plates)+1, sec.Kind.String())
			mode := "exact_range"
			bars := 16
			if sec.Kind == clock.SectionBuild {
				bars = 8
			}
			if modularStreamed || profile.Source != listen.SourceKnownAudio {
				mode = "canonical_beat_warped"
			}
			plates = append(plates, PlateRequest{
				ID:            plateID,
				Mode:          mode,
				SectionKind:   sec.Kind.String(),
				Variant:       varRole,
				DNAHash:       dna.DNAHash,
				Start:         sec.Start,
				End:           sec.End,
				CanonicalBars: bars,
				VoidMode:      dna.VoidMode,
				PromptSummary: fmt.Sprintf("%s %s (%s, %s, accent=%s)", fam.Name, sec.Kind.String(), dna.Hero.Archetype, dna.Layer1Shell, dna.Palette.AccentHex),
			})
		}

		scenes = append(scenes, Scene{
			Index:          idx,
			Start:          sec.Start,
			End:            sec.End,
			SectionKind:    sec.Kind,
			Intent:         intent,
			Variant:        varRole,
			WorldDNAHash:   dna.DNAHash,
			Intensity:      intensity,
			ReactionBudget: budget,
			Shots:          shots,
			Cues:           cues,
			TransitionIn:   transIn,
			PlateID:        plateID,
		})
	}

	// Ensure every track gets at least 1 signature plate request even on pure ambient tracks.
	if len(plates) == 0 && len(scenes) > 0 {
		s0 := scenes[0]
		d0 := variants[s0.Variant]
		pid := "plate_01_signature"
		scenes[0].PlateID = pid
		mode := "exact_range"
		if modularStreamed || profile.Source != listen.SourceKnownAudio {
			mode = "canonical_beat_warped"
		}
		plates = append(plates, PlateRequest{
			ID:            pid,
			Mode:          mode,
			SectionKind:   s0.SectionKind.String(),
			Variant:       s0.Variant,
			DNAHash:       d0.DNAHash,
			Start:         s0.Start,
			End:           s0.End,
			CanonicalBars: 16,
			VoidMode:      d0.VoidMode,
			PromptSummary: fmt.Sprintf("%s signature (%s, %s)", fam.Name, d0.Hero.Archetype, d0.Palette.AccentHex),
		})
	}

	modularRules := []ModularRule{
		{SectionKind: clock.SectionIntro, Variant: VariantMain, Intensity: 1, Transition: fam.Transitions[0], CutBars: 8},
		{SectionKind: clock.SectionBuild, Variant: VariantMain, Intensity: 3, Transition: fam.Transitions[0], CutBars: 4},
		{SectionKind: clock.SectionDrop, Variant: VariantEscalated, Intensity: 5, Transition: fam.Transitions[minInt(1, len(fam.Transitions)-1)], CutBars: 4},
		{SectionKind: clock.SectionBreak, Variant: VariantIntimate, Intensity: 2, Transition: fam.Transitions[len(fam.Transitions)-1], CutBars: 8},
		{SectionKind: clock.SectionOutro, Variant: VariantIntimate, Intensity: 1, Transition: fam.Transitions[len(fam.Transitions)-1], CutBars: 16},
	}

	script := &ShowScript{
		TrackKey:     profile.TrackKey,
		Title:        profile.Title,
		Artist:       profile.Artist,
		FamilyID:     fam.ID,
		Concept:      fmt.Sprintf("%s realizes %q via %s with %s.", fam.Name, profile.Title, mainDNA.Hero.Archetype, mainDNA.Palette.AccentHex),
		BPM:          bpm,
		Duration:     profile.Duration,
		Modular:      modularStreamed || profile.Source != listen.SourceKnownAudio,
		Variants:     variants,
		Scenes:       scenes,
		Plates:       plates,
		ModularRules: modularRules,
		CreatedAt:    time.Now().UTC(),
	}
	if err := ValidateShowScript(script, fam); err != nil {
		return nil, err
	}
	return script, nil
}

// ValidateShowScript enforces scene timing continuity, safety flash caps, and closed vocabulary.
func ValidateShowScript(s *ShowScript, fam *StyleFamily) error {
	if s == nil {
		return fmt.Errorf("nil ShowScript")
	}
	if len(s.Scenes) == 0 {
		return fmt.Errorf("ShowScript must have at least 1 scene")
	}
	if len(s.Plates) == 0 || len(s.Plates) > 4 {
		return fmt.Errorf("ShowScript plates count=%d (must be 1..4)", len(s.Plates))
	}
	for role, dna := range s.Variants {
		if err := ValidateWorldDNA(dna, fam); err != nil {
			return fmt.Errorf("variant %s invalid: %w", role, err)
		}
	}

	var allFlashes []time.Duration
	for i, sc := range s.Scenes {
		if sc.End <= sc.Start {
			return fmt.Errorf("scene %d invalid span [%v, %v]", i, sc.Start, sc.End)
		}
		if sc.Intensity < 0 || sc.Intensity > 5 {
			return fmt.Errorf("scene %d intensity=%d out of [0..5]", i, sc.Intensity)
		}
		if _, ok := s.Variants[sc.Variant]; !ok {
			return fmt.Errorf("scene %d references missing variant %q", i, sc.Variant)
		}
		if len(sc.Shots) == 0 {
			return fmt.Errorf("scene %d has zero shots", i)
		}
		for _, c := range sc.Cues {
			if c.Kind == CueFlash {
				allFlashes = append(allFlashes, c.At)
			}
		}
	}
	sort.Slice(allFlashes, func(i, j int) bool { return allFlashes[i] < allFlashes[j] })
	// Safety gate (§7): never > 3 flashes in any 1 s window.
	for i := 0; i < len(allFlashes); i++ {
		cnt := 1
		for j := i + 1; j < len(allFlashes) && allFlashes[j]-allFlashes[i] < time.Second; j++ {
			cnt++
		}
		if cnt > 3 {
			return fmt.Errorf("safety violation: %d flashes within 1s near %v (limit 3)", cnt, allFlashes[i])
		}
	}
	return nil
}

func normalizeSections(profile *listen.TrackProfile, phraseDur time.Duration) []listen.Section {
	if len(profile.Sections) == 0 {
		dur := profile.Duration
		if dur <= 0 {
			dur = 180 * time.Second
		}
		return []listen.Section{
			{Start: 0, End: dur, Kind: clock.SectionDrop, Energy: clamp01(profile.Mood.Energy), Intensity: 0.7, Brightness: 0.5, Label: "Main"},
		}
	}

	// Merge tiny sections (<6s) with neighbors, split >56s sections at 8-bar/16-bar phrases.
	var merged []listen.Section
	for _, sec := range profile.Sections {
		if sec.End <= sec.Start {
			continue
		}
		if len(merged) > 0 && (sec.End-sec.Start) < 6*time.Second {
			merged[len(merged)-1].End = sec.End
			continue
		}
		merged = append(merged, sec)
	}
	if len(merged) == 0 {
		return profile.Sections
	}

	maxSpan := phraseDur * 4 // 16 bars
	if maxSpan < 48*time.Second {
		maxSpan = 48 * time.Second
	}
	var out []listen.Section
	for _, sec := range merged {
		span := sec.End - sec.Start
		if span <= maxSpan {
			out = append(out, sec)
			continue
		}
		nParts := int(math.Ceil(float64(span) / float64(maxSpan)))
		partDur := span / time.Duration(nParts)
		for p := 0; p < nParts; p++ {
			st := sec.Start + time.Duration(p)*partDur
			en := st + partDur
			if p == nParts-1 {
				en = sec.End
			}
			part := sec
			part.Start = st
			part.End = en
			out = append(out, part)
		}
	}
	return out
}

func computeSceneIntensity(kind clock.SectionKind, energy float32, dropCount int) int {
	base := int(math.Round(float64(clamp01(energy)) * 3.5))
	switch kind {
	case clock.SectionIntro, clock.SectionOutro:
		base = minInt(base, 2)
	case clock.SectionBreak:
		base = minInt(maxInt(1, base), 2)
	case clock.SectionBuild:
		base = maxInt(2, minInt(4, base+1))
	case clock.SectionDrop:
		base = maxInt(4, base+1)
		if dropCount >= 2 {
			base = 5
		}
	}
	if base < 0 {
		base = 0
	}
	if base > 5 {
		base = 5
	}
	return base
}

// applyReactionBudget follows art-direction.md §5:
// intensity decides how many musical->visual channels stay live; everything else holds still.
func applyReactionBudget(familyReaction map[string]string, intensity int) map[string]string {
	priority := []string{"kick", "vocal", "hat", "bass", "snare"}
	limit := 1
	switch {
	case intensity <= 1:
		limit = 1
	case intensity == 2:
		limit = 2
	case intensity == 3:
		limit = 3
	case intensity == 4:
		limit = 4
	default:
		limit = 5
	}
	out := make(map[string]string, limit)
	for _, el := range priority {
		if len(out) >= limit {
			break
		}
		if ch, ok := familyReaction[el]; ok && ch != "" {
			out[el] = ch
		}
	}
	return out
}

func buildSceneShots(sec listen.Section, dna *WorldDNA, barDur time.Duration, cutRate string) []Shot {
	barsPerCut := 8
	if cutRate == "high" || sec.Kind == clock.SectionDrop || sec.Kind == clock.SectionBuild {
		barsPerCut = 4
	} else if sec.Kind == clock.SectionIntro || sec.Kind == clock.SectionBreak {
		barsPerCut = 8
	}
	shotDur := time.Duration(barsPerCut) * barDur
	if shotDur < 4*time.Second {
		shotDur = 4 * time.Second
	}

	var shots []Shot
	t := sec.Start
	i := 0
	for t < sec.End {
		en := t + shotDur
		if sec.End-en < barDur*2 {
			en = sec.End
		}
		if en > sec.End {
			en = sec.End
		}
		lens := dna.Camera.LensesMM[i%len(dna.Camera.LensesMM)]
		move := dna.Camera.Moves[i%len(dna.Camera.Moves)]
		framing := "medium"
		switch sec.Kind {
		case clock.SectionIntro, clock.SectionOutro:
			framing = "establishing"
		case clock.SectionBreak:
			framing = "close"
		case clock.SectionDrop:
			if i == 0 {
				framing = "epic_wide"
			}
		}
		shots = append(shots, Shot{
			Start:      t,
			End:        en,
			LensMM:     lens,
			Move:       move,
			Framing:    framing,
			CutOnBeat1: true,
			Transition: dna.Transitions[i%len(dna.Transitions)],
		})
		t = en
		i++
	}
	return shots
}

func mapMomentCueKind(kind string) CueKind {
	switch strings.ToLower(kind) {
	case "drop":
		return CueHeroAwaken
	case "impact", "fill":
		return CueFlash
	case "silence":
		return CueBlackout
	case "vocal_enter":
		return CueHeroTransform
	case "riser":
		return CueTransitionCut
	default:
		return CueTransitionCut
	}
}

func enforceFlashRateLimit(cues []Cue, maxInWindow int, win time.Duration) []Cue {
	sort.Slice(cues, func(i, j int) bool { return cues[i].At < cues[j].At })
	var flashTimes []time.Duration
	out := make([]Cue, 0, len(cues))
	for _, c := range cues {
		if c.Kind != CueFlash {
			out = append(out, c)
			continue
		}
		cutoff := c.At - win
		kept := flashTimes[:0]
		for _, ft := range flashTimes {
			if ft > cutoff {
				kept = append(kept, ft)
			}
		}
		flashTimes = kept
		if len(flashTimes) < maxInWindow {
			flashTimes = append(flashTimes, c.At)
			out = append(out, c)
		}
	}
	return out
}
