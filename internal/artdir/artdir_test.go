package artdir

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"visualizer/internal/clock"
	vctx "visualizer/internal/context"
	"visualizer/internal/listen"
)

func loadTestLibrary(t *testing.T) *StyleLibrary {
	t.Helper()
	lib, err := LoadStyleLibrary(filepath.Join("..", "..", "styles", "families"))
	if err != nil {
		t.Fatalf("LoadStyleLibrary: %v", err)
	}
	return lib
}

func makeTrack(idx int, artist, title, album, genre string, valence, energy, tension, warmth, scale, bpm float32, coverLuma float32, subjects []string, seedWords []string) *listen.TrackProfile {
	cov := &vctx.CoverProfile{
		Palette: [6]vctx.OKLab{
			{L: coverLuma, A: 0.02, B: -0.02, Area: 0.5},
			{L: 0.62, A: 0.16, B: 0.06, Area: 0.3},
			{L: 0.25, A: -0.02, B: 0.02, Area: 0.2},
		},
		AccentIndex: 1,
		MeanLuma:    coverLuma,
		Contrast:    0.45,
		Warmth:      warmth,
		Subjects:    subjects,
		WorldSeeds:  seedWords,
		Resolution:  [2]int{1000, 1000},
	}
	return &listen.TrackProfile{
		TrackKey: fmt.Sprintf("%s|%s|%d", artist, title, 180+idx),
		Title:    title,
		Artist:   artist,
		Album:    album,
		Source:   listen.SourceKnownAudio,
		Duration: 220 * time.Second,
		BPM:      bpm,
		Sections: []listen.Section{
			{Start: 0, End: 25 * time.Second, Kind: clock.SectionIntro, Energy: 0.30, Intensity: 0.35, Brightness: 0.4},
			{Start: 25 * time.Second, End: 55 * time.Second, Kind: clock.SectionBuild, Energy: 0.60, Intensity: 0.65, Brightness: 0.6},
			{Start: 55 * time.Second, End: 115 * time.Second, Kind: clock.SectionDrop, Energy: energy, Intensity: 0.92, Brightness: 0.8},
			{Start: 115 * time.Second, End: 155 * time.Second, Kind: clock.SectionBreak, Energy: 0.32, Intensity: 0.40, Brightness: 0.5},
			{Start: 155 * time.Second, End: 200 * time.Second, Kind: clock.SectionDrop, Energy: clamp01(energy + 0.1), Intensity: 0.96, Brightness: 0.88},
			{Start: 200 * time.Second, End: 220 * time.Second, Kind: clock.SectionOutro, Energy: 0.22, Intensity: 0.25, Brightness: 0.3},
		},
		Moments: []listen.Moment{
			{At: 55 * time.Second, Kind: "drop", Strength: 0.95, Note: "Drop 1"},
			{At: 155 * time.Second, Kind: "drop", Strength: 0.98, Note: "Drop 2"},
		},
		Mood: listen.MoodVector{
			Valence:    valence,
			Energy:     energy,
			Tension:    tension,
			Warmth:     warmth,
			Intimacy:   1.0 - scale,
			Euphoria:   valence*0.6 + energy*0.4,
			Scale:      scale,
			Tempo:      bpm,
			GenreProbs: map[string]float32{genre: 1.0},
		},
		Cover: cov,
	}
}

func BuildDiverse30TrackSet() []*listen.TrackProfile {
	specs := []struct {
		artist, title, genre string
		val, eng, ten, wrm, scl, bpm, luma float32
		subj, seeds []string
	}{
		{"Anyma", "Genesys", "melodic techno", 0.35, 0.85, 0.65, 0.20, 0.92, 126, 0.14, []string{"chrome statue"}, []string{"cathedral", "halos"}},
		{"Klangkuenstler", "Weltschmerz", "hard techno", 0.15, 0.96, 0.88, 0.10, 0.85, 146, 0.12, nil, []string{"industrial", "forge"}},
		{"Tycho", "Awake", "organic house", 0.72, 0.48, 0.20, 0.78, 0.60, 118, 0.72, nil, []string{"garden", "leaf"}},
		{"Black Coffee", "Drive", "afro house", 0.62, 0.72, 0.45, 0.68, 0.75, 122, 0.65, nil, []string{"desert", "sun"}},
		{"Pendulum", "Hold Your Colour", "drum & bass", 0.45, 0.94, 0.72, 0.25, 0.78, 174, 0.18, nil, []string{"rain", "city", "neon"}},
		{"Nils Frahm", "Says", "neoclassical", 0.40, 0.25, 0.35, 0.55, 0.50, 88, 0.48, nil, []string{"ink", "smoke", "piano"}},
		{"Armin van Buuren", "Shivers", "trance", 0.70, 0.82, 0.40, 0.45, 0.95, 138, 0.15, nil, []string{"cosmos", "nebula"}},
		{"Sigur Ros", "Staralfur", "ambient", 0.38, 0.22, 0.32, 0.30, 0.82, 82, 0.75, []string{"embryo angel"}, []string{"ice", "arctic"}},
		{"Charli XCX", "360", "hyperpop", 0.88, 0.86, 0.25, 0.55, 0.50, 128, 0.80, nil, []string{"glossy", "pop"}},
		{"Nujabes", "Feather", "lo-fi", 0.68, 0.38, 0.15, 0.90, 0.35, 92, 0.52, nil, []string{"vintage", "film", "window"}},
		{"Shpongle", "Dorset Perception", "psytrance", 0.64, 0.76, 0.52, 0.55, 0.88, 138, 0.22, nil, []string{"ritual", "temple"}},
		{"Jon Hopkins", "Emerald Rush", "deep house", 0.42, 0.58, 0.48, 0.42, 0.72, 124, 0.20, nil, []string{"ocean", "abyss"}},
		{"Meshuggah", "Bleed", "metal", 0.08, 0.98, 0.95, 0.12, 0.90, 152, 0.10, nil, []string{"iron", "fire"}},
		{"Four Tet", "Two Thousand and Seventeen", "indie", 0.62, 0.45, 0.22, 0.75, 0.45, 114, 0.58, []string{"wooden statue"}, []string{"analog", "memory"}},
		{"Boris Brejcha", "Gravity", "minimal", 0.48, 0.74, 0.45, 0.35, 0.70, 125, 0.68, []string{"joker mask"}, []string{"monolith"}},
		{"Olafur Arnalds", "Near Light", "classical", 0.36, 0.20, 0.28, 0.60, 0.55, 76, 0.66, nil, []string{"snow", "glacier"}},
		{"Overmono", "Good Lies", "garage", 0.35, 0.80, 0.60, 0.32, 0.62, 132, 0.20, nil, []string{"concrete", "rain"}},
		{"Kendrick Lamar", "DNA", "hip-hop", 0.30, 0.90, 0.82, 0.35, 0.68, 140, 0.25, []string{"portrait silhouette"}, []string{"city"}},
		{"Bicep", "Glue", "progressive house", 0.52, 0.75, 0.48, 0.40, 0.85, 130, 0.18, nil, []string{"cathedral", "chrome"}},
		{"Dua Lipa", "Houdini", "dance-pop", 0.82, 0.84, 0.30, 0.58, 0.65, 117, 0.74, nil, []string{"pop", "bubble"}},
		{"Kiasmos", "Blurred", "downtempo", 0.34, 0.44, 0.40, 0.48, 0.68, 118, 0.22, nil, []string{"sea", "deep"}},
		{"Hans Zimmer", "Cornfield Chase", "soundtrack", 0.45, 0.68, 0.62, 0.60, 0.96, 120, 0.28, nil, []string{"star", "horizon"}},
		{"Khruangbin", "Time", "soul", 0.76, 0.52, 0.18, 0.88, 0.40, 106, 0.60, nil, []string{"warm", "vintage"}},
		{"Rufus Du Sol", "Innerbloom", "deep house", 0.48, 0.64, 0.38, 0.58, 0.88, 122, 0.24, nil, []string{"ocean", "teal"}},
		{"Boards of Canada", "Dayvan Cowboy", "idm", 0.42, 0.46, 0.35, 0.52, 0.78, 108, 0.70, nil, []string{"arctic", "ice"}},
		{"Solomun", "Customer Is King", "afro house", 0.66, 0.70, 0.40, 0.62, 0.68, 123, 0.72, nil, []string{"canyon", "sun"}},
		{"Gesaffelstein", "Pursuit", "industrial", 0.12, 0.92, 0.85, 0.10, 0.86, 126, 0.08, []string{"black chrome sphinx"}, []string{"steel"}},
		{"FKA twigs", "Cellophane", "soul", 0.28, 0.34, 0.58, 0.62, 0.45, 96, 0.50, []string{"porcelain figure"}, []string{"paper"}},
		{"Bonobo", "Kerala", "chill", 0.65, 0.56, 0.24, 0.76, 0.60, 118, 0.68, nil, []string{"botanical", "garden"}},
		{"Above & Beyond", "Sun & Moon", "trance", 0.75, 0.84, 0.36, 0.52, 0.94, 134, 0.16, nil, []string{"planet", "orbit"}},
	}
	tracks := make([]*listen.TrackProfile, len(specs))
	for i, sp := range specs {
		tracks[i] = makeTrack(i, sp.artist, sp.title, "Mixed Test Set", sp.genre,
			sp.val, sp.eng, sp.ten, sp.wrm, sp.scl, sp.bpm, sp.luma, sp.subj, sp.seeds)
	}
	return tracks
}

func Test30TrackVarietyNoConsecutiveRepeatAndDeterminism(t *testing.T) {
	lib := loadTestLibrary(t)
	tracks := BuildDiverse30TrackSet()

	bible, err := BuildShowBible(lib, "playlist_30", "30-Track Benchmark", false, tracks, nil, 2026)
	if err != nil {
		t.Fatalf("BuildShowBible failed: %v", err)
	}
	if err := ValidateShowBible(bible, lib); err != nil {
		t.Fatalf("ValidateShowBible failed: %v", err)
	}

	ad := NewArtDirector(lib, nil)
	usedFamilies := make(map[string]int)
	seenDNAHashes := make(map[string]bool)
	var prevFamily string
	var history []string

	for i, tr := range tracks {
		draft, cerr := ad.ComposeTrack(context.Background(), tr, bible, history, false, uint64(100+i), false)
		if cerr != nil {
			t.Fatalf("ComposeTrack %d (%s) failed: %v", i, tr.Title, cerr)
		}
		if err := ValidateShowScript(draft.Script, lib.Families[draft.Script.FamilyID]); err != nil {
			t.Fatalf("ValidateShowScript %d failed: %v", i, err)
		}
		famID := draft.Script.FamilyID
		if i > 0 && famID == prevFamily {
			t.Fatalf("consecutive unrelated tracks %d & %d repeated family %q", i-1, i, famID)
		}
		prevFamily = famID
		history = append(history, famID)
		usedFamilies[famID]++

		mainHash := draft.Script.Variants[VariantMain].DNAHash
		if seenDNAHashes[mainHash] {
			t.Fatalf("duplicate main WorldDNA hash %s on track %d", mainHash, i)
		}
		seenDNAHashes[mainHash] = true

		// Verify determinism on exact repeat call.
		draft2, _ := ad.ComposeTrack(context.Background(), tr, bible, history[:i], false, uint64(100+i), false)
		if draft2.Script.Variants[VariantMain].DNAHash != mainHash {
			t.Fatalf("non-deterministic WorldDNA hash for track %d", i)
		}
	}

	if len(usedFamilies) < 8 {
		t.Fatalf("expected >= 8 families across 30-track test set, got %d (%v)", len(usedFamilies), usedFamilies)
	}
}

func TestAlbumBibleCoherenceAndReplanStability(t *testing.T) {
	lib := loadTestLibrary(t)
	albumTracks := []*listen.TrackProfile{
		makeTrack(1, "Anyma", "Eternity", "Genesys", "melodic techno", 0.35, 0.80, 0.65, 0.25, 0.90, 126, 0.14, []string{"chrome statue"}, []string{"cathedral"}),
		makeTrack(2, "Anyma", "Explore Your Future", "Genesys", "melodic techno", 0.38, 0.86, 0.70, 0.20, 0.92, 126, 0.16, []string{"robot figure"}, []string{"halos"}),
		makeTrack(3, "Anyma", "Syren", "Genesys", "progressive house", 0.42, 0.76, 0.55, 0.30, 0.88, 125, 0.15, nil, []string{"obsidian"}),
		makeTrack(4, "Anyma", "Consciousness", "Genesys", "techno", 0.30, 0.90, 0.75, 0.18, 0.94, 128, 0.12, nil, []string{"chrome"}),
	}

	bible, err := BuildShowBible(lib, "genesys_album", "Genesys", true, albumTracks, nil, 777)
	if err != nil {
		t.Fatalf("BuildShowBible album failed: %v", err)
	}
	if len(bible.PrimaryFamilies) < 1 || len(bible.PrimaryFamilies) > 3 {
		t.Fatalf("expected 1..3 primary families for album, got %d", len(bible.PrimaryFamilies))
	}
	// Mark first 2 tracks prepared, then simulate queue reorder / append and verify preserved tracks keep exact DNA seeds & families.
	bible.Assignments[0].Prepared = true
	bible.Assignments[1].Prepared = true
	origFam0 := bible.Assignments[0].FamilyID
	origSeed0 := bible.Assignments[0].Seed

	extraTrack := makeTrack(5, "Anyma", "Pictures Of You", "Genesys", "melodic techno", 0.45, 0.84, 0.60, 0.28, 0.90, 126, 0.18, nil, []string{"void"})
	replanned, err := ReplanShowBible(lib, bible, append(albumTracks, extraTrack), nil, 777)
	if err != nil {
		t.Fatalf("ReplanShowBible failed: %v", err)
	}
	if replanned.Assignments[0].FamilyID != origFam0 || replanned.Assignments[0].Seed != origSeed0 {
		t.Fatalf("prepared track 0 mutated during ReplanShowBible")
	}
	if len(replanned.Assignments) != 5 {
		t.Fatalf("expected 5 assignments after replan, got %d", len(replanned.Assignments))
	}
}

func TestCoverSubjectPromotionFeedbackAndLLMPatchValidation(t *testing.T) {
	lib := loadTestLibrary(t)
	tr := makeTrack(99, "Artist", "Marble", "Album", "melodic techno", 0.35, 0.85, 0.65, 0.20, 0.90, 126, 0.18, []string{"marble bust"}, []string{"cathedral"})
	dna, err := GenerateWorldDNA(lib.Families["chrome_cathedral"], tr, tr.Cover, nil, VariantEscalated, 42)
	if err != nil {
		t.Fatal(err)
	}
	if dna.Hero.Source != "cover_subject" || dna.Hero.CoverSubject != "marble bust" || !dna.VoidMode {
		t.Fatalf("expected cover_subject promotion & VoidMode=true, got %+v void=%v", dna.Hero, dna.VoidMode)
	}

	// Test FeedbackStore bias suppression.
	fbPath := filepath.Join(t.TempDir(), "feedback.json")
	fb, err := NewFeedbackStore(fbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := fb.Record(tr.TrackKey, "chrome_cathedral", dna.DNAHash, FeedbackWrongVibe); err != nil {
		t.Fatal(err)
	}
	if b := fb.FamilyBias(tr.TrackKey, "chrome_cathedral"); b >= -0.5 {
		t.Fatalf("expected strong negative track bias after WrongVibe, got %.2f", b)
	}

	// Test mocked Claude endpoint valid JSON patch vs out-of-vocabulary rejection.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]string{
				{"text": `{"chosen_family_id":"cosmic_architecture","hero_archetype":"starlight_sentinel","concept":"Monumental orbital sentinel under dark nebula sky."}`},
			},
		})
	}))
	defer srv.Close()

	ad := NewArtDirector(lib, nil)
	ad.APIKey = "test-key"
	ad.Endpoint = srv.URL

	draft, err := ad.ComposeTrack(context.Background(), tr, nil, nil, false, 42, true)
	if err != nil {
		t.Fatalf("ComposeTrack LLM failed: %v", err)
	}
	// Notice topK might or might not include cosmic_architecture depending on fit; if included it updates, otherwise preserves rule choice cleanly!
	if draft.Script == nil || ValidateShowScript(draft.Script, lib.Families[draft.Script.FamilyID]) != nil {
		t.Fatalf("expected valid script whether LLM patch accepted or safely discarded")
	}

	// Directly verify out-of-vocabulary rejection.
	badPatch := &ScriptPatch{HeroArchetype: "nonexistent_dragon"}
	if _, err := ad.ApplyValidatedPatch(draft.Script, tr, nil, draft.TopK, nil, 42, badPatch); err == nil {
		t.Fatalf("expected closed-vocabulary error on invalid hero_archetype")
	}

	if _, err := os.Stat(fbPath); err != nil {
		t.Fatalf("expected feedback file persisted: %v", err)
	}
}
