package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"visualizer/internal/artdir"
	"visualizer/internal/listen"
)

type evalStats struct {
	TrackCount       int
	UniqueFamilies   int
	UniqueHashes     int
	ConsecRepeats    int
	CSVPath          string
	ContactSheetPath string
}

func runEval(stylesDir, profilesDir, outDir string, allowLLM bool) (*evalStats, error) {
	lib, err := artdir.LoadStyleLibrary(stylesDir)
	if err != nil {
		return nil, err
	}

	var tracks []*listen.TrackProfile
	if profilesDir != "" {
		entries, rerr := os.ReadDir(profilesDir)
		if rerr == nil {
			for _, e := range entries {
				if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".profile.json") {
					continue
				}
				raw, _ := os.ReadFile(filepath.Join(profilesDir, e.Name()))
				var p listen.TrackProfile
				if json.Unmarshal(raw, &p) == nil && p.TrackKey != "" {
					tracks = append(tracks, &p)
				}
			}
		}
	}
	if len(tracks) == 0 {
		tracks = buildEval30Tracks()
	}

	bible, err := artdir.BuildShowBible(lib, "eval_session", "Phase 5 Eval Set", false, tracks, nil, 2026)
	if err != nil {
		return nil, err
	}

	if err := os.MkdirAll(outDir, 0755); err != nil {
		return nil, err
	}
	csvPath := filepath.Join(outDir, "artdir_eval.csv")
	sheetPath := filepath.Join(outDir, "artdir_contact_sheet.png")

	f, err := os.Create(csvPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	defer w.Flush()
	_ = w.Write([]string{"track", "artist", "family", "value_key", "palette_accent", "hero", "void_mode", "fit_score", "world_dna_hash", "scenes"})

	ad := artdir.NewArtDirector(lib, nil)
	var history []string
	var prevFam string
	famUsed := make(map[string]int)
	dnaHashes := make(map[string]bool)
	consecRepeats := 0
	var tiles []artdir.ContactTile

	for i, tr := range tracks {
		draft, cerr := ad.ComposeTrack(context.Background(), tr, bible, history, false, uint64(500+i), allowLLM)
		if cerr != nil {
			return nil, fmt.Errorf("compose track %d (%s): %w", i, tr.Title, cerr)
		}
		sc := draft.Script
		mainDNA := sc.Variants[artdir.VariantMain]
		dropDNA := sc.Variants[artdir.VariantEscalated]
		famUsed[sc.FamilyID]++
		dnaHashes[mainDNA.DNAHash] = true
		if i > 0 && sc.FamilyID == prevFam {
			consecRepeats++
		}
		prevFam = sc.FamilyID
		history = append(history, sc.FamilyID)

		var fitScore float32
		if len(draft.TopK) > 0 {
			fitScore = draft.TopK[0].Score
		}
		_ = w.Write([]string{
			tr.Title,
			tr.Artist,
			sc.FamilyID,
			string(mainDNA.Palette.ValueKey),
			mainDNA.Palette.AccentHex,
			mainDNA.Hero.Archetype,
			fmt.Sprintf("%v", dropDNA.VoidMode),
			fmt.Sprintf("%.3f", fitScore),
			mainDNA.DNAHash,
			fmt.Sprintf("%d", len(sc.Scenes)),
		})

		tiles = append(tiles, artdir.ContactTile{
			Label:    fmt.Sprintf("%02d %s - %s", i+1, tr.Artist, tr.Title),
			Sublabel: fmt.Sprintf("%s | %s", sc.FamilyID, mainDNA.Palette.AccentHex),
			DNA:      dropDNA,
		})
	}

	if err := artdir.RenderContactSheet(sheetPath, 5, tiles); err != nil {
		return nil, err
	}

	return &evalStats{
		TrackCount:       len(tracks),
		UniqueFamilies:   len(famUsed),
		UniqueHashes:     len(dnaHashes),
		ConsecRepeats:    consecRepeats,
		CSVPath:          csvPath,
		ContactSheetPath: sheetPath,
	}, nil
}

func buildEval30Tracks() []*listen.TrackProfile {
	// Invoke internal test builder? No, keep main binary cleanly self-contained with canonical sample genres.
	genres := []string{
		"melodic techno", "hard techno", "organic house", "afro house", "drum & bass",
		"neoclassical", "trance", "ambient", "hyperpop", "lo-fi",
		"psytrance", "deep house", "metal", "indie", "minimal",
		"classical", "garage", "hip-hop", "progressive house", "dance-pop",
		"downtempo", "soundtrack", "soul", "deep house", "idm",
		"afro house", "industrial", "soul", "chill", "trance",
	}
	tracks := make([]*listen.TrackProfile, len(genres))
	for i, g := range genres {
		val := float32(0.25 + 0.55*float64((i*7)%10)/9.0)
		eng := float32(0.20 + 0.78*float64((i*3+4)%10)/9.0)
		wrm := float32(0.15 + 0.75*float64((i*5+2)%10)/9.0)
		bpm := float32(82 + (i*9)%85)
		tracks[i] = &listen.TrackProfile{
			TrackKey: fmt.Sprintf("artist%02d|track%02d|%d", i+1, i+1, 200+i),
			Artist:   fmt.Sprintf("Artist %02d", i+1),
			Title:    fmt.Sprintf("Track %02d (%s)", i+1, g),
			Source:   listen.SourceKnownAudio,
			BPM:      bpm,
			Mood: listen.MoodVector{
				Valence:    val,
				Energy:     eng,
				Tension:    1.0 - val*0.5,
				Warmth:     wrm,
				Scale:      eng*0.7 + 0.2,
				Tempo:      bpm,
				GenreProbs: map[string]float32{g: 1.0},
			},
		}
	}
	return tracks
}

func main() {
	stylesDir := flag.String("styles", filepath.Join("styles", "families"), "Path to style families dir")
	profilesDir := flag.String("profiles", "", "Optional directory of .profile.json files")
	outDir := flag.String("out", filepath.Join("docs", "plan", "screenshots", "phase-5-eval"), "Output folder for CSV and contact sheet")
	allowLLM := flag.Bool("llm", false, "Enable optional Claude Vision writer when ANTHROPIC_API_KEY is set")
	flag.Parse()

	st, err := runEval(*stylesDir, *profilesDir, *outDir, *allowLLM)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Phase 5 Art Director Eval: %d tracks | %d unique families | %d unique WorldDNAs | %d consecutive repeats\n",
		st.TrackCount, st.UniqueFamilies, st.UniqueHashes, st.ConsecRepeats)
	fmt.Printf("CSV:           %s\n", st.CSVPath)
	fmt.Printf("Contact sheet: %s\n", st.ContactSheetPath)
}
